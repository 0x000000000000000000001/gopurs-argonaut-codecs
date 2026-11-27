package Parser

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"gopurs/output/gopurs_runtime"
)

var TextDecoderABI1 = 1
var StreamDecoderABI1 = 1

type argonautTextWorker func(*recordDecodePlan, *fieldKind, argonautTextCursor) argonautSchemaResult

// The ordinary worker and its dictionary checks are retained. The stricter
// text guard requires every method to match a proven operation; opaque callback
// trees use the complete ordinary composition, preserving Json argument aliases.
func argonautCompileTextSchema(original gopurs_runtime.Value, worker argonautTextWorker, accepts func(*fieldKind) bool) gopurs_runtime.Value {
	tag, ok := gopurs_runtime.FunctionData[*typedKind](original)
	if !ok || tag == nil || tag.worker == nil || !accepts(tag.kind) {
		return original
	}
	compiled := *tag
	compiled.textWorker = worker
	return gopurs_runtime.WithFunctionData(original, &compiled)
}

func DecodeJsonStringImpl(_ int64, fallback, decoder gopurs_runtime.Value, text string) gopurs_runtime.Value {
	tag, ok := gopurs_runtime.FunctionData[*typedKind](decoder)
	if !ok || tag == nil {
		return gopurs_runtime.Apply(fallback, gopurs_runtime.Str(text))
	}
	var worker argonautTextWorker
	switch implementation := tag.textWorker.(type) {
	case argonautTextWorker:
		worker = implementation
	case argonautStreamingDecoder:
		worker = implementation.fallback
		if worker != nil && implementation.stream != nil {
			if value, accepted := argonautTryStreaming(implementation.stream, tag.errors, tag.kind, text); accepted {
				return gopurs_runtime.Apply(tag.errors.right, value)
			}
		}
	}
	if worker == nil {
		return gopurs_runtime.Apply(fallback, gopurs_runtime.Str(text))
	}
	input, ok := argonautTextIndex(text)
	if !ok {
		return gopurs_runtime.Apply(fallback, gopurs_runtime.Str(text))
	}
	result := worker(tag.errors, tag.kind, input)
	if !result.ok {
		return gopurs_runtime.Apply(tag.errors.left, result.err)
	}
	return gopurs_runtime.Apply(tag.errors.right, result.value)
}

// Validate all syntax, including ignored fields, before invoking any decoder.
// This call-local index contains offsets only. No cursor is published as Json;
// all strings entering a final value own their storage. The scanner follows
// the validated single-pass TAST implementation's grammar and numeric rules.
type argonautTextToken struct{ start, end, next uint32 }
type argonautTextDocument struct {
	text   string
	tokens []argonautTextToken
}
type argonautTextCursor struct {
	document *argonautTextDocument
	index    uint32
}
type argonautTextParser struct {
	document argonautTextDocument
	pos      int
}

const argonautTextNormalize uint32 = 1 << 31

func argonautTextIndex(text string) (argonautTextCursor, bool) {
	if uint64(len(text)) >= uint64(argonautTextNormalize) {
		return argonautTextCursor{}, false
	}
	p := argonautTextParser{document: argonautTextDocument{text: text, tokens: make([]argonautTextToken, 0, len(text)/6+8)}}
	if !p.value(0) {
		return argonautTextCursor{}, false
	}
	p.space()
	if p.pos != len(text) {
		return argonautTextCursor{}, false
	}
	return argonautTextCursor{&p.document, 0}, true
}

func (p *argonautTextParser) space() {
	for p.pos < len(p.document.text) {
		switch p.document.text[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *argonautTextParser) take(c byte) bool {
	if p.pos < len(p.document.text) && p.document.text[p.pos] == c {
		p.pos++
		return true
	}
	return false
}

func (p *argonautTextParser) value(depth int) bool {
	p.space()
	text := p.document.text
	if p.pos == len(text) {
		return false
	}
	index, start := len(p.document.tokens), p.pos
	switch text[start] {
	case '{', '[':
		if depth >= 10000 {
			return false
		}
		object := text[start] == '{'
		end := byte(']')
		if object {
			end = '}'
		}
		p.pos++
		p.document.tokens = append(p.document.tokens, argonautTextToken{start: uint32(start)})
		p.space()
		var count, lastKey uint32
		if !p.take(end) {
			for {
				if object {
					key := uint32(len(p.document.tokens))
					if !p.string() {
						return false
					}
					p.document.tokens[key].next = lastKey
					lastKey = key
					p.space()
					if !p.take(':') {
						return false
					}
				}
				if !p.value(depth + 1) {
					return false
				}
				count++
				p.space()
				if p.take(end) {
					break
				}
				if !p.take(',') {
					return false
				}
				p.space()
			}
		}
		if object {
			count = lastKey
		}
		p.document.tokens[index].end = count
		p.document.tokens[index].next = uint32(len(p.document.tokens))
		return true
	case '"':
		return p.string()
	case 't':
		if !strings.HasPrefix(text[start:], "true") {
			return false
		}
		p.pos += 4
	case 'f':
		if !strings.HasPrefix(text[start:], "false") {
			return false
		}
		p.pos += 5
	case 'n':
		if !strings.HasPrefix(text[start:], "null") {
			return false
		}
		p.pos += 4
	default:
		if !p.number() {
			return false
		}
	}
	p.document.tokens = append(p.document.tokens, argonautTextToken{uint32(start), uint32(p.pos), uint32(index + 1)})
	return true
}

func (p *argonautTextParser) string() bool {
	text, start := p.document.text, p.pos
	if !p.take('"') {
		return false
	}
	escaped, nonASCII := false, false
	for p.pos < len(text) {
		c := text[p.pos]
		p.pos++
		if c == '"' {
			end := uint32(p.pos)
			if escaped || (nonASCII && !utf8.ValidString(text[start+1:p.pos-1])) {
				end |= argonautTextNormalize
			}
			p.document.tokens = append(p.document.tokens, argonautTextToken{uint32(start), end, uint32(len(p.document.tokens) + 1)})
			return true
		}
		if c < 0x20 {
			return false
		}
		if c >= utf8.RuneSelf {
			nonASCII = true
		}
		if c != '\\' {
			continue
		}
		escaped = true
		if p.pos == len(text) {
			return false
		}
		escape := text[p.pos]
		p.pos++
		switch escape {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
		case 'u':
			if _, ok := argonautJSONHex4(text, p.pos); !ok {
				return false
			}
			p.pos += 4
		default:
			return false
		}
	}
	return false
}

func (p *argonautTextParser) number() bool {
	text, start := p.document.text, p.pos
	p.take('-')
	if p.pos == len(text) {
		return false
	}
	if !p.take('0') {
		if text[p.pos] < '1' || text[p.pos] > '9' {
			return false
		}
		for p.pos < len(text) && text[p.pos] >= '0' && text[p.pos] <= '9' {
			p.pos++
		}
	}
	integer := true
	if p.take('.') {
		integer = false
		digits := p.pos
		for p.pos < len(text) && text[p.pos] >= '0' && text[p.pos] <= '9' {
			p.pos++
		}
		if digits == p.pos {
			return false
		}
	}
	if p.pos < len(text) && (text[p.pos] == 'e' || text[p.pos] == 'E') {
		integer = false
		p.pos++
		if !p.take('+') {
			p.take('-')
		}
		digits := p.pos
		for p.pos < len(text) && text[p.pos] >= '0' && text[p.pos] <= '9' {
			p.pos++
		}
		if digits == p.pos {
			return false
		}
	}
	if !integer || p.pos-start > 15 {
		if _, err := strconv.ParseFloat(text[start:p.pos], 64); err != nil {
			return false
		}
	}
	return true
}

func (c argonautTextCursor) kind() byte {
	if c.document == nil {
		return 0
	}
	return c.document.text[c.document.tokens[c.index].start]
}

func (c argonautTextCursor) string(owned bool) string {
	token := c.document.tokens[c.index]
	text := c.document.text[token.start+1 : (token.end&^argonautTextNormalize)-1]
	if token.end&argonautTextNormalize != 0 {
		value, ok := argonautUnquoteJSON(text)
		if !ok {
			panic("validated JSON string")
		}
		return value
	}
	if owned {
		return strings.Clone(text)
	}
	return text
}

func (c argonautTextCursor) Lookup(key string) (argonautTextCursor, bool) {
	if c.kind() == '{' {
		for at := c.document.tokens[c.index].end; at != 0; at = c.document.tokens[at].next {
			if (argonautTextCursor{c.document, at}).string(false) == key {
				return argonautTextCursor{c.document, at + 1}, true
			}
		}
	}
	return argonautTextCursor{}, false
}

// Escaping Json values use the ordinary owned parser's representation,
// including object insertion order and duplicate-key handling.
func (c argonautTextCursor) materialize() any {
	p := argonautJSONParser{text: c.document.text, pos: int(c.document.tokens[c.index].start)}
	value, ok := p.value(0)
	if !ok {
		panic("validated JSON subtree")
	}
	return value
}

func argonautTextObject(c argonautTextCursor) (argonautTextCursor, bool) { return c, c.kind() == '{' }
func argonautTextNull(c argonautTextCursor) bool                         { return c.kind() == 'n' }
func argonautTextBool(c argonautTextCursor) (bool, bool) {
	return c.kind() == 't', c.kind() == 't' || c.kind() == 'f'
}
func argonautTextString(c argonautTextCursor) (string, bool) {
	if c.kind() != '"' {
		return "", false
	}
	return c.string(true), true
}

func argonautTextNumber(c argonautTextCursor) (float64, bool) {
	k := c.kind()
	if k != '-' && (k < '0' || k > '9') {
		return 0, false
	}
	token := c.document.tokens[c.index]
	text := c.document.text[token.start:token.end]
	// Exactly representable short integers need no floating-point conversion
	// parser. Keep the sign of zero and use ParseFloat for all other tokens.
	if len(text) <= 15 {
		at, negative := 0, text[0] == '-'
		if negative {
			at++
		}
		var integer int64
		for at < len(text) && text[at] >= '0' && text[at] <= '9' {
			integer = integer*10 + int64(text[at]-'0')
			at++
		}
		if at == len(text) {
			value := float64(integer)
			if negative {
				value = -value
			}
			return value, true
		}
	}
	value, err := strconv.ParseFloat(text, 64)
	return value, err == nil
}

type argonautTextArray struct{ count int }

func (a argonautTextArray) length() int { return a.count }
func argonautTextArrayValues(c argonautTextCursor) (argonautTextArray, bool) {
	if c.kind() != '[' {
		return argonautTextArray{}, false
	}
	return argonautTextArray{int(c.document.tokens[c.index].end)}, true
}

// Streaming is a separately versioned, optional implementation. It is installed
// only after the existing text-schema admission has proved every decoder pure.
// The typedKind layout and the original text/index ABI remain unchanged.
type argonautStreamingDecoder struct {
	stream   argonautStreamWorker
	fallback argonautTextWorker
}

func argonautCompileStreamSchema(original gopurs_runtime.Value, worker argonautStreamWorker) gopurs_runtime.Value {
	tag, ok := gopurs_runtime.FunctionData[*typedKind](original)
	if !ok || tag == nil || tag.worker == nil || worker == nil {
		return original
	}
	fallback, ok := tag.textWorker.(argonautTextWorker)
	if !ok || fallback == nil {
		return original
	}
	compiled := *tag
	compiled.textWorker = argonautStreamingDecoder{worker, fallback}
	return gopurs_runtime.WithFunctionData(original, &compiled)
}

// Each attempt has private state. Failure discards every partial result and
// resumes the original decoder from the complete source. Generated workers
// never call opaque decoders or error constructors during the attempt.
type argonautStreamParser struct {
	text                 string
	pos, depth           int
	lastRaw, lastDecoded string
}

type argonautStreamWorker func(*recordDecodePlan, *fieldKind, *argonautStreamParser) (gopurs_runtime.Value, bool)

func (p *argonautStreamParser) space() {
	for p.pos < len(p.text) {
		switch p.text[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}
func (p *argonautStreamParser) peek() byte {
	p.space()
	if p.pos == len(p.text) {
		return 0
	}
	return p.text[p.pos]
}
func (p *argonautStreamParser) take(c byte) bool {
	if p.peek() != c {
		return false
	}
	p.pos++
	return true
}
func (p *argonautStreamParser) enter() bool {
	if p.depth >= 10000 {
		return false
	}
	p.depth++
	return true
}
func (p *argonautStreamParser) leave() { p.depth-- }
func (p *argonautStreamParser) string(owned bool) (string, bool) {
	p.space()
	start := p.pos
	next, end, ok := argonautStreamScanString(p.text, start)
	if !ok {
		return "", false
	}
	p.pos = next
	raw := p.text[start+1 : next-1]
	if end&argonautTextNormalize != 0 {
		if owned && raw == p.lastRaw {
			return p.lastDecoded, true
		}
		decoded, ok := argonautUnquoteJSON(raw)
		if !ok {
			return "", false
		}
		if owned {
			p.lastRaw = raw
			p.lastDecoded = decoded
		}
		return decoded, true
	}
	if owned {
		return strings.Clone(raw), true
	}
	return raw, true
}
func (p *argonautStreamParser) number() (float64, bool) {
	p.space()
	if p.pos == len(p.text) {
		return 0, false
	}
	end, value, ok := argonautStreamScanNumber(p.text, p.pos)
	if ok {
		p.pos = end
	}
	return value, ok
}
func (p *argonautStreamParser) boolean() (bool, bool) {
	p.space()
	if strings.HasPrefix(p.text[p.pos:], "true") {
		p.pos += 4
		return true, true
	}
	if strings.HasPrefix(p.text[p.pos:], "false") {
		p.pos += 5
		return false, true
	}
	return false, false
}
func (p *argonautStreamParser) null() bool {
	p.space()
	if !strings.HasPrefix(p.text[p.pos:], "null") {
		return false
	}
	p.pos += 4
	return true
}

func argonautTryStreaming(worker argonautStreamWorker, plan *recordDecodePlan, kind *fieldKind, text string) (gopurs_runtime.Value, bool) {
	if uint64(len(text)) >= uint64(argonautTextNormalize) {
		return gopurs_runtime.Value{}, false
	}
	p := argonautStreamParser{text: text}
	value, ok := worker(plan, kind, &p)
	if !ok {
		return gopurs_runtime.Value{}, false
	}
	p.space()
	if p.pos != len(text) || p.depth != 0 {
		return gopurs_runtime.Value{}, false
	}
	return value, true
}

func argonautStreamScanString(text string, start int) (int, uint32, bool) {
	if start < 0 || start >= len(text) || text[start] != '"' {
		return start, 0, false
	}
	pos := start + 1
	escaped, nonASCII := false, false
	for pos < len(text) {
		c := text[pos]
		pos++
		if c == '"' {
			end := uint32(pos)
			if escaped || (nonASCII && !utf8.ValidString(text[start+1:pos-1])) {
				end |= argonautTextNormalize
			}
			return pos, end, true
		}
		if c < 0x20 {
			return pos, 0, false
		}
		if c >= utf8.RuneSelf {
			nonASCII = true
		}
		if c != '\\' {
			continue
		}
		escaped = true
		if pos == len(text) {
			return pos, 0, false
		}
		escape := text[pos]
		pos++
		switch escape {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
		case 'u':
			if _, ok := argonautJSONHex4(text, pos); !ok {
				return pos, 0, false
			}
			pos += 4
		default:
			return pos, 0, false
		}
	}
	return pos, 0, false
}

// The same exact powers and conservative rounding conditions as Go 1.27's
// internal/strconv.atof64exact. This subset accepts at most fifteen digits
// and an exponent between -22 and 22, retaining ParseFloat for all others.
var argonautStreamDecimalPowers = [...]float64{
	1e0, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9,
	1e10, 1e11, 1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19, 1e20, 1e21, 1e22,
}

func argonautStreamScanNumber(text string, start int) (int, float64, bool) {
	if start < 0 || start >= len(text) {
		return start, 0, false
	}
	pos := start
	negative := text[pos] == '-'
	if negative {
		pos++
	}
	if pos == len(text) {
		return pos, 0, false
	}
	var magnitude uint64
	digits := 0
	if text[pos] == '0' {
		pos++
		digits++
	} else {
		if text[pos] < '1' || text[pos] > '9' {
			return pos, 0, false
		}
		for pos < len(text) && text[pos] >= '0' && text[pos] <= '9' {
			magnitude = magnitude*10 + uint64(text[pos]-'0')
			digits++
			pos++
		}
	}
	fractionDigits := 0
	if pos < len(text) && text[pos] == '.' {
		pos++
		first := pos
		for pos < len(text) && text[pos] >= '0' && text[pos] <= '9' {
			magnitude = magnitude*10 + uint64(text[pos]-'0')
			digits++
			pos++
		}
		fractionDigits = pos - first
		if fractionDigits == 0 {
			return pos, 0, false
		}
	}
	exponent := 0
	if pos < len(text) && (text[pos] == 'e' || text[pos] == 'E') {
		pos++
		exponentNegative := false
		if pos < len(text) && (text[pos] == '+' || text[pos] == '-') {
			exponentNegative = text[pos] == '-'
			pos++
		}
		first := pos
		for pos < len(text) && text[pos] >= '0' && text[pos] <= '9' {
			// Saturation only affects fast-path admission; ParseFloat receives the
			// complete source for every exponent outside the admitted interval.
			if exponent < 1000000 {
				exponent = exponent*10 + int(text[pos]-'0')
			}
			pos++
		}
		if pos == first {
			return pos, 0, false
		}
		if exponentNegative {
			exponent = -exponent
		}
	}
	exponent -= fractionDigits
	if digits <= 15 && magnitude>>52 == 0 && exponent >= -22 && exponent <= 22 {
		value := float64(magnitude)
		if negative {
			value = -value
		}
		if exponent < 0 {
			value /= argonautStreamDecimalPowers[-exponent]
		} else if exponent > 0 {
			value *= argonautStreamDecimalPowers[exponent]
		}
		return pos, value, true
	}
	value, err := strconv.ParseFloat(text[start:pos], 64)
	return pos, value, err == nil
}

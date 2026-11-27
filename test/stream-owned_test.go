package Record

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	rt "gopurs/output/gopurs_runtime"
)

func TestStreamNumberGrammarAndBits(t *testing.T) {
	count := 0
	check := func(text string) {
		count++
		old := argonautTextParser{document: argonautTextDocument{text: text}}
		oldOK := old.number()
		pos, value, ok := argonautStreamScanNumber(text, 0)
		if pos != old.pos || ok != oldOK {
			t.Fatalf("number grammar %q: (%d,%v) != (%d,%v)", text, pos, ok, old.pos, oldOK)
		}
		if ok {
			expected, err := strconv.ParseFloat(text[:pos], 64)
			if err != nil || math.Float64bits(value) != math.Float64bits(expected) {
				t.Fatalf("number bits %q: %x != %x (%v)", text, math.Float64bits(value), math.Float64bits(expected), err)
			}
		}
	}
	for _, text := range []string{"", "0", "-0", "0.0", "-0.0", "-0e-22", "-0e22", "0.000000000000001", "-0.000000000000001", "999999999999999e22", "-999999999999999e-22", "1000000000000000e22", "4503599627370495e-22", "9007199254740993", "1.7976931348623157e308", "1.7976931348623159e308", "4.9406564584124654e-324", "1e-9999", "1e9999", "-", "01", "1.", "1e", "1e+", "1e--3", "+1", "NaN", "Infinity", "--1", ".1", "1.e1"} {
		check(text)
	}
	for _, sign := range []string{"", "-"} {
		for _, mantissa := range []string{"0", "1", "999999999999999", "1000000000000000", "4503599627370495", "9007199254740993"} {
			for exponent := -400; exponent <= 400; exponent++ {
				check(fmt.Sprintf("%s%se%d", sign, mantissa, exponent))
			}
		}
	}
	rng := rand.New(rand.NewSource(90417))
	for n := 0; n < 200000; n++ {
		var text strings.Builder
		if rng.Intn(2) == 0 {
			text.WriteByte('-')
		}
		digits := 1 + rng.Intn(22)
		text.WriteByte(byte('1' + rng.Intn(9)))
		for i := 1; i < digits; i++ {
			text.WriteByte(byte('0' + rng.Intn(10)))
		}
		if rng.Intn(4) != 0 {
			text.WriteByte('.')
			for i := 0; i < 1+rng.Intn(22); i++ {
				text.WriteByte(byte('0' + rng.Intn(10)))
			}
		}
		if rng.Intn(2) == 0 {
			fmt.Fprintf(&text, "e%+d", rng.Intn(801)-400)
		}
		check(text.String())
	}
	for _, zeros := range []int{15, 22, 40, 1000} {
		check("0." + strings.Repeat("0", zeros) + "1e" + fmt.Sprint(zeros))
		check("1e" + strings.Repeat("0", zeros) + "22")
		check("1e" + strings.Repeat("9", zeros))
	}
	for _, start := range []int{-1, 1, 2} {
		if _, _, ok := argonautStreamScanNumber("0", start); ok {
			t.Fatal("invalid offset accepted", start)
		}
	}
	t.Logf("%d numbers: legacy grammar endpoints, validity and ParseFloat bits match", count)
}

func TestStreamStringGrammar(t *testing.T) {
	check := func(text string) {
		old := argonautTextParser{document: argonautTextDocument{text: text}}
		oldOK := old.string()
		pos, end, ok := argonautStreamScanString(text, 0)
		if ok != oldOK || ok && (pos != old.pos || end != old.document.tokens[0].end) {
			t.Fatalf("string grammar %q", text)
		}
	}
	for _, text := range []string{"", `""`, `"plain"`, `"é🙂"`, `"\uD800"`, `"\uD800\uDC00"`, `"\uDC00"`, `"\q"`, `"\u00"`, `"unfinished`, `"line
break"`, "\"\xff\xfe\""} {
		check(text)
	}
	rng := rand.New(rand.NewSource(37841))
	for i := 0; i < 10000; i++ {
		raw := make([]byte, rng.Intn(100))
		rng.Read(raw)
		check(`"` + string(raw) + `"`)
		encoded, _ := json.Marshal(string(raw))
		check(string(encoded))
	}
	for _, start := range []int{-1, 2, 3} {
		if _, _, ok := argonautStreamScanString(`""`, start); ok {
			t.Fatal("invalid string offset accepted", start)
		}
	}
}

func streamOwnedStrings(t *testing.T, text string) []string {
	t.Helper()
	p := argonautStreamParser{text: text}
	if !p.enter() || !p.take('[') {
		t.Fatal("array opening")
	}
	var values []string
	if !p.take(']') {
		for {
			value, ok := p.string(true)
			if !ok {
				t.Fatal("owned string")
			}
			values = append(values, value)
			if p.take(']') {
				break
			}
			if !p.take(',') {
				t.Fatal("array separator")
			}
		}
	}
	p.leave()
	p.space()
	if p.pos != len(text) || p.depth != 0 {
		t.Fatal("array end")
	}
	return values
}
func TestStreamStringsOwnStoragePerCall(t *testing.T) {
	text := `["plain","line\nvalue","line\nvalue","é🙂","\uD800"]`
	bytes := []byte(text)
	borrowed := unsafe.String(unsafe.SliceData(bytes), len(bytes))
	a, b := streamOwnedStrings(t, borrowed), streamOwnedStrings(t, borrowed)
	var expected []string
	if err := json.Unmarshal([]byte(text), &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, expected) || !reflect.DeepEqual(b, expected) {
		t.Fatal("decoded contents")
	}
	if unsafe.StringData(a[1]) != unsafe.StringData(a[2]) {
		t.Fatal("adjacent normalized immutable strings did not reuse their owned value")
	}
	for i := range a {
		if len(a[i]) > 0 && unsafe.StringData(a[i]) == unsafe.StringData(b[i]) {
			t.Fatal("string storage shared between independent calls", i)
		}
	}
	for i := range bytes {
		bytes[i] = 'x'
	}
	runtime.GC()
	if !reflect.DeepEqual(a, expected) || !reflect.DeepEqual(b, expected) {
		t.Fatal("published string retains borrowed input")
	}
}

func TestStreamDepthAndCompleteInput(t *testing.T) {
	var nested func(*argonautStreamParser) (rt.Value, bool)
	nested = func(p *argonautStreamParser) (rt.Value, bool) {
		if p.take('[') {
			if !p.enter() {
				return rt.Value{}, false
			}
			v, ok := nested(p)
			if !ok || !p.take(']') {
				return rt.Value{}, false
			}
			p.leave()
			return v, true
		}
		n, ok := p.number()
		return rt.Float(n), ok
	}
	worker := argonautStreamWorker(func(_ *recordDecodePlan, _ *fieldKind, p *argonautStreamParser) (rt.Value, bool) { return nested(p) })
	for _, depth := range []int{0, 1, 9999, 10000, 10001} {
		text := strings.Repeat("[", depth) + "0" + strings.Repeat("]", depth)
		_, ok := argonautTryStreaming(worker, nil, nil, text)
		if ok != (depth <= 10000) {
			t.Fatal("depth", depth, ok)
		}
	}
	for _, text := range []string{"0x", "01", "0 null", "[0,]", "[0]x", "[0", "", "NaN"} {
		if _, ok := argonautTryStreaming(worker, nil, nil, text); ok {
			t.Fatal("incomplete or invalid source accepted", text)
		}
	}
	if _, ok := argonautTryStreaming(worker, nil, nil, " \t[0]\r\n"); !ok {
		t.Fatal("valid trailing whitespace")
	}
}

func TestStreamWrapperAdmissionAndFallback(t *testing.T) {
	var streamCalls, textCalls, fullCalls, leftCalls, rightCalls int
	plan := &recordDecodePlan{
		left:  rt.Func(func(v rt.Value) rt.Value { leftCalls++; return rt.Str("left:" + v.StrVal()) }),
		right: rt.Func(func(v rt.Value) rt.Value { rightCalls++; return rt.Str("right:" + v.StrVal()) }),
	}
	textWorker := argonautTextWorker(func(_ *recordDecodePlan, _ *fieldKind, c argonautTextCursor) argonautSchemaResult {
		textCalls++
		value, ok := argonautTextString(c)
		if !ok {
			return argonautSchemaResult{err: rt.Str("old type error")}
		}
		return argonautSchemaResult{value: rt.Str(value), ok: true}
	})
	streamWorker := argonautStreamWorker(func(_ *recordDecodePlan, _ *fieldKind, p *argonautStreamParser) (rt.Value, bool) {
		streamCalls++
		value, ok := p.string(true)
		return rt.Str(value), ok
	})
	domWorker := argonautSchemaWorker(func(_ *recordDecodePlan, _ *fieldKind, _ any) argonautSchemaResult { panic("unexpected DOM worker") })
	fallback := rt.Func(func(v rt.Value) rt.Value { fullCalls++; return rt.Str("full:" + v.StrVal()) })
	tag := &typedKind{kind: &fieldKind{tag: "String"}, errors: plan, worker: domWorker, textWorker: textWorker}
	original := rt.WithFunctionData(fallback, tag)
	compiled := argonautCompileStreamSchema(original, streamWorker)
	unchanged, _ := rt.FunctionData[*typedKind](original)
	if _, ok := unchanged.textWorker.(argonautTextWorker); !ok {
		t.Fatal("installation mutated old decoder")
	}
	reset := func() { streamCalls = 0; textCalls = 0; fullCalls = 0; leftCalls = 0; rightCalls = 0 }
	reset()
	if got := DecodeJsonStringImpl(1, fallback, compiled, `"kept"`).StrVal(); got != "right:kept" || streamCalls != 1 || rightCalls != 1 || textCalls+fullCalls+leftCalls != 0 {
		t.Fatal("stream success", got, streamCalls, textCalls, fullCalls, leftCalls, rightCalls)
	}
	reset()
	if got := DecodeJsonStringImpl(1, fallback, compiled, `null`).StrVal(); got != "left:old type error" || streamCalls != 1 || textCalls != 1 || leftCalls != 1 || fullCalls+rightCalls != 0 {
		t.Fatal("type fallback", got, streamCalls, textCalls, fullCalls, leftCalls, rightCalls)
	}
	reset()
	bad := `"kept" trailing`
	if got := DecodeJsonStringImpl(1, fallback, compiled, bad).StrVal(); got != "full:"+bad || streamCalls != 1 || fullCalls != 1 || textCalls+leftCalls+rightCalls != 0 {
		t.Fatal("complete-input fallback", got, streamCalls, textCalls, fullCalls, leftCalls, rightCalls)
	}
	reset()
	if got := DecodeJsonStringImpl(1, fallback, original, `"old"`).StrVal(); got != "right:old" || textCalls != 1 || streamCalls+fullCalls+leftCalls != 0 {
		t.Fatal("old text compatibility", got)
	}
	for _, candidate := range []rt.Value{fallback, rt.WithFunctionData(fallback, &typedKind{worker: domWorker}), rt.WithFunctionData(fallback, &typedKind{worker: domWorker, textWorker: 123})} {
		reset()
		selected := argonautCompileStreamSchema(candidate, streamWorker)
		DecodeJsonStringImpl(1, fallback, selected, `"opaque"`)
		if streamCalls != 0 || fullCalls != 1 {
			t.Fatal("unadmitted decoder ran speculative worker")
		}
	}
	unprovedTag := &typedKind{textWorker: textWorker}
	unproved := argonautCompileStreamSchema(rt.WithFunctionData(fallback, unprovedTag), streamWorker)
	if saved, _ := rt.FunctionData[*typedKind](unproved); saved != unprovedTag {
		t.Fatal("stream installed without admitted ordinary worker")
	}
	reset()
	withoutWorker := argonautCompileStreamSchema(original, nil)
	DecodeJsonStringImpl(1, fallback, withoutWorker, `"nil"`)
	if streamCalls != 0 || textCalls != 1 {
		t.Fatal("nil stream changed old text decoder")
	}
	if TextDecoderABI1 != 1 || StreamDecoderABI1 != 1 {
		t.Fatal("ABI markers")
	}
}

import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import {
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, isAbsolute, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const helper = join(root, "src/Data/Argonaut/Decode/Internal/Record");
const source = readFileSync(`${helper}.js`, "utf8");
const js = await import(`data:text/javascript;base64,${Buffer.from(source).toString("base64")}`);
const right = (value) => ({ right: value });
assert.deepEqual(js.recordNilImpl(null)(null)(right)({})(null), { right: {} });
const fallback = (object) => (proxy) => ({ object, proxy });
const selected = js.recordConsImpl(null)(null)(null)(fallback)(null)(null)(null)(null)(null)(null)(null);
assert.equal(selected, fallback);
assert.deepEqual(selected(12)(34), { object: 12, proxy: 34 });

function resolveGopursBin() {
  const configured = process.env.GOPURS_BIN;
  if (configured) {
    if (!isAbsolute(configured) && configured.includes("/")) {
      return resolve(process.cwd(), configured);
    }
    return configured;
  }
  const sibling = resolve(root, "../gopurs/bin/gopurs");
  if (existsSync(sibling)) return sibling;
  return "gopurs";
}

function hasFullRuntime(dir) {
  if (!existsSync(dir)) return false;
  let combined = "";
  for (const entry of readdirSync(dir)) {
    if (entry.endsWith(".go") && !entry.endsWith("_test.go")) {
      combined += readFileSync(join(dir, entry), "utf8");
    }
  }
  return /\bfunc\s+RecordDict5\s*\(/.test(combined) && /\bfunc\s+WithFunctionData\b/.test(combined);
}

function resolveRuntimeDir() {
  const emitted = join(root, "output/gopurs_runtime");
  if (hasFullRuntime(emitted)) return { dir: emitted, cleanup: null };

  const sibling = resolve(root, "../gopurs/runtime");
  if (hasFullRuntime(sibling)) return { dir: sibling, cleanup: null };

  const gopursBin = resolveGopursBin();
  const scratch = mkdtempSync(join(tmpdir(), "gopurs-runtime-extract-"));
  try {
    writeFileSync(join(scratch, "Minimal.purs"), "module Minimal where\nx :: Int\nx = 1\n");
    execFileSync(gopursBin, ["--sources", "Minimal.purs", "--output", "out", "--quiet"], {
      cwd: scratch,
      env: { ...process.env, GOPURS_NO_PRUNE: "1", GOPURS_DAEMON: "0" },
      stdio: ["ignore", "pipe", "pipe"],
    });
    const extracted = join(scratch, "out/gopurs_runtime");
    if (hasFullRuntime(extracted)) {
      return { dir: extracted, cleanup: () => rmSync(scratch, { recursive: true, force: true }) };
    }
    throw new Error(`Extracted runtime at ${extracted} is missing required gopurs_runtime symbols`);
  } catch (err) {
    rmSync(scratch, { recursive: true, force: true });
    throw err;
  }
}

function copyRuntimeFiles(sourceDir, targetDir) {
  mkdirSync(targetDir, { recursive: true });
  for (const entry of readdirSync(sourceDir)) {
    if (entry.endsWith("_test.go")) continue;
    if (entry.endsWith(".go") || entry.endsWith(".s")) {
      copyFileSync(join(sourceDir, entry), join(targetDir, entry));
    }
  }
}

function rewritePackage(code, pkg) {
  return code.replace(/^package\s+\w+/m, `package ${pkg}`);
}

const runtime = resolveRuntimeDir();
const work = mkdtempSync(join(tmpdir(), "gopurs-record-plan-"));
try {
  copyRuntimeFiles(runtime.dir, join(work, "output/gopurs_runtime"));
  mkdirSync(join(work, "record"), { recursive: true });
  writeFileSync(join(work, "go.mod"), "module gopurs\n\ngo 1.22\n");
  writeFileSync(join(work, "record/record.go"), readFileSync(`${helper}.go`));
  writeFileSync(join(work, "record/record_test.go"), readFileSync(join(root, "test/record-plan_test.go")));
  for (const [name, sourcePath] of [
    ["parser", resolve(root, "../gopurs-argonaut-core/src/Data/Argonaut/Parser.go")],
    ["text", join(root, "src/Data/Argonaut/Decode/Parser.go")],
  ]) {
    writeFileSync(join(work, `record/${name}.go`), rewritePackage(readFileSync(sourcePath, "utf8"), "record"));
  }
  writeFileSync(join(work, "record/stream_owned_test.go"), readFileSync(join(root, "test/stream-owned_test.go")));
  const result = spawnSync("go", ["test", "-race", "-count=1", "./record"], {
    cwd: work,
    stdio: "inherit",
    env: { ...process.env, GOWORK: "off" },
  });
  if (result.error) throw result.error;
  if (result.status !== 0) process.exitCode = result.status ?? 1;
} finally {
  rmSync(work, { recursive: true, force: true });
  if (runtime.cleanup) runtime.cleanup();
}

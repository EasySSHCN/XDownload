#!/usr/bin/env node
// adapter-regression.mjs — CI helper for the real Go adapter regression.
//
// Flow: go build (CGO_ENABLED=0) to a throwaway temp dir -> start fixture-server on port 0 ->
//   positive: runner --cases p1-chain-real.cases.json --adapter "<go adapter>"  (expect exit 0)
//   negative: runner with a faulting fixture URL (fault=503)                    (expect exit 1)
// Both runner JSON results are archived into --out-dir; temp dir and fixture server are cleaned up.
import { spawn, spawnSync } from 'node:child_process';
import { mkdtempSync, mkdirSync, rmSync, existsSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '../../..');
const runnerPath = path.resolve(repoRoot, 'mobile/tools/contract-runner/runner.mjs');
const casesPath = path.resolve(repoRoot, 'mobile/contracts/cases/p1-chain-real.cases.json');
const serverPath = path.resolve(repoRoot, 'mobile/tools/fixture-server/server.mjs');
const fixtureRoot = path.resolve(repoRoot, 'mobile/contracts/examples');

function parseArgs(argv) {
  const out = { outDir: path.resolve(repoRoot, 'build/ci/adapter-regression') };
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === '--out-dir' && argv[i + 1]) {
      out.outDir = path.resolve(argv[i + 1]);
      i += 1;
    }
  }
  return out;
}

let checks = 0;
let failures = 0;
function check(name, cond, detail = '') {
  checks += 1;
  if (cond) {
    console.log(`PASS ${name}${detail ? ` - ${detail}` : ''}`);
  } else {
    failures += 1;
    console.log(`FAIL ${name}${detail ? ` - ${detail}` : ''}`);
  }
}

const opts = parseArgs(process.argv.slice(2));
mkdirSync(opts.outDir, { recursive: true });
const tmpRoot = mkdtempSync(path.join(os.tmpdir(), 'xd-adapter-ci-'));
const binPath = path.join(tmpRoot, process.platform === 'win32' ? 'xdengine-adapter.exe' : 'xdengine-adapter');
let fixtureProc = null;
let fixtureExited = false;

function stopFixture() {
  if (!fixtureProc || fixtureExited) return Promise.resolve();
  return new Promise((resolve) => {
    const timer = setTimeout(() => {
      try { fixtureProc.kill('SIGKILL'); } catch { /* ignore */ }
      resolve();
    }, 3000);
    fixtureProc.once('exit', () => {
      clearTimeout(timer);
      fixtureExited = true;
      resolve();
    });
    try { fixtureProc.kill(); } catch { resolve(); }
  });
}

function startFixture() {
  return new Promise((resolve, reject) => {
    fixtureProc = spawn(process.execPath, [serverPath, '--root', fixtureRoot, '--port', '0'], {
      cwd: repoRoot,
      stdio: ['ignore', 'pipe', 'pipe']
    });
    let out = '';
    let err = '';
    const timer = setTimeout(() => reject(new Error(`fixture-server did not announce a port; stderr=${err}`)), 10000);
    fixtureProc.stdout.setEncoding('utf8');
    fixtureProc.stdout.on('data', (chunk) => {
      out += chunk;
      const m = out.match(/FIXTURE_LISTENING port=(\d+)/);
      if (m) {
        clearTimeout(timer);
        fixtureProc.stdout.removeAllListeners('data');
        fixtureProc.stdout.resume();
        resolve(Number(m[1]));
      }
    });
    fixtureProc.stderr.setEncoding('utf8');
    fixtureProc.stderr.on('data', (chunk) => { err += chunk; });
    fixtureProc.once('exit', (code) => {
      fixtureExited = true;
      clearTimeout(timer);
      reject(new Error(`fixture-server exited early code=${code} stderr=${err}`));
    });
  });
}

function runRunner(adapterCmd, fixtureUrl, jsonOut) {
  const res = spawnSync(
    process.execPath,
    [runnerPath, '--cases', casesPath, '--adapter', adapterCmd, '--fixture-url', fixtureUrl,
      '--json-out', jsonOut, '--timeout-ms', '10000'],
    { cwd: repoRoot, encoding: 'utf8', timeout: 90000 }
  );
  return { status: res.status, stdout: res.stdout || '', stderr: res.stderr || '', error: res.error };
}

async function main() {
  try {
    const isWin = process.platform === 'win32';
    const buildCmd = `go build -o "${binPath}" ./cmd/xdengine-adapter`;
    const t0 = Date.now();
    const build = spawnSync(isWin ? buildCmd : 'go', isWin ? [] : ['build', '-o', binPath, './cmd/xdengine-adapter'], {
      cwd: repoRoot,
      env: { ...process.env, CGO_ENABLED: '0' },
      encoding: 'utf8',
      shell: isWin,
      timeout: 300000
    });
    check('go build (CGO_ENABLED=0) succeeds', build.status === 0 && existsSync(binPath),
      `exit=${build.status} elapsedMs=${Date.now() - t0}`);
    if (build.status !== 0) {
      console.error(build.stderr || build.stdout);
      return;
    }

    const port = await startFixture();
    check('fixture-server listening', Number.isInteger(port) && port > 0, `port=${port}`);

    const positiveUrl = `http://127.0.0.1:${port}/files/sample.bin?size=65536&seed=7&slowStart=120&throttleBps=65536`;
    const positiveJson = path.join(opts.outDir, 'p1-chain-real-positive.json');
    const pos = runRunner(`"${binPath}" --bt-listen-loopback=true --data-dir "${path.join(tmpRoot, 'data-positive')}"`, positiveUrl, positiveJson);
    console.log('--- positive runner stdout ---');
    console.log(pos.stdout.trim());
    if (pos.stderr.trim()) console.log(`--- positive runner stderr ---\n${pos.stderr.trim()}`);
    check('positive exit code 0', pos.status === 0, `exit=${pos.status}`);
    check('positive prints RUNNER PASS', pos.stdout.includes('RUNNER PASS case=p1-chain-real'), '');
    check('positive JSON archived', existsSync(positiveJson), positiveJson);

    const negativeUrl = `http://127.0.0.1:${port}/files/sample.bin?size=65536&seed=7&fault=503`;
    const negativeJson = path.join(opts.outDir, 'p1-chain-real-negative.json');
    const neg = runRunner(`"${binPath}" --bt-listen-loopback=true --data-dir "${path.join(tmpRoot, 'data-negative')}"`, negativeUrl, negativeJson);
    console.log('--- negative runner stdout ---');
    console.log(neg.stdout.trim());
    if (neg.stderr.trim()) console.log(`--- negative runner stderr ---\n${neg.stderr.trim()}`);
    check('negative exit code 1 (expected)', neg.status === 1, `exit=${neg.status}`);
    check('negative prints RUNNER FAIL', neg.stderr.includes('RUNNER FAIL'), '');
    check('negative JSON archived', existsSync(negativeJson), negativeJson);
  } catch (err) {
    failures += 1;
    console.log(`FAIL regression exception - ${err && err.stack ? err.stack : String(err)}`);
  } finally {
    await stopFixture();
    try { rmSync(tmpRoot, { recursive: true, force: true, maxRetries: 3, retryDelay: 200 }); } catch { /* ignore */ }
  }
}

await main();
console.log(`REAL-ADAPTER-REGRESSION ${failures === 0 ? 'PASS' : 'FAIL'} checks=${checks} failures=${failures} out=${opts.outDir}`);
process.exit(failures === 0 ? 0 : 1);

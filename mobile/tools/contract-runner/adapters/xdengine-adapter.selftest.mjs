#!/usr/bin/env node
// xdengine-adapter.selftest.mjs — real-chain self-test for the Go enginefacade
// adapter (cmd/xdengine-adapter) driven by contract-runner's --adapter <cmd>.
//
// Flow: go build (CGO_ENABLED=0) -> start fixture-server on port 0 ->
//   positive: runner --cases p1-chain-real.cases.json --adapter "<go adapter>" (expect PASS, exit 0)
//   negative A: runner with a faulting fixture URL (expect RUNNER FAIL, exit 1)
//   negative B: raw JSONL protocol probe (E_UNSUPPORTED response + bad-json error line)
// All spawned processes are stopped and temp files removed before exit.
import { spawn, spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync, existsSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '../../../..');
const runnerPath = path.resolve(here, '../runner.mjs');
const casesPath = path.resolve(repoRoot, 'mobile/contracts/cases/p1-chain-real.cases.json');
const serverPath = path.resolve(repoRoot, 'mobile/tools/fixture-server/server.mjs');
const fixtureRoot = path.resolve(repoRoot, 'mobile/contracts/examples');

let checks = 0;
let failures = 0;
function check(name, cond, detail = '') {
  checks += 1;
  if (cond) {
    console.log(`PASS ${name}${detail ? ` — ${detail}` : ''}`);
  } else {
    failures += 1;
    console.log(`FAIL ${name}${detail ? ` — ${detail}` : ''}`);
  }
}

const tmpRoot = mkdtempSync(path.join(os.tmpdir(), 'xd-adapter-selftest-'));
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

function runRunner(casePath, adapterCmd, fixtureUrl, extra = []) {
  const res = spawnSync(
    process.execPath,
    [runnerPath, '--cases', casePath, '--adapter', adapterCmd, '--fixture-url', fixtureUrl, ...extra],
    { cwd: repoRoot, encoding: 'utf8', timeout: 60000 }
  );
  return { status: res.status, stdout: res.stdout || '', stderr: res.stderr || '', error: res.error };
}

// Raw JSONL driver for the adapter (protocol-level positive/negative checks).
function rawProtocolProbe(dataDir) {
  return new Promise((resolve) => {
    const child = spawn(binPath, ['--data-dir', dataDir], { cwd: repoRoot, stdio: ['pipe', 'pipe', 'pipe'] });
    let out = '';
    let err = '';
    child.stdout.setEncoding('utf8');
    child.stderr.setEncoding('utf8');
    child.stdout.on('data', (c) => { out += c; });
    child.stderr.on('data', (c) => { err += c; });
    const timer = setTimeout(() => {
      try { child.kill(); } catch { /* ignore */ }
      resolve({ timedOut: true, lines: out.trim().split('\n').filter(Boolean).map(safeParse), err });
    }, 15000);
    child.once('exit', (code) => {
      clearTimeout(timer);
      resolve({ code, lines: out.trim().split('\n').filter(Boolean).map(safeParse), err });
    });
    const send = (obj) => child.stdin.write(`${typeof obj === 'string' ? obj : JSON.stringify(obj)}\n`);
    send({ type: 'call', callId: 'p-start', request: { v: 1, id: 'p-start', method: 'engine.start', params: {} } });
    send({ type: 'call', callId: 'p-info', request: { v: 1, id: 'p-info', method: 'engine.info', params: {} } });
    send({ type: 'call', callId: 'p-ftp', request: { v: 1, id: 'p-ftp', method: 'task.add', params: { urls: [{ url: 'ftp://127.0.0.1/x.bin', kind: 'ftp' }] } } });
    send('{not-json');
    send({ type: 'shutdown' });
  });
}

function safeParse(line) {
  try { return JSON.parse(line); } catch { return { type: '__non_json__', raw: line.slice(0, 120) }; }
}

async function main() {
  try {
    // 1) Build the Go adapter with CGO disabled.
    const isWin = process.platform === 'win32';
    const buildCmd = `go build -o "${binPath}" ./cmd/xdengine-adapter`;
    const build = spawnSync(isWin ? buildCmd : 'go', isWin ? [] : ['build', '-o', binPath, './cmd/xdengine-adapter'], {
      cwd: repoRoot,
      env: { ...process.env, CGO_ENABLED: '0' },
      encoding: 'utf8',
      shell: isWin,
      timeout: 180000
    });
    check('go build (CGO_ENABLED=0) succeeds', build.status === 0 && existsSync(binPath), `exit=${build.status} bin=${binPath}`);
    if (build.status !== 0) {
      console.error(build.stderr || build.stdout);
      return;
    }

    // 2) Start the real fixture server on an ephemeral port.
    const port = await startFixture();
    check('fixture-server listening', Number.isInteger(port) && port > 0, `port=${port}`);
    const fixtureUrl = `http://127.0.0.1:${port}/files/sample.bin?size=65536&seed=7&slowStart=120&throttleBps=65536`;
    const dataDir1 = path.join(tmpRoot, 'data-positive');
    const adapterCmd = `"${binPath}" --bt-listen-loopback=true --data-dir "${dataDir1}"`;
    const jsonOut = path.join(tmpRoot, 'result-positive.json');

    // 3) Positive: real Go enginefacade through runner --adapter <cmd>.
    const pos = runRunner(casesPath, adapterCmd, fixtureUrl, ['--json-out', jsonOut, '--timeout-ms', '10000']);
    console.log(`--- positive runner stdout ---\n${pos.stdout.trim()}`);
    if (pos.stderr.trim()) console.log(`--- positive runner stderr ---\n${pos.stderr.trim()}`);
    check('positive runner exit code 0', pos.status === 0, `exit=${pos.status}`);
    check('positive runner prints RUNNER PASS', pos.stdout.includes('RUNNER PASS case=p1-chain-real'), '');
    check('positive result JSON written', existsSync(jsonOut), jsonOut);

    // 4) Negative A: faulting fixture URL -> engine error path -> runner FAIL (exit 1).
    const faultUrl = `http://127.0.0.1:${port}/files/sample.bin?size=65536&seed=7&fault=503`;
    const dataDir2 = path.join(tmpRoot, 'data-negative');
    const neg = runRunner(casesPath, `"${binPath}" --data-dir "${dataDir2}"`, faultUrl, ['--timeout-ms', '10000']);
    console.log(`--- negative-A runner stdout ---\n${neg.stdout.trim()}`);
    console.log(`--- negative-A runner stderr ---\n${neg.stderr.trim()}`);
    check('negative-A runner exit code 1', neg.status === 1, `exit=${neg.status}`);
    check('negative-A runner prints RUNNER FAIL', neg.stderr.includes('RUNNER FAIL'), '');

    // 5) Negative B: raw JSONL protocol — business error + bad-json error line + clean shutdown.
    const probe = await rawProtocolProbe(path.join(tmpRoot, 'data-probe'));
    const startResp = probe.lines.find((l) => l.type === 'response' && l.callId === 'p-start');
    const infoResp = probe.lines.find((l) => l.type === 'response' && l.callId === 'p-info');
    const ftpResp = probe.lines.find((l) => l.type === 'response' && l.callId === 'p-ftp');
    const badJsonErr = probe.lines.find((l) => l.type === 'error' && /bad json/i.test(l.message || ''));
    check('raw protocol engine.start ok=true', Boolean(startResp && startResp.response && startResp.response.ok === true), JSON.stringify(startResp || null));
    check('raw protocol engine.info returns caps', Boolean(infoResp && infoResp.response && infoResp.response.ok === true && Array.isArray(infoResp.response.result.caps)), '');
    check('raw protocol task.add(ftp) -> E_UNSUPPORTED', Boolean(ftpResp && ftpResp.response && ftpResp.response.ok === false && ftpResp.response.error && ftpResp.response.error.code === 'E_UNSUPPORTED'), JSON.stringify(ftpResp && ftpResp.response && ftpResp.response.error));
    check('raw protocol bad JSON -> error line', Boolean(badJsonErr), JSON.stringify(badJsonErr || null));
    check('raw protocol shutdown exit 0', probe.code === 0, `exit=${probe.code}${probe.timedOut ? ' (timed out)' : ''}`);
  } catch (err) {
    failures += 1;
    console.log(`FAIL selftest exception — ${err && err.stack ? err.stack : String(err)}`);
  } finally {
    await stopFixture();
    try { rmSync(tmpRoot, { recursive: true, force: true, maxRetries: 3, retryDelay: 200 }); } catch { /* ignore */ }
  }
}

await main();
console.log(`XDENGINE-ADAPTER-SELFTEST ${failures === 0 ? 'PASS' : 'FAIL'} checks=${checks} failures=${failures}`);
process.exit(failures === 0 ? 0 : 1);

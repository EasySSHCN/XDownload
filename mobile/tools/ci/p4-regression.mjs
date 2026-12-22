#!/usr/bin/env node
// p4-regression.mjs — CI helper for the P4/W-13 contract cases on the REAL Go adapter.
//
// Flow: go build (CGO_ENABLED=0) to a throwaway temp dir -> start fixture-server on port 0 ->
//   for each p4-*.cases.json: runner --cases <file> --adapter "<go adapter>" --var base=<fixture>
//   with its own data dir (fresh engine state, seq starts at 1) -> archive JSON results.
// Extra behavioural checks that the case DSL cannot express:
//   - globalLimitBps=65536 on a 262144-byte download actually throttles (s06-limit-completed >= 2500ms).
// Cleanup: fixture server stopped, temp dir removed.
import { spawn, spawnSync } from 'node:child_process';
import { mkdtempSync, mkdirSync, rmSync, existsSync, readFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '../../..');
const runnerPath = path.resolve(repoRoot, 'mobile/tools/contract-runner/runner.mjs');
const serverPath = path.resolve(repoRoot, 'mobile/tools/fixture-server/server.mjs');
const fixtureRoot = path.resolve(repoRoot, 'mobile/contracts/examples');
const casesDir = path.resolve(repoRoot, 'mobile/contracts/cases');

const cases = [
  { name: 'p4-hls-checksum', file: path.resolve(casesDir, 'p4-hls-checksum.cases.json') },
  { name: 'p4-transport', file: path.resolve(casesDir, 'p4-transport.cases.json') },
];

function parseArgs(argv) {
  const out = { outDir: path.resolve(repoRoot, 'build/ci/p4-regression') };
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
const tmpRoot = mkdtempSync(path.join(os.tmpdir(), 'xd-p4-ci-'));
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

function runCase(c, adapterCmd, baseUrl, jsonOut) {
  const res = spawnSync(
    process.execPath,
    [runnerPath, '--cases', c.file, '--adapter', adapterCmd, '--var', `base=${baseUrl}`,
      '--json-out', jsonOut, '--timeout-ms', '10000'],
    { cwd: repoRoot, encoding: 'utf8', timeout: 120000 }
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
    const baseUrl = `http://127.0.0.1:${port}`;

    for (const c of cases) {
      const dataDir = path.join(tmpRoot, `data-${c.name}`);
      const adapterCmd = `"${binPath}" --bt-listen-loopback=true --data-dir "${dataDir}"`;
      const jsonOut = path.join(opts.outDir, `${c.name}.result.json`);
      const res = runCase(c, adapterCmd, baseUrl, jsonOut);
      console.log(`--- ${c.name} runner stdout ---`);
      console.log(res.stdout.trim());
      if (res.stderr.trim()) console.log(`--- ${c.name} runner stderr ---\n${res.stderr.trim()}`);
      check(`${c.name} exit code 0`, res.status === 0, `exit=${res.status}`);
      check(`${c.name} prints RUNNER PASS`, res.stdout.includes(`RUNNER PASS case=${c.name}`), '');
      check(`${c.name} JSON archived`, existsSync(jsonOut), jsonOut);
      if (!existsSync(jsonOut)) continue;

      const result = JSON.parse(readFileSync(jsonOut, 'utf8'));
      if (c.name === 'p4-transport') {
        const step = (result.steps || []).find((s) => s.id === 's06-limit-completed');
        check('p4-transport globalLimitBps throttle observed (s06 >= 2500ms)',
          !!step && step.ok === true && typeof step.durationMs === 'number' && step.durationMs >= 2500,
          `durationMs=${step ? step.durationMs : 'missing'}`);
      }
      if (c.name === 'p4-hls-checksum') {
        const ids = new Set((result.steps || []).filter((s) => s.ok).map((s) => s.id));
        check('p4-hls-checksum covered explicit HLS + auto .m3u8 + 4 algos + mismatch',
          ['s03-hls-explicit-completed', 's06-hls-auto-completed', 's08-md5-completed',
            's10-sha1-completed', 's12-sha512-completed', 's14-sha256-mismatch-failed']
            .every((id) => ids.has(id)), '');
      }
    }
  } catch (err) {
    failures += 1;
    console.log(`FAIL regression exception - ${err && err.stack ? err.stack : String(err)}`);
  } finally {
    await stopFixture();
    try { rmSync(tmpRoot, { recursive: true, force: true, maxRetries: 3, retryDelay: 200 }); } catch { /* ignore */ }
  }
}

await main();
console.log(`P4-REGRESSION ${failures === 0 ? 'PASS' : 'FAIL'} checks=${checks} failures=${failures} out=${opts.outDir}`);
process.exit(failures === 0 ? 0 : 1);

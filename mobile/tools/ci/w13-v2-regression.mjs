#!/usr/bin/env node
// w13-v2-regression.mjs — W-13 schema v2 contract-runner case regression (S4 gate).
//
// Flow:
//   1) mock positive chain  : runner --cases v2/w13-v2-mock-chain.cases.json   --adapter mock (expect exit 0)
//   2) mock negative chain  : runner --cases v2/w13-v2-mock-negative.cases.json --adapter mock (expect exit 0)
//   3) go build (CGO_ENABLED=0) cmd/xdengine-adapter -> throwaway temp dir
//   4) start fixture-server on port 0 (loopback only)
//   5) real positive chain  : runner --cases v2/w13-v2-real-chain.cases.json   --adapter <bin> (expect exit 0)
//   6) real negative chain  : runner --cases v2/w13-v2-real-negative.cases.json --adapter <bin> (expect exit 0)
// All runner JSON results are archived into --out-dir; temp dir and fixture server are cleaned up.
// All failure traffic uses the local loopback (closed port); no external network is touched.
import { spawn, spawnSync } from 'node:child_process';
import { mkdtempSync, mkdirSync, rmSync, existsSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '../../..');
const runnerPath = path.resolve(repoRoot, 'mobile/tools/contract-runner/runner.mjs');
const serverPath = path.resolve(repoRoot, 'mobile/tools/fixture-server/server.mjs');
const fixtureRoot = path.resolve(repoRoot, 'mobile/contracts/examples');
const casesDir = path.resolve(repoRoot, 'mobile/contracts/cases/v2');

function parseArgs(argv) {
  const out = { outDir: path.resolve(repoRoot, 'build/ci/w13-v2-regression') };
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
const tmpRoot = mkdtempSync(path.join(os.tmpdir(), 'xd-w13v2-ci-'));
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

function runRunner({ cases, adapter, fixtureUrl, base, jsonOut, timeoutMs = 10000 }) {
  const args = [runnerPath, '--cases', cases, '--adapter', adapter, '--schema',
    path.resolve(repoRoot, 'mobile/contracts/v2/engine-api.v2.schema.json'),
    '--json-out', jsonOut, '--timeout-ms', String(timeoutMs)];
  if (base) args.push('--var', `base=${base}`);
  if (fixtureUrl) args.push('--fixture-url', fixtureUrl);
  const res = spawnSync(process.execPath, args, { cwd: repoRoot, encoding: 'utf8', timeout: 120000 });
  return { status: res.status, stdout: res.stdout || '', stderr: res.stderr || '', error: res.error };
}

async function main() {
  try {
    const isWin = process.platform === 'win32';

    // 1) mock positive
    {
      const r = runRunner({
        cases: path.join(casesDir, 'w13-v2-mock-chain.cases.json'),
        adapter: 'mock',
        jsonOut: path.join(opts.outDir, 'w13-v2-mock-chain.result.json')
      });
      check('mock v2 chain runner exit=0', r.status === 0,
        (r.stdout.split('\n').find((l) => l.startsWith('RUNNER')) || r.stderr.slice(0, 300)).trim());
    }
    // 2) mock negative
    {
      const r = runRunner({
        cases: path.join(casesDir, 'w13-v2-mock-negative.cases.json'),
        adapter: 'mock',
        jsonOut: path.join(opts.outDir, 'w13-v2-mock-negative.result.json')
      });
      check('mock v2 negative runner exit=0', r.status === 0,
        (r.stdout.split('\n').find((l) => l.startsWith('RUNNER')) || r.stderr.slice(0, 300)).trim());
    }

    // 3) go build adapter
    const t0 = Date.now();
    const buildCmd = `go build -o "${binPath}" ./cmd/xdengine-adapter`;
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
    } else {
      // 4) fixture-server
      const port = await startFixture();
      const base = `http://127.0.0.1:${port}`;
      try {
        // 5) real positive (fresh data dir)
        {
          const dataDir = path.join(tmpRoot, 'data-chain');
          const r = runRunner({
            cases: path.join(casesDir, 'w13-v2-real-chain.cases.json'),
            adapter: `${isWin ? `"${binPath}"` : binPath} --bt-listen-loopback=true --data-dir "${dataDir}"`,
            base,
            jsonOut: path.join(opts.outDir, 'w13-v2-real-chain.result.json')
          });
          check('real v2 chain runner exit=0', r.status === 0,
            (r.stdout.split('\n').find((l) => l.startsWith('RUNNER')) || r.stderr.slice(0, 300)).trim());
        }
        // 6) real negative (fresh data dir)
        {
          const dataDir = path.join(tmpRoot, 'data-negative');
          const r = runRunner({
            cases: path.join(casesDir, 'w13-v2-real-negative.cases.json'),
            adapter: `${isWin ? `"${binPath}"` : binPath} --bt-listen-loopback=true --data-dir "${dataDir}"`,
            base,
            jsonOut: path.join(opts.outDir, 'w13-v2-real-negative.result.json')
          });
          check('real v2 negative runner exit=0', r.status === 0,
            (r.stdout.split('\n').find((l) => l.startsWith('RUNNER')) || r.stderr.slice(0, 300)).trim());
        }
      } finally {
        await stopFixture();
      }
    }
  } catch (err) {
    failures += 1;
    console.log(`FAIL harness - ${err.message}`);
  } finally {
    await stopFixture();
    try { rmSync(tmpRoot, { recursive: true, force: true }); } catch { /* best effort */ }
  }

  console.log(`W13-V2-REGRESSION ${failures === 0 ? 'PASS' : 'FAIL'} checks=${checks} failures=${failures} out=${opts.outDir}`);
  process.exit(failures === 0 ? 0 : 1);
}

main();

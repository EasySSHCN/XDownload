#!/usr/bin/env node
// selftest.mjs — fixture-server 自测（零依赖 Node；每个场景自起子进程、结束必停，不留后台进程）
//
// 用法（XDownload 仓库根）：
//   node mobile/tools/fixture-server/selftest.mjs
// 退出码：0 = 全部通过；1 = 有失败项。
//
// 覆盖：healthz / 普通 200 全量 / HEAD / Range 206+Content-Range / 续传二次 Range /
// open-ended / suffix / 416 / ETag 匹配与变化(If-Range) / slowStart /
// 限速（token bucket 测速上界）/ fault-once 500→200 / /fault/status once /
// drop 断流后 Range 续传 / --no-range / --no-etag / 日志文件。

import { spawn } from 'node:child_process';
import { readFileSync, existsSync, rmSync, mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { performance } from 'node:perf_hooks';
import { hlsSegmentSeed } from './server.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const serverPath = path.join(here, 'server.mjs');
const fixturesRoot = path.resolve(here, '../../contracts/examples');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

let checks = 0;
let failures = 0;
function check(name, cond, detail = '') {
  checks += 1;
  if (cond) {
    console.log(`PASS ${name}${detail ? ' — ' + detail : ''}`);
  } else {
    failures += 1;
    console.error(`FAIL ${name}${detail ? ' — ' + detail : ''}`);
  }
}

function startServer(extraArgs) {
  const args = [serverPath, '--root', fixturesRoot, '--port', '0', ...extraArgs];
  const child = spawn(process.execPath, args, { stdio: ['ignore', 'pipe', 'pipe'], windowsHide: true });
  let out = '';
  let err = '';
  return new Promise((resolve, reject) => {
    let resolved = false;
    const timer = setTimeout(() => {
      if (resolved) return;
      resolved = true;
      try {
        child.kill();
      } catch {
        /* ignore */
      }
      reject(new Error(`server start timeout; stdout=${out} stderr=${err}`));
    }, 8000);
    child.stdout.setEncoding('utf8');
    child.stdout.on('data', (chunk) => {
      out += chunk;
      const m = /FIXTURE_LISTENING port=(\d+)/.exec(out);
      if (m && !resolved) {
        resolved = true;
        clearTimeout(timer);
        resolve({
          child,
          port: Number(m[1]),
          stdout: () => out,
          stderr: () => err
        });
      }
    });
    child.stderr.setEncoding('utf8');
    child.stderr.on('data', (chunk) => {
      err += chunk;
    });
    child.on('exit', (code) => {
      if (!resolved) {
        resolved = true;
        clearTimeout(timer);
        reject(new Error(`server exited early code=${code}; stderr=${err}`));
      }
    });
  });
}

async function stopServer(handle) {
  if (!handle || !handle.child || handle.child.exitCode !== null) return;
  await new Promise((resolve) => {
    const t = setTimeout(() => {
      try {
        handle.child.kill('SIGKILL');
      } catch {
        /* ignore */
      }
      resolve();
    }, 1500);
    handle.child.once('exit', () => {
      clearTimeout(t);
      resolve();
    });
    try {
      handle.child.kill();
    } catch {
      clearTimeout(t);
      resolve();
    }
  });
}

async function bodyOf(res) {
  return Buffer.from(await res.arrayBuffer());
}

async function main() {
  const tmpDir = mkdtempSync(path.join(tmpdir(), 'xd-fixture-selftest-'));
  const logPath = path.join(tmpDir, 'fixture.log');
  const handles = [];
  try {
    // ---------- 场景 1：默认（Range/ETag/日志/fault query/slowStart/drop） ----------
    const s = await startServer(['--log-file', logPath]);
    handles.push(s);
    const base = `http://127.0.0.1:${s.port}`;
    check('server prints FIXTURE_LISTENING with real port', /FIXTURE_LISTENING port=\d+/.test(s.stdout()), `port=${s.port}`);

    let r = await fetch(`${base}/healthz`);
    let text = await r.text();
    check('GET /healthz -> 200 ok', r.status === 200 && text === 'ok', `status=${r.status} body=${JSON.stringify(text)}`);

    const fileName = 'task-add.request.json';
    const localFile = readFileSync(path.join(fixturesRoot, fileName));
    r = await fetch(`${base}/files/${fileName}`);
    let b = await bodyOf(r);
    check(
      'GET /files/<name> -> 200 full file',
      r.status === 200 && b.length === localFile.length && b.equals(localFile),
      `status=${r.status} bytes=${b.length}`
    );
    check('full response has Content-Length + Accept-Ranges + ETag', r.headers.get('content-length') === String(localFile.length) && r.headers.get('accept-ranges') === 'bytes' && !!r.headers.get('etag'), `etag=${r.headers.get('etag')}`);

    r = await fetch(`${base}/files/${fileName}`, { method: 'HEAD' });
    b = await bodyOf(r);
    check(
      'HEAD /files/<name> -> 200 no body, same Content-Length',
      r.status === 200 && b.length === 0 && r.headers.get('content-length') === String(localFile.length),
      `status=${r.status} bytes=${b.length} cl=${r.headers.get('content-length')}`
    );

    r = await fetch(`${base}/files/..%2F..%2FREADME.md`);
    check('path traversal rejected', r.status === 403 || r.status === 404, `status=${r.status}`);

    const synth = `${base}/files/range.bin?size=100000&seed=7`;
    r = await fetch(synth);
    const full = await bodyOf(r);
    const etagV1 = r.headers.get('etag');
    check(
      'synthetic full 200 deterministic length',
      r.status === 200 && full.length === 100000 && !!etagV1 && r.headers.get('content-length') === '100000',
      `status=${r.status} bytes=${full.length} etag=${etagV1}`
    );

    r = await fetch(synth, { headers: { Range: 'bytes=0-9999' } });
    b = await bodyOf(r);
    check(
      'Range bytes=0-9999 -> 206 + Content-Range',
      r.status === 206 &&
        r.headers.get('content-range') === 'bytes 0-9999/100000' &&
        r.headers.get('content-length') === '10000' &&
        r.headers.get('accept-ranges') === 'bytes' &&
        b.length === 10000 &&
        b.equals(full.subarray(0, 10000)),
      `status=${r.status} content-range=${r.headers.get('content-range')} bytes=${b.length}`
    );

    r = await fetch(synth, { headers: { Range: 'bytes=10000-19999' } });
    b = await bodyOf(r);
    check(
      'resume second Range bytes=10000-19999 -> 206',
      r.status === 206 &&
        r.headers.get('content-range') === 'bytes 10000-19999/100000' &&
        b.length === 10000 &&
        b.equals(full.subarray(10000, 20000)),
      `status=${r.status} content-range=${r.headers.get('content-range')} bytes=${b.length}`
    );

    r = await fetch(synth, { headers: { Range: 'bytes=90000-' } });
    b = await bodyOf(r);
    check(
      'open-ended Range bytes=90000- -> 206 to EOF',
      r.status === 206 &&
        r.headers.get('content-range') === 'bytes 90000-99999/100000' &&
        b.equals(full.subarray(90000)),
      `status=${r.status} content-range=${r.headers.get('content-range')} bytes=${b.length}`
    );

    r = await fetch(synth, { headers: { Range: 'bytes=-500' } });
    b = await bodyOf(r);
    check(
      'suffix Range bytes=-500 -> 206 last 500 bytes',
      r.status === 206 &&
        r.headers.get('content-range') === 'bytes 99500-99999/100000' &&
        b.length === 500 &&
        b.equals(full.subarray(99500)),
      `status=${r.status} content-range=${r.headers.get('content-range')} bytes=${b.length}`
    );

    r = await fetch(synth, { headers: { Range: 'bytes=200000-' } });
    await r.arrayBuffer();
    check(
      'unsatisfiable Range -> 416 + Content-Range bytes */size',
      r.status === 416 && r.headers.get('content-range') === 'bytes */100000',
      `status=${r.status} content-range=${r.headers.get('content-range')}`
    );

    r = await fetch(synth, { headers: { Range: 'bytes=0-99', 'If-Range': etagV1 } });
    b = await bodyOf(r);
    check(
      'If-Range matching ETag -> 206',
      r.status === 206 && b.length === 100 && r.headers.get('content-range') === 'bytes 0-99/100000',
      `status=${r.status} bytes=${b.length}`
    );

    r = await fetch(synth, { headers: { Range: 'bytes=0-99', 'If-Range': '"stale-etag"' } });
    b = await bodyOf(r);
    check(
      'If-Range mismatch ETag -> 200 full',
      r.status === 200 &&
        b.length === 100000 &&
        r.headers.get('content-range') === null &&
        b.equals(full),
      `status=${r.status} bytes=${b.length}`
    );

    const synthV2 = `${synth}&etag=v2`;
    r = await fetch(synthV2, { headers: { Range: 'bytes=0-99', 'If-Range': etagV1 } });
    b = await bodyOf(r);
    const etagV2 = r.headers.get('etag');
    check(
      'ETag changed (v1 -> v2) + old If-Range -> 200 full',
      r.status === 200 &&
        b.length === 100000 &&
        etagV2 !== etagV1 &&
        r.headers.get('content-range') === null,
      `status=${r.status} bytes=${b.length} etagNew=${etagV2}`
    );
    r = await fetch(synthV2, { headers: { Range: 'bytes=0-99' } });
    b = await bodyOf(r);
    check(
      'ETag v2 + no If-Range Range -> 206',
      r.status === 206 && b.length === 100 && r.headers.get('content-range') === 'bytes 0-99/100000',
      `status=${r.status} content-range=${r.headers.get('content-range')}`
    );

    const t0 = performance.now();
    r = await fetch(`${base}/files/slow.bin?size=64&seed=1&slowStart=200`);
    b = await bodyOf(r);
    const slowMs = performance.now() - t0;
    check(
      'slowStart=200 delays first byte (~>=180ms)',
      r.status === 200 && b.length === 64 && slowMs >= 180,
      `elapsedMs=${slowMs.toFixed(1)}`
    );

    r = await fetch(`${base}/files/x.bin?fault=503`);
    await r.arrayBuffer();
    check('query fault=503 -> 503', r.status === 503, `status=${r.status}`);

    // drop-after 断流 + 续传
    const dropUrl = `${base}/files/drop.bin?size=100000&seed=7&dropAfter=1234`;
    let dropRejected = false;
    let dropDetail = '';
    try {
      const rr = await fetch(dropUrl);
      const bb = await bodyOf(rr);
      dropDetail = `unexpected success bytes=${bb.length}`;
    } catch (err) {
      dropRejected = true;
      dropDetail = (err && err.cause && err.cause.code) || (err && err.message) || String(err);
    }
    check('dropAfter=1234 interrupts connection', dropRejected, dropDetail);

    r = await fetch(`${base}/files/drop.bin?size=100000&seed=7`, {
      headers: { Range: 'bytes=1234-29999' }
    });
    b = await bodyOf(r);
    check(
      'after drop, Range bytes=1234-29999 resumes -> 206 and content matches',
      r.status === 206 &&
        r.headers.get('content-range') === 'bytes 1234-29999/100000' &&
        b.length === 28766 &&
        b.equals(full.subarray(1234, 30000)),
      `status=${r.status} content-range=${r.headers.get('content-range')} bytes=${b.length}`
    );

    // /fault/drop 路由同样断流；用另一文件的确定性内容做续传对比
    const faultDropUrl = `${base}/fault/drop?after=4096&size=65536&seed=11`;
    let fdRejected = false;
    let fdDetail = '';
    try {
      const rr = await fetch(faultDropUrl);
      const bb = await bodyOf(rr);
      fdDetail = `unexpected success bytes=${bb.length}`;
    } catch (err) {
      fdRejected = true;
      fdDetail = (err && err.cause && err.cause.code) || (err && err.message) || String(err);
    }
    check('/fault/drop?after=4096 interrupts connection', fdRejected, fdDetail);

    r = await fetch(`${base}/files/ref.bin?size=65536&seed=11`);
    const refFull = await bodyOf(r);
    r = await fetch(`${base}/files/ref.bin?size=65536&seed=11`, {
      headers: { Range: 'bytes=4096-8191' }
    });
    b = await bodyOf(r);
    check(
      '/fault/drop after resume Range bytes=4096-8191 -> 206 and content matches',
      r.status === 206 &&
        r.headers.get('content-range') === 'bytes 4096-8191/65536' &&
        b.length === 4096 &&
        b.equals(refFull.subarray(4096, 8192)),
      `status=${r.status} content-range=${r.headers.get('content-range')} bytes=${b.length}`
    );

    await sleep(80);
    if (existsSync(logPath)) {
      const log = readFileSync(logPath, 'utf8');
      const reqLines = log.split(/\r?\n/).filter((l) => l.includes(' REQ '));
      check(
        'log file written with request summaries (time/method/path/range/status/bytes)',
        reqLines.length > 5 &&
          /REQ ts=\S+ method=GET path=\S+ range=\S+ status=\d+ bytes=\d+/.test(log),
        `lines=${reqLines.length}`
      );
    } else {
      check('log file written', false, 'missing');
    }
    check(
      'stdout logs request summaries',
      /REQ ts=\S+ method=GET path=\S+ range=\S+ status=206 bytes=10000/.test(s.stdout()),
      'REQ status=206 present'
    );
    await stopServer(s);
    handles.pop();

    // ---------- 场景 2：--fault-once 500 与 /fault/status once ----------
    const sf = await startServer(['--fault-once', '500']);
    handles.push(sf);
    const fbase = `http://127.0.0.1:${sf.port}`;
    r = await fetch(`${fbase}/files/once.bin?size=1024&seed=1`);
    await r.arrayBuffer();
    const firstStatus = r.status;
    r = await fetch(`${fbase}/files/once.bin?size=1024&seed=1`);
    b = await bodyOf(r);
    check(
      '--fault-once 500: first /files -> 500, second -> 200 full',
      firstStatus === 500 && r.status === 200 && b.length === 1024,
      `first=${firstStatus} second=${r.status} bytes=${b.length}`
    );

    r = await fetch(`${fbase}/fault/status?code=503&once=1`);
    await r.arrayBuffer();
    const onceFirst = r.status;
    r = await fetch(`${fbase}/fault/status?code=503&once=1`);
    await r.arrayBuffer();
    check(
      '/fault/status?code=503&once=1 -> first 503, second 200',
      onceFirst === 503 && r.status === 200,
      `first=${onceFirst} second=${r.status}`
    );
    await stopServer(sf);
    handles.pop();

    // ---------- 场景 3：--no-range ----------
    const sn = await startServer(['--no-range']);
    handles.push(sn);
    const nbase = `http://127.0.0.1:${sn.port}`;
    r = await fetch(`${nbase}/files/nr.bin?size=1000&seed=5`, { headers: { Range: 'bytes=0-9' } });
    b = await bodyOf(r);
    check(
      '--no-range: Range ignored -> 200 full, Accept-Ranges none',
      r.status === 200 &&
        b.length === 1000 &&
        r.headers.get('content-range') === null &&
        r.headers.get('accept-ranges') === 'none' &&
        r.headers.get('content-length') === '1000',
      `status=${r.status} bytes=${b.length} accept-ranges=${r.headers.get('accept-ranges')}`
    );
    await stopServer(sn);
    handles.pop();

    // ---------- 场景 4：--no-etag ----------
    const se = await startServer(['--no-etag']);
    handles.push(se);
    const ebase = `http://127.0.0.1:${se.port}`;
    r = await fetch(`${ebase}/files/ne.bin?size=1000&seed=5`, {
      headers: { Range: 'bytes=0-9', 'If-Range': '"whatever"' }
    });
    b = await bodyOf(r);
    check(
      '--no-etag: no ETag, If-Range ignored, Range still 206',
      r.status === 206 && b.length === 10 && r.headers.get('etag') === null,
      `status=${r.status} bytes=${b.length} etag=${r.headers.get('etag')}`
    );
    await stopServer(se);
    handles.pop();

    // ---------- 场景 5：限速（token bucket） ----------
    const RATE = 262144; // 256 KiB/s
    const TOTAL = 262144; // 256 KiB -> 理论 1.0s
    const st = await startServer(['--throttle-bps', String(RATE), '--chunk-size', '16384']);
    handles.push(st);
    const tbase = `http://127.0.0.1:${st.port}`;
    const tStart = performance.now();
    r = await fetch(`${tbase}/files/throttle.bin?size=${TOTAL}&seed=3`);
    b = await bodyOf(r);
    const elapsedSec = (performance.now() - tStart) / 1000;
    const measuredBps = b.length / elapsedSec;
    check(
      'throttle token bucket: measured <= rate*1.15 and not early',
      r.status === 200 &&
        b.length === TOTAL &&
        measuredBps <= RATE * 1.15 &&
        elapsedSec >= (TOTAL / RATE) * 0.9,
      `bytes=${b.length} elapsedMs=${(elapsedSec * 1000).toFixed(0)} measuredBps=${measuredBps.toFixed(0)} limitBps=${RATE} upperBound=${Math.round(RATE * 1.15)}`
    );
    await stopServer(st);
    handles.pop();

    // ---------- 场景 6：HLS 点播夹具（P2 扩展）+ redirect + stall + 429 ----------
    const sp = await startServer(['--log-file', logPath]);
    handles.push(sp);
    const pbase = `http://127.0.0.1:${sp.port}`;
    const hlsQ = 'segments=4&segSize=2048&seed=11';
    r = await fetch(`${pbase}/hls/demo1/index.m3u8?${hlsQ}`);
    const playlist1 = await r.text();
    const playlistCtype = r.headers.get('content-type') || '';
    const segLines = playlist1.split('\n').filter((line) => /^seg-\d+\.ts\?/.test(line));
    check(
      'HLS playlist: 200 mpegurl, 4 segments + ENDLIST',
      r.status === 200 &&
        /mpegurl/.test(playlistCtype) &&
        playlist1.startsWith('#EXTM3U') &&
        segLines.length === 4 &&
        playlist1.trim().endsWith('#EXT-X-ENDLIST') &&
        segLines[0] === 'seg-0.ts?segSize=2048&seed=11',
      `status=${r.status} ctype=${playlistCtype} segs=${segLines.length}`
    );
    let hlsSegOk = true;
    const hlsSegs = [];
    for (let i = 0; i < 4; i += 1) {
      const sres = await fetch(`${pbase}/hls/demo1/${segLines[i]}`);
      const sbody = await bodyOf(sres);
      const exp = await fetch(`${pbase}/files/ref.bin?size=2048&seed=${hlsSegmentSeed(11, i)}`);
      const expBody = await bodyOf(exp);
      hlsSegs.push(sbody);
      if (
        sres.status !== 200 ||
        sres.headers.get('content-type') !== 'video/mp2t' ||
        sbody.length !== 2048 ||
        !sbody.equals(expBody)
      ) {
        hlsSegOk = false;
      }
    }
    check(
      'HLS segments: 4 x 2048 bytes deterministic synthetic content',
      hlsSegOk && hlsSegs.reduce((n, s) => n + s.length, 0) === 8192,
      `total=${hlsSegs.reduce((n, s) => n + s.length, 0)}`
    );
    r = await fetch(`${pbase}/hls/demo1/index.m3u8?${hlsQ}`);
    const playlist2 = await r.text();
    r = await fetch(`${pbase}/hls/demo1/${segLines[0]}`);
    const seg0again = await bodyOf(r);
    check(
      'HLS deterministic: playlist + segment repeated fetch equal',
      playlist2 === playlist1 && seg0again.equals(hlsSegs[0])
    );
    r = await fetch(`${pbase}/hls/demo1/playlist?${hlsQ}`);
    const playlistAlias = await r.text();
    check(
      'HLS playlist alias (no .m3u8 suffix): same body for explicit kind=hls cases',
      r.status === 200 && playlistAlias === playlist1 && /mpegurl/.test(r.headers.get('content-type') || '')
    );
    let rp = await fetch(`${pbase}/hls/demo1/seg-200.ts?segSize=2048&seed=11`);
    const segBad = rp.status;
    await rp.arrayBuffer();
    rp = await fetch(`${pbase}/hls/demo1/index.m3u8?segments=0`);
    const segsBad = rp.status;
    await rp.arrayBuffer();
    rp = await fetch(`${pbase}/hls/demo1/index.m3u8?segSize=0`);
    const segSizeBad = rp.status;
    await rp.arrayBuffer();
    rp = await fetch(`${pbase}/hls/demo1/index.m3u8?${hlsQ}`, { method: 'HEAD' });
    const headBody = await rp.text();
    check(
      'HLS rejects bad segment/params (400) and supports HEAD',
      segBad === 400 && segsBad === 400 && segSizeBad === 400 && rp.status === 200 && headBody === '',
      `seg200=${segBad} segments0=${segsBad} segSize0=${segSizeBad} head=${rp.status}`
    );

    const redirTarget = encodeURIComponent('/files/r.bin?size=100&seed=1');
    r = await fetch(`${pbase}/redirect?to=${redirTarget}`, { redirect: 'manual' });
    const loc = r.headers.get('location');
    await r.arrayBuffer();
    const redirFirstStatus = r.status;
    r = await fetch(`${pbase}/redirect?to=${redirTarget}&hops=2&code=301`);
    b = await bodyOf(r);
    check(
      'redirect: 302 Location -> 200 payload; hops=2 code=301 follows to target',
      redirFirstStatus === 302 && loc === '/files/r.bin?size=100&seed=1' && r.status === 200 && b.length === 100,
      `location=${loc} chainStatus=${r.status} bytes=${b.length}`
    );
    r = await fetch(`${pbase}/redirect?to=${encodeURIComponent('https://example.com/x')}`);
    const absStatus = r.status;
    await r.arrayBuffer();
    r = await fetch(`${pbase}/redirect?to=${encodeURIComponent('//evil.example/x')}`);
    const protoRelStatus = r.status;
    await r.arrayBuffer();
    check('redirect: rejects non-local targets (400)', absStatus === 400 && protoRelStatus === 400, `abs=${absStatus} protoRel=${protoRelStatus}`);

    const stallStart = performance.now();
    r = await fetch(`${pbase}/files/stall.bin?size=65536&seed=2&stallAfter=1024&stallMs=600`);
    b = await bodyOf(r);
    const stallElapsed = performance.now() - stallStart;
    check(
      'stall: 1024B then 600ms pause, body completes',
      r.status === 200 && b.length === 65536 && stallElapsed >= 550,
      `bytes=${b.length} elapsedMs=${stallElapsed.toFixed(0)}`
    );
    let abortErr = null;
    const ac = new AbortController();
    const pAbort = fetch(`${pbase}/files/stall2.bin?size=65536&seed=3&stallAfter=1024&stallMs=3000`, { signal: ac.signal });
    setTimeout(() => ac.abort(), 250);
    try {
      const ra = await pAbort;
      await ra.arrayBuffer();
    } catch (err) {
      abortErr = err;
    }
    await sleep(200);
    const stallLog = readFileSync(logPath, 'utf8');
    check(
      'stall: client abort during stall logged (stall + aborted)',
      abortErr !== null && /note=[^\n]*stall/.test(stallLog) && /note=[^\n]*aborted/.test(stallLog),
      `abort=${abortErr && abortErr.name} hasStall=${/note=[^\n]*stall/.test(stallLog)} hasAborted=${/note=[^\n]*aborted/.test(stallLog)}`
    );

    r = await fetch(`${pbase}/fault/status?code=429&once=1&retryAfter=7`);
    const first429 = r.status;
    const retryAfter = r.headers.get('retry-after');
    await r.arrayBuffer();
    r = await fetch(`${pbase}/fault/status?code=429&once=1&retryAfter=7`);
    const second429 = r.status;
    await r.arrayBuffer();
    check(
      '/fault/status 429 once + Retry-After: 7 -> second 200',
      first429 === 429 && retryAfter === '7' && second429 === 200,
      `first=${first429} retry-after=${retryAfter} second=${second429}`
    );
    await stopServer(sp);
    handles.pop();
  } finally {
    for (const h of handles) await stopServer(h);
    try {
      rmSync(tmpDir, { recursive: true, force: true });
    } catch {
      /* ignore */
    }
  }

  if (failures === 0) {
    console.log(`FIXTURE-SELFTEST PASS checks=${checks} failures=0`);
    process.exit(0);
  } else {
    console.error(`FIXTURE-SELFTEST FAIL checks=${checks} failures=${failures}`);
    process.exit(1);
  }
}

main().catch((err) => {
  console.error(`FIXTURE-SELFTEST ERROR ${err && err.stack ? err.stack : String(err)}`);
  process.exit(1);
});

#!/usr/bin/env node
// fixture-server.mjs — XDownload 手机端 P1 本地 HTTP 夹具服务器（零依赖，Node.js 内置模块）
//
// 用法：
//   node mobile/tools/fixture-server/server.mjs --root <dir> [--host 127.0.0.1] [--port 0]
//        [--no-range] [--no-etag] [--throttle-bps N] [--chunk-size N]
//        [--fault-once 500] [--etag-v1|--etag-v2] [--log-file <path>]
//        [--log-header <name[,name...]>]  （W3：把指定请求头的 SHA-256 记入日志 hdr.<lower>=<hex|->）
//
// 启动后 stdout 固定输出一行：FIXTURE_LISTENING port=<实际端口>
//
// 路由：
//   GET|HEAD /healthz                      -> 200 "ok"
//   GET|HEAD /files/<name>                 -> root 下的文件（安全路径校验）
//   GET|HEAD /files/<name>?size=N&seed=S   -> 确定性合成内容（流式生成，不占内存）
//   GET|HEAD /fault/status?code=500&once=1 -> 一次性/固定状态码（once=1：首次返回 code，再次 200）；retryAfter=秒 附 Retry-After
//   GET|HEAD /fault/drop?after=N&size=M    -> 发送 N 字节后销毁连接（续传测试）
//   GET|HEAD /hls/<name>/index.m3u8        -> HLS 点播清单（segments/segSize/seed 可配，默认 10 段 × 64 KiB）
//   GET|HEAD /hls/<name>/seg-<i>.ts        -> HLS 分片（确定性合成内容；支持 rate/slowStart/dropAfter）
//   GET|HEAD /redirect?to=/files/x&hops=N&code=302 -> 重定向链（仅本地绝对路径 to，N 跳后落到 to）
//
// /files 查询参数：
//   size, seed         合成内容（size 字节；省略 size 则读 root 下同名文件）
//   etag=v1|v2         ETag 版本覆盖（用于验证 If-Range 版本不符 → 200 全量）
//   rate / throttleBps 本请求限速（bytes/s；0=不限速）
//   slowStart / delayMs 首包延迟毫秒（发响应头前等待）
//   dropAfter=N        发送 N 字节后断流（等价于 /fault/drop，但保留 Range/ETag 头）
//   stallAfter=N&stallMs=T  写出 N 字节后停顿 T 毫秒再继续（超时/取消夹具；不破连接）
//   fault=CODE         直接返回指定 HTTP 状态码；fault=429&retryAfter=秒 附 Retry-After
//
// 日志：每个响应结束（finish/close）时输出一行到 stdout，并可追加到 --log-file：
//   REQ ts=<ISO> method=<M> path=<path?query> range=<range|-> status=<S> bytes=<N> ...
//   可选：hdr.<name>=<sha256(value)|->（--log-header 指定；不记明文头值）、note=proxy_absolute_form（绝对 URI 请求行，即经 HTTP 代理访问）
//
// 本文件仅用于本地/CI 夹具，不是产品代码。

import http from 'node:http';
import { createHash } from 'node:crypto';
import { createReadStream, statSync, appendFileSync, mkdirSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { performance } from 'node:perf_hooks';

const DEFAULT_CHUNK = 64 * 1024;
const SYNTH_BLOCK = 4096;
const MAX_SYNTH_SIZE = 8 * 1024 * 1024 * 1024; // 8 GiB 上限，防止误传

function usage() {
  console.log(`Usage: node server.mjs --root <dir> [options]
  --host <addr>        监听地址（默认 127.0.0.1）
  --port <n>           监听端口（默认 0，自动分配）
  --root <dir>         文件夹具根目录（默认当前目录）
  --no-range           忽略 Range，始终 200 全量（Accept-Ranges: none）
  --no-etag            不发送 ETag，忽略 If-Range
  --throttle-bps <n>   默认限速 bytes/s（默认 0 = 不限速）
  --chunk-size <n>     流式分块大小（默认 ${DEFAULT_CHUNK}）
  --fault-once <code>  首个 /files 请求返回该状态码一次，之后正常
  --etag-v1 | --etag-v2  ETag 版本（默认 v1；也可用 ?etag=v2 按请求覆盖）
  --log-file <path>    追加请求摘要日志
  --log-header <names> 逗号分隔的请求头名；日志仅记录其值 SHA-256（hdr.<lower>=<hex|->）
  --help`);
}

function parseArgs(argv) {
  const opts = {
    host: '127.0.0.1',
    port: 0,
    root: process.cwd(),
    noRange: false,
    noEtag: false,
    throttleBps: 0,
    chunkSize: DEFAULT_CHUNK,
    faultOnce: null,
    etagVersion: 'v1',
    logFile: null,
    logHeaders: []
  };
  const need = (i, key) => {
    if (i + 1 >= argv.length) {
      throw new Error(`missing value for ${key}`);
    }
    return argv[i + 1];
  };
  const intArg = (raw, key, min, max) => {
    if (!/^\d+$/.test(String(raw))) throw new Error(`${key} expects a non-negative integer, got ${raw}`);
    const n = Number(raw);
    if (!Number.isSafeInteger(n) || n < min || n > max) {
      throw new Error(`${key} out of range [${min}, ${max}]: ${raw}`);
    }
    return n;
  };
  for (let i = 0; i < argv.length; i += 1) {
    let arg = argv[i];
    let inline = null;
    const eq = arg.indexOf('=');
    if (arg.startsWith('--') && eq > 0) {
      inline = arg.slice(eq + 1);
      arg = arg.slice(0, eq);
    }
    const take = () => {
      if (inline !== null) return inline;
      i += 1;
      return need(i - 1, arg);
    };
    switch (arg) {
      case '--help':
      case '-h':
        return { help: true };
      case '--host':
        opts.host = take();
        break;
      case '--port':
        opts.port = intArg(take(), '--port', 0, 65535);
        break;
      case '--root':
        opts.root = path.resolve(take());
        break;
      case '--no-range':
        opts.noRange = true;
        break;
      case '--no-etag':
        opts.noEtag = true;
        break;
      case '--throttle-bps':
        opts.throttleBps = intArg(take(), '--throttle-bps', 0, Number.MAX_SAFE_INTEGER);
        break;
      case '--chunk-size':
        opts.chunkSize = intArg(take(), '--chunk-size', 256, 8 * 1024 * 1024);
        break;
      case '--fault-once':
        opts.faultOnce = intArg(take(), '--fault-once', 100, 599);
        break;
      case '--etag-v1':
        opts.etagVersion = 'v1';
        break;
      case '--etag-v2':
        opts.etagVersion = 'v2';
        break;
      case '--log-file':
        opts.logFile = path.resolve(take());
        break;
      case '--log-header': {
        const names = String(take()).split(',').map((s) => s.trim().toLowerCase()).filter((s) => s !== '');
        if (names.length === 0) throw new Error('--log-header expects at least one header name');
        for (const n of names) {
          if (!/^[a-z0-9_-]{1,64}$/.test(n)) throw new Error(`--log-header invalid name: ${n}`);
          if (!opts.logHeaders.includes(n)) opts.logHeaders.push(n);
        }
        break;
      }
      default:
        throw new Error(`unknown argument: ${arg}`);
    }
  }
  try {
    const st = statSync(opts.root);
    if (!st.isDirectory()) throw new Error('not a directory');
  } catch (err) {
    throw new Error(`--root is not a readable directory: ${opts.root} (${err.message})`);
  }
  if (opts.logFile) {
    mkdirSync(path.dirname(opts.logFile), { recursive: true });
  }
  return opts;
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function nowIso() {
  return new Date().toISOString();
}

function logLine(opts, meta) {
  const parts = [
    `REQ`,
    `ts=${meta.ts}`,
    `method=${meta.method}`,
    `path=${meta.path}`,
    `range=${meta.range || '-'}`,
    `status=${meta.status}`,
    `bytes=${meta.bytes}`
  ];
  if (meta.etag) parts.push(`etag=${meta.etag}`);
  if (meta.rate) parts.push(`rate=${meta.rate}`);
  if (meta.headerHashes) {
    for (const [name, hex] of Object.entries(meta.headerHashes)) {
      parts.push(`hdr.${name}=${hex || '-'}`);
    }
  }
  if (meta.notes && meta.notes.length) parts.push(`note=${meta.notes.join(',')}`);
  const line = parts.join(' ');
  process.stdout.write(line + '\n');
  if (opts.logFile) {
    try {
      appendFileSync(opts.logFile, `${nowIso()} ${line}\n`);
    } catch (err) {
      process.stderr.write(`FIXTURE_LOG_ERROR ${err.message}\n`);
    }
  }
}

function makeLogOnClose(res, opts, meta) {
  res.once('close', () => {
    if (meta.logged) return;
    meta.logged = true;
    if (!res.writableFinished && !(meta.notes || []).includes('drop')) {
      meta.notes = meta.notes || [];
      meta.notes.push('aborted');
    }
    logLine(opts, meta);
  });
}

function sendSimple(req, res, opts, meta, status, body, headers = {}) {
  const buf = Buffer.isBuffer(body) ? body : Buffer.from(String(body ?? ''), 'utf8');
  meta.status = status;
  const isHead = req.method === 'HEAD';
  res.writeHead(status, {
    'Content-Type': 'text/plain; charset=utf-8',
    'Content-Length': String(buf.length),
    'Cache-Control': 'no-store',
    ...headers
  });
  if (isHead) {
    res.end();
    return;
  }
  meta.bytes = buf.length;
  res.end(buf);
}

function sendJson(req, res, opts, meta, status, obj, headers = {}) {
  sendSimple(req, res, opts, meta, status, JSON.stringify(obj), {
    'Content-Type': 'application/json; charset=utf-8',
    ...headers
  });
}

// ---------- 合成内容（确定性、可随机访问、流式、不占内存） ----------

function synthBlock(seed, blockIndex) {
  const out = Buffer.allocUnsafe(SYNTH_BLOCK);
  let state = (seed ^ Math.imul((blockIndex + 1) >>> 0, 0x9e3779b1)) >>> 0;
  if (state === 0) state = 0x6d2b79f5;
  for (let i = 0; i < SYNTH_BLOCK; i += 1) {
    state ^= state << 13;
    state >>>= 0;
    state ^= state >>> 17;
    state ^= state << 5;
    state >>>= 0;
    out[i] = state & 0xff;
  }
  return out;
}

async function* syntheticChunks(seed, start, length, chunkSize) {
  let pos = start;
  let remaining = length;
  const cache = new Map();
  const getBlock = (idx) => {
    let b = cache.get(idx);
    if (!b) {
      b = synthBlock(seed, idx);
      if (cache.size >= 2) cache.delete(cache.keys().next().value);
      cache.set(idx, b);
    }
    return b;
  };
  while (remaining > 0 && pos < start + length) {
    const take = Math.min(chunkSize, remaining);
    const buf = Buffer.allocUnsafe(take);
    let filled = 0;
    while (filled < take) {
      const blockIdx = Math.floor(pos / SYNTH_BLOCK);
      const blockOff = pos % SYNTH_BLOCK;
      const n = Math.min(take - filled, SYNTH_BLOCK - blockOff);
      getBlock(blockIdx).copy(buf, filled, blockOff, blockOff + n);
      pos += n;
      filled += n;
    }
    remaining -= take;
    yield buf;
  }
}

// ---------- Range / ETag ----------

function parseRangeHeader(header, size) {
  // 返回 { kind: 'range', start, end } | { kind: 'ignore' } | { kind: 'unsatisfiable' }
  if (typeof header !== 'string') return { kind: 'ignore' };
  const value = header.trim();
  if (!value.toLowerCase().startsWith('bytes=')) return { kind: 'ignore' };
  const spec = value.slice(6).trim();
  if (spec.includes(',')) return { kind: 'ignore' }; // 仅支持单段；多段按整包 200 处理
  const m = /^(\d*)-(\d*)$/.exec(spec);
  if (!m) return { kind: 'ignore' };
  const [, a, b] = m;
  if (a === '' && b === '') return { kind: 'ignore' };
  if (size === 0) return { kind: 'unsatisfiable' };
  if (a === '') {
    const suffix = Number(b);
    if (!Number.isSafeInteger(suffix) || suffix <= 0) return { kind: 'unsatisfiable' };
    const start = Math.max(0, size - suffix);
    return { kind: 'range', start, end: size - 1 };
  }
  const start = Number(a);
  if (!Number.isSafeInteger(start) || start < 0) return { kind: 'ignore' };
  let end = b === '' ? size - 1 : Number(b);
  if (!Number.isSafeInteger(end) || end < 0) return { kind: 'ignore' };
  if (start >= size || start > end) return { kind: 'unsatisfiable' };
  if (end >= size) end = size - 1;
  return { kind: 'range', start, end };
}

function makeEtag(version, size, tag) {
  return `"xd-${version}-${size}-${tag}"`;
}

function queryInt(search, names, fallback, max = Number.MAX_SAFE_INTEGER) {
  for (const n of names) {
    if (search.has(n)) {
      const raw = search.get(n);
      if (raw === '' || raw === null) continue;
      if (!/^\d+$/.test(raw)) return { error: `${n} expects a non-negative integer` };
      const v = Number(raw);
      if (!Number.isSafeInteger(v) || v > max) return { error: `${n} out of range` };
      return { value: v, present: true };
    }
  }
  return { value: fallback, present: false };
}

// ---------- 流式发送（token bucket 限速 + 断流注入） ----------

function writeChunk(res, buf) {
  return new Promise((resolve) => {
    if (res.destroyed || res.writableEnded) {
      resolve(false);
      return;
    }
    try {
      res.write(buf, (err) => {
        resolve(!err && !res.destroyed);
      });
    } catch {
      resolve(false);
    }
  });
}

function destroyConnection(res) {
  try {
    if (res.socket && !res.socket.destroyed) {
      res.socket.destroy();
    } else if (!res.destroyed) {
      res.destroy();
    }
  } catch {
    /* ignore */
  }
}

async function pumpBody({ res, source, rate, dropAfter, chunkSize, meta, stallAfter = null, stallMs = 0 }) {
  let written = 0;
  meta.bytes = 0;
  let stalled = false;
  if (dropAfter === 0) {
    destroyConnection(res);
    return 0;
  }
  let tokens = 0;
  let last = performance.now();
  const capacity = Math.max(1, chunkSize);
  // 速率 > 0 时，每次唤醒至少攒够 ~20ms 的额度（避免 1 字节写放大），但不大于 chunkSize
  const quantum = rate > 0 ? Math.max(1, Math.min(chunkSize, Math.floor(rate / 50))) : chunkSize;
  const refill = () => {
    const now = performance.now();
    const add = ((now - last) / 1000) * rate;
    tokens = Math.min(capacity, tokens + add);
    last = now;
  };
  const ensure = async (need) => {
    while (tokens < need) {
      if (res.destroyed) return false;
      const deficit = need - tokens;
      const waitMs = Math.max(1, Math.min(250, Math.ceil((deficit / rate) * 1000)));
      await sleep(waitMs);
      refill();
    }
    return true;
  };

  for await (const chunk of source) {
    if (res.destroyed) break;
    let offset = 0;
    while (offset < chunk.length) {
      if (res.destroyed) return written;
      let sliceLen = chunk.length - offset;
      if (rate > 0) {
        const want = Math.min(sliceLen, quantum);
        if (!(await ensure(want))) return written;
        refill();
        sliceLen = Math.min(sliceLen, Math.max(1, Math.floor(tokens)), quantum);
        tokens -= sliceLen;
      }
      if (dropAfter !== null && dropAfter !== undefined) {
        const left = dropAfter - written;
        if (left <= 0) {
          meta.notes = meta.notes || [];
          meta.notes.push('drop');
          meta.bytes = written;
          destroyConnection(res);
          return written;
        }
        sliceLen = Math.min(sliceLen, left);
      }
      if (stallAfter !== null && stallAfter !== undefined && !stalled) {
        const left = stallAfter - written;
        if (left <= 0) {
          stalled = true;
          meta.notes = meta.notes || [];
          meta.notes.push('stall');
          await sleep(stallMs);
          if (res.destroyed) return written;
          continue;
        }
        sliceLen = Math.min(sliceLen, left);
      }
      if (sliceLen <= 0) return written;
      const buf = offset === 0 && sliceLen === chunk.length ? chunk : chunk.subarray(offset, offset + sliceLen);
      const ok = await writeChunk(res, buf);
      if (!ok) {
        meta.bytes = written;
        return written;
      }
      written += sliceLen;
      offset += sliceLen;
      meta.bytes = written;
      if (dropAfter !== null && dropAfter !== undefined && written >= dropAfter) {
        meta.notes = meta.notes || [];
        meta.notes.push('drop');
        // 给已写数据一点落地时间，再硬断（Content-Length 仍是完整长度）
        await sleep(5);
        destroyConnection(res);
        return written;
      }
    }
  }
  if (!res.destroyed && !res.writableEnded) {
    res.end();
  }
  return written;
}

// ---------- 路由处理 ----------

function safeFilePath(root, name) {
  if (!name || name.includes('\0') || name.includes('\\')) return null;
  const resolved = path.resolve(root, name);
  const rootWithSep = root.endsWith(path.sep) ? root : root + path.sep;
  if (resolved !== root && !resolved.startsWith(rootWithSep)) return null;
  return resolved;
}

async function handleFiles(req, res, opts, state, url, meta) {
  if (req.method !== 'GET' && req.method !== 'HEAD') {
    sendJson(req, res, opts, meta, 405, { error: 'method_not_allowed' }, { Allow: 'GET, HEAD' });
    return;
  }
  const search = url.searchParams;

  // CLI --fault-once：首个 /files 请求返回错误一次
  if (opts.faultOnce && !state.filesFaultConsumed) {
    state.filesFaultConsumed = true;
    sendJson(req, res, opts, meta, opts.faultOnce, {
      fault: 'fault-once',
      code: opts.faultOnce,
      once: true
    });
    return;
  }

  // 查询参数直接注入状态码
  if (search.has('fault')) {
    const code = Number(search.get('fault'));
    if (Number.isInteger(code) && code >= 100 && code <= 599) {
      const ra = queryInt(search, ['retryAfter'], null, 86400);
      if (ra.error) {
        sendJson(req, res, opts, meta, 400, { error: ra.error });
        return;
      }
      const headers = ra.present ? { 'Retry-After': String(ra.value) } : {};
      sendJson(req, res, opts, meta, code, { fault: 'query', code }, headers);
      return;
    }
    sendJson(req, res, opts, meta, 400, { error: 'invalid fault code' });
    return;
  }

  let name;
  try {
    name = decodeURIComponent(url.pathname.slice('/files/'.length));
  } catch {
    sendJson(req, res, opts, meta, 400, { error: 'bad_path' });
    return;
  }

  const sizeParam = queryInt(search, ['size'], null, MAX_SYNTH_SIZE);
  if (sizeParam.error) {
    sendJson(req, res, opts, meta, 400, { error: sizeParam.error });
    return;
  }
  const seedParam = queryInt(search, ['seed'], 0, 0xffffffff);
  if (seedParam.error) {
    sendJson(req, res, opts, meta, 400, { error: seedParam.error });
    return;
  }
  const rateParam = queryInt(search, ['rate', 'throttleBps'], null, Number.MAX_SAFE_INTEGER);
  if (rateParam.error) {
    sendJson(req, res, opts, meta, 400, { error: rateParam.error });
    return;
  }
  const delayParam = queryInt(search, ['slowStart', 'delayMs', 'ttfbMs'], 0, 120000);
  if (delayParam.error) {
    sendJson(req, res, opts, meta, 400, { error: delayParam.error });
    return;
  }
  const dropParam = queryInt(search, ['dropAfter'], null, Number.MAX_SAFE_INTEGER);
  if (dropParam.error) {
    sendJson(req, res, opts, meta, 400, { error: dropParam.error });
    return;
  }
  const stallAfterParam = queryInt(search, ['stallAfter'], null, Number.MAX_SAFE_INTEGER);
  if (stallAfterParam.error) {
    sendJson(req, res, opts, meta, 400, { error: stallAfterParam.error });
    return;
  }
  const stallMsParam = queryInt(search, ['stallMs'], 0, 120000);
  if (stallMsParam.error) {
    sendJson(req, res, opts, meta, 400, { error: stallMsParam.error });
    return;
  }
  if (stallAfterParam.present && stallMsParam.value === 0) {
    sendJson(req, res, opts, meta, 400, { error: 'stallMs expects a positive integer when stallAfter is set' });
    return;
  }

  const slowStartMs = delayParam.value;
  if (slowStartMs > 0) {
    await sleep(slowStartMs);
    if (res.destroyed) return;
  }

  let size;
  let seed = seedParam.value;
  let filePath = null;
  let sourceFactory;
  const synthetic = sizeParam.present;
  if (synthetic) {
    size = sizeParam.value;
    sourceFactory = (start, len) => syntheticChunks(seed, start, len, opts.chunkSize);
  } else {
    filePath = safeFilePath(opts.root, name);
    if (!filePath) {
      sendJson(req, res, opts, meta, 403, { error: 'forbidden_path' });
      return;
    }
    let st;
    try {
      st = statSync(filePath);
    } catch {
      sendJson(req, res, opts, meta, 404, { error: 'not_found', path: name });
      return;
    }
    if (!st.isFile()) {
      sendJson(req, res, opts, meta, 404, { error: 'not_found', path: name });
      return;
    }
    size = st.size;
    sourceFactory = (start, len) =>
      createReadStream(filePath, { start, end: start + len - 1, highWaterMark: opts.chunkSize });
  }

  // ETag 版本：query etag 优先，其次 CLI --etag-v1/v2
  let etagVersion = opts.etagVersion;
  if (search.has('etag')) {
    const raw = search.get('etag') || '';
    if (!/^[A-Za-z0-9._-]{1,32}$/.test(raw)) {
      sendJson(req, res, opts, meta, 400, { error: 'invalid etag version' });
      return;
    }
    etagVersion = raw;
  }
  let etag = null;
  if (!opts.noEtag) {
    const tag = synthetic ? `seed${seed}` : `m${Math.trunc(statSync(filePath).mtimeMs)}`;
    etag = makeEtag(etagVersion, size, tag);
  }

  let rangeStart = 0;
  let rangeEnd = size - 1;
  let status = 200;
  let rangeHonored = false;
  const rangeHeader = req.headers.range;
  const ifRange = req.headers['if-range'];
  if (!opts.noRange && typeof rangeHeader === 'string' && rangeHeader.trim() !== '') {
    let ifRangeOk = true;
    if (!opts.noEtag && typeof ifRange === 'string' && ifRange.trim() !== '') {
      ifRangeOk = ifRange.trim() === etag;
    }
    if (ifRangeOk) {
      const parsed = parseRangeHeader(rangeHeader, size);
      if (parsed.kind === 'unsatisfiable') {
        sendSimple(req, res, opts, meta, 416, '', {
          'Content-Range': `bytes */${size}`,
          'Accept-Ranges': 'bytes'
        });
        return;
      }
      if (parsed.kind === 'range') {
        rangeStart = parsed.start;
        rangeEnd = parsed.end;
        status = 206;
        rangeHonored = true;
      }
    }
  }

  const bodyStart = rangeHonored ? rangeStart : 0;
  const bodyLen = rangeHonored ? rangeEnd - rangeStart + 1 : size;
  const headers = {
    'Content-Type': 'application/octet-stream',
    'Content-Length': String(bodyLen),
    'Accept-Ranges': opts.noRange ? 'none' : 'bytes',
    'Cache-Control': 'no-store',
    'X-Fixture-Size': String(size)
  };
  if (rangeHonored) headers['Content-Range'] = `bytes ${rangeStart}-${rangeEnd}/${size}`;
  if (etag) headers.ETag = etag;
  if (opts.faultOnce || state.filesFaultConsumed) headers['X-Fixture-Fault-Once'] = 'consumed';
  meta.etag = etag || '-';
  const effectiveRate = rateParam.present ? rateParam.value : opts.throttleBps;
  meta.rate = effectiveRate > 0 ? effectiveRate : '-';

  meta.status = status;
  res.writeHead(status, headers);
  if (req.method === 'HEAD') {
    res.end();
    return;
  }
  if (bodyLen === 0) {
    res.end();
    return;
  }
  const source = sourceFactory(bodyStart, bodyLen);
  await pumpBody({
    res,
    source,
    rate: effectiveRate,
    dropAfter: dropParam.value,
    chunkSize: opts.chunkSize,
    meta,
    stallAfter: stallAfterParam.value,
    stallMs: stallMsParam.value
  });
}

async function handleFaultDrop(req, res, opts, url, meta) {
  if (req.method !== 'GET' && req.method !== 'HEAD') {
    sendJson(req, res, opts, meta, 405, { error: 'method_not_allowed' }, { Allow: 'GET, HEAD' });
    return;
  }
  const search = url.searchParams;
  const afterParam = queryInt(search, ['after'], 1024, MAX_SYNTH_SIZE);
  if (afterParam.error) {
    sendJson(req, res, opts, meta, 400, { error: afterParam.error });
    return;
  }
  const after = afterParam.value;
  const sizeParam = queryInt(search, ['size'], null, MAX_SYNTH_SIZE);
  if (sizeParam.error) {
    sendJson(req, res, opts, meta, 400, { error: sizeParam.error });
    return;
  }
  const seedParam = queryInt(search, ['seed'], 0, 0xffffffff);
  if (seedParam.error) {
    sendJson(req, res, opts, meta, 400, { error: seedParam.error });
    return;
  }
  const rateParam = queryInt(search, ['rate', 'throttleBps'], null, Number.MAX_SAFE_INTEGER);
  if (rateParam.error) {
    sendJson(req, res, opts, meta, 400, { error: rateParam.error });
    return;
  }
  const size = sizeParam.present ? sizeParam.value : Math.max(1048576, after + 1024);
  meta.status = 200;
  meta.notes = meta.notes || [];
  meta.notes.push('fault-drop');
  res.writeHead(200, {
    'Content-Type': 'application/octet-stream',
    'Content-Length': String(size),
    'Accept-Ranges': 'bytes',
    'Cache-Control': 'no-store',
    'X-Fixture-Fault': `drop-after=${after}`
  });
  if (req.method === 'HEAD') {
    res.end();
    return;
  }
  if (size === 0) {
    res.end();
    return;
  }
  const rate = rateParam.present ? rateParam.value : opts.throttleBps;
  meta.rate = rate > 0 ? rate : '-';
  const source = syntheticChunks(seedParam.value, 0, size, opts.chunkSize);
  await pumpBody({
    res,
    source,
    rate,
    dropAfter: after,
    chunkSize: opts.chunkSize,
    meta
  });
}

async function handleFaultStatus(req, res, opts, state, url, meta) {
  if (req.method !== 'GET' && req.method !== 'HEAD') {
    sendJson(req, res, opts, meta, 405, { error: 'method_not_allowed' }, { Allow: 'GET, HEAD' });
    return;
  }
  const search = url.searchParams;
  const codeParam = queryInt(search, ['code'], 500, 599);
  if (codeParam.error || codeParam.value < 100) {
    sendJson(req, res, opts, meta, 400, { error: codeParam.error || 'code out of range' });
    return;
  }
  const code = codeParam.value;
  const once = search.get('once') === '1' || search.get('once') === 'true';
  const retryAfterParam = queryInt(search, ['retryAfter'], null, 86400);
  if (retryAfterParam.error) {
    sendJson(req, res, opts, meta, 400, { error: retryAfterParam.error });
    return;
  }
  const retryHeaders = retryAfterParam.present ? { 'Retry-After': String(retryAfterParam.value) } : {};
  let status = code;
  if (once) {
    const key = String(code);
    if (!state.statusOnceUsed.has(key)) {
      state.statusOnceUsed.add(key);
      status = code;
    } else {
      status = 200;
    }
  }
  if (status === 204 || status === 304) {
    meta.status = status;
    res.writeHead(status, { 'Cache-Control': 'no-store' });
    res.end();
    return;
  }
  sendJson(req, res, opts, meta, status, {
    fault: 'status',
    code: status,
    requestedCode: code,
    once
  }, { ...retryHeaders, ...(once ? { 'X-Fixture-Once': '1' } : {}) });
}

// ---------- HLS 点播夹具（W-08 P2 扩展） ----------
// /hls/<name>/index.m3u8?segments=N&segSize=B&seed=S[&rate=R]
// /hls/<name>/seg-<i>.ts?segSize=B&seed=S[&rate=R&slowStart=ms&dropAfter=N]
// 分片内容 = syntheticChunks(hlsSegmentSeed(seed, i), 0, segSize)，与 /files 合成内容同源可复算。

const HLS_DEFAULTS = { segments: 10, segSize: 65536, seed: 0 };
const REDIRECT_CODES = new Set([301, 302, 303, 307, 308]);

function hlsSegmentSeed(seed, index) {
  return (((seed >>> 0) ^ Math.imul((index + 1) >>> 0, 0x9e3779b1)) >>> 0);
}

function hlsNameOk(name) {
  return /^[A-Za-z0-9._-]{1,64}$/.test(name) && name !== '.' && name !== '..';
}

async function handleHls(req, res, opts, url, meta) {
  if (req.method !== 'GET' && req.method !== 'HEAD') {
    sendJson(req, res, opts, meta, 405, { error: 'method_not_allowed' }, { Allow: 'GET, HEAD' });
    return;
  }
  const search = url.searchParams;
  // index.m3u8 是标准路径；playlist 是无后缀别名，同一清单（供显式 kind=hls 用例使用）
  let m = /^\/hls\/([^/]+)\/(?:index\.m3u8|playlist)$/.exec(url.pathname);
  if (m) {
    let name;
    try {
      name = decodeURIComponent(m[1]);
    } catch {
      name = '';
    }
    if (!hlsNameOk(name)) {
      sendJson(req, res, opts, meta, 400, { error: 'invalid hls name' });
      return;
    }
    const segs = queryInt(search, ['segments'], HLS_DEFAULTS.segments, 200);
    const segSize = queryInt(search, ['segSize'], HLS_DEFAULTS.segSize, 16 * 1024 * 1024);
    const seed = queryInt(search, ['seed'], HLS_DEFAULTS.seed, 0xffffffff);
    const rate = queryInt(search, ['rate', 'throttleBps'], 0, Number.MAX_SAFE_INTEGER);
    if (segs.error || segs.value < 1) {
      sendJson(req, res, opts, meta, 400, { error: segs.error || 'segments expects an integer 1..200' });
      return;
    }
    if (segSize.error || segSize.value < 1) {
      sendJson(req, res, opts, meta, 400, { error: segSize.error || 'segSize expects an integer 1..16777216' });
      return;
    }
    if (seed.error) {
      sendJson(req, res, opts, meta, 400, { error: seed.error });
      return;
    }
    if (rate.error) {
      sendJson(req, res, opts, meta, 400, { error: rate.error });
      return;
    }
    const lines = ['#EXTM3U', '#EXT-X-VERSION:3', '#EXT-X-TARGETDURATION:2', '#EXT-X-MEDIA-SEQUENCE:0'];
    for (let i = 0; i < segs.value; i += 1) {
      let q = `segSize=${segSize.value}&seed=${seed.value}`;
      if (rate.value > 0) q += `&rate=${rate.value}`;
      lines.push('#EXTINF:2.000,', `seg-${i}.ts?${q}`);
    }
    lines.push('#EXT-X-ENDLIST');
    meta.notes = meta.notes || [];
    meta.notes.push('hls-playlist');
    sendSimple(req, res, opts, meta, 200, `${lines.join('\n')}\n`, {
      'Content-Type': 'application/vnd.apple.mpegurl',
      'Cache-Control': 'no-store'
    });
    return;
  }
  m = /^\/hls\/([^/]+)\/seg-(\d+)\.ts$/.exec(url.pathname);
  if (!m) {
    sendJson(req, res, opts, meta, 404, { error: 'not_found', path: url.pathname });
    return;
  }
  let name;
  try {
    name = decodeURIComponent(m[1]);
  } catch {
    name = '';
  }
  const idx = Number(m[2]);
  if (!hlsNameOk(name) || !Number.isSafeInteger(idx) || idx < 0 || idx > 199) {
    sendJson(req, res, opts, meta, 400, { error: 'invalid hls segment' });
    return;
  }
  const segSize = queryInt(search, ['segSize'], HLS_DEFAULTS.segSize, 16 * 1024 * 1024);
  const seed = queryInt(search, ['seed'], HLS_DEFAULTS.seed, 0xffffffff);
  const rate = queryInt(search, ['rate', 'throttleBps'], null, Number.MAX_SAFE_INTEGER);
  const delay = queryInt(search, ['slowStart', 'delayMs', 'ttfbMs'], 0, 120000);
  const drop = queryInt(search, ['dropAfter'], null, Number.MAX_SAFE_INTEGER);
  for (const [p, label] of [
    [segSize, 'segSize'],
    [seed, 'seed'],
    [rate, 'rate'],
    [delay, 'slowStart'],
    [drop, 'dropAfter']
  ]) {
    if (p.error) {
      sendJson(req, res, opts, meta, 400, { error: p.error || `${label} invalid` });
      return;
    }
  }
  if (segSize.value < 1) {
    sendJson(req, res, opts, meta, 400, { error: 'segSize expects an integer 1..16777216' });
    return;
  }
  if (delay.value > 0) {
    await sleep(delay.value);
    if (res.destroyed) return;
  }
  const total = segSize.value;
  const effectiveRate = rate.present ? rate.value : opts.throttleBps;
  meta.rate = effectiveRate > 0 ? effectiveRate : '-';
  meta.status = 200;
  meta.notes = meta.notes || [];
  meta.notes.push('hls-segment');
  res.writeHead(200, {
    'Content-Type': 'video/mp2t',
    'Content-Length': String(total),
    'Accept-Ranges': 'none',
    'Cache-Control': 'no-store',
    'X-Fixture-Hls': name,
    'X-Fixture-Segment': String(idx)
  });
  if (req.method === 'HEAD') {
    res.end();
    return;
  }
  const source = syntheticChunks(hlsSegmentSeed(seed.value, idx), 0, total, opts.chunkSize);
  await pumpBody({
    res,
    source,
    rate: effectiveRate,
    dropAfter: drop.value,
    chunkSize: opts.chunkSize,
    meta
  });
}

// ---------- 重定向链夹具（W-08 P2 扩展） ----------
// /redirect?to=<本地绝对路径>&hops=N&code=302；只允许以单个 "/" 开头的本地路径，避免开放跳转。
function handleRedirect(req, res, opts, url, meta) {
  if (req.method !== 'GET' && req.method !== 'HEAD') {
    sendJson(req, res, opts, meta, 405, { error: 'method_not_allowed' }, { Allow: 'GET, HEAD' });
    return;
  }
  const search = url.searchParams;
  const to = search.get('to');
  if (
    typeof to !== 'string' ||
    to.length === 0 ||
    to.length > 4096 ||
    /[\r\n]/.test(to) ||
    !to.startsWith('/') ||
    to.startsWith('//')
  ) {
    sendJson(req, res, opts, meta, 400, { error: 'invalid redirect target (local absolute path required)' });
    return;
  }
  const codeParam = queryInt(search, ['code'], 302, 599);
  const hopsParam = queryInt(search, ['hops'], 0, 10);
  if (codeParam.error || !REDIRECT_CODES.has(codeParam.value)) {
    sendJson(req, res, opts, meta, 400, { error: 'redirect code expects 301/302/303/307/308' });
    return;
  }
  if (hopsParam.error) {
    sendJson(req, res, opts, meta, 400, { error: hopsParam.error });
    return;
  }
  const code = codeParam.value;
  let location = to;
  if (hopsParam.value > 0) {
    let q = `to=${encodeURIComponent(to)}&code=${code}`;
    if (hopsParam.value - 1 > 0) q += `&hops=${hopsParam.value - 1}`;
    location = `/redirect?${q}`;
  }
  meta.status = code;
  meta.notes = meta.notes || [];
  meta.notes.push(`redirect-${code}`);
  res.writeHead(code, { Location: location, 'Content-Length': '0', 'Cache-Control': 'no-store' });
  res.end();
}

function createServer(opts) {
  const state = {
    filesFaultConsumed: false,
    statusOnceUsed: new Set()
  };
  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url || '/', `http://${req.headers.host || '127.0.0.1'}`);
    const rawTarget = req.url || '/';
    const meta = {
      ts: nowIso(),
      method: req.method || '?',
      path: `${url.pathname}${url.search}`,
      range: req.headers.range || null,
      status: 0,
      bytes: 0,
      notes: []
    };
    // 绝对 URI 请求行（http://host/path）只会在客户端经 HTTP 代理访问时出现；作为代理注入证据。
    if (/^https?:\/\//i.test(rawTarget)) meta.notes.push('proxy_absolute_form');
    if (opts.logHeaders && opts.logHeaders.length > 0) {
      meta.headerHashes = {};
      for (const name of opts.logHeaders) {
        const value = req.headers[name];
        if (typeof value === 'string') {
          meta.headerHashes[name] = createHash('sha256').update(value, 'utf8').digest('hex');
        } else if (Array.isArray(value)) {
          meta.headerHashes[name] = createHash('sha256').update(value.join(', '), 'utf8').digest('hex');
        } else {
          meta.headerHashes[name] = null;
        }
      }
    }
    makeLogOnClose(res, opts, meta);
    try {
      if (url.pathname === '/healthz') {
        if (req.method !== 'GET' && req.method !== 'HEAD') {
          sendJson(req, res, opts, meta, 405, { error: 'method_not_allowed' }, { Allow: 'GET, HEAD' });
          return;
        }
        sendSimple(req, res, opts, meta, 200, 'ok', { 'Content-Type': 'text/plain; charset=utf-8' });
        return;
      }
      if (url.pathname.startsWith('/files/')) {
        await handleFiles(req, res, opts, state, url, meta);
        return;
      }
      if (url.pathname === '/fault/status') {
        await handleFaultStatus(req, res, opts, state, url, meta);
        return;
      }
      if (url.pathname === '/fault/drop') {
        await handleFaultDrop(req, res, opts, url, meta);
        return;
      }
      if (url.pathname.startsWith('/hls/')) {
        await handleHls(req, res, opts, url, meta);
        return;
      }
      if (url.pathname === '/redirect') {
        handleRedirect(req, res, opts, url, meta);
        return;
      }
      sendJson(req, res, opts, meta, 404, { error: 'not_found', path: url.pathname });
    } catch (err) {
      process.stderr.write(`FIXTURE_REQUEST_ERROR ${err && err.stack ? err.stack : String(err)}\n`);
      if (!res.headersSent) {
        sendJson(req, res, opts, meta, 500, { error: 'fixture_internal', detail: String(err && err.message ? err.message : err) });
      } else {
        meta.notes = meta.notes || [];
        meta.notes.push('error');
        destroyConnection(res);
      }
    }
  });
  server.on('clientError', (err, socket) => {
    try {
      if (!socket.destroyed) socket.end('HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n');
    } catch {
      /* ignore */
    }
  });
  return server;
}

async function main() {
  let opts;
  try {
    opts = parseArgs(process.argv.slice(2));
  } catch (err) {
    process.stderr.write(`FIXTURE_ARG_ERROR ${err.message}\n`);
    usage();
    process.exit(2);
  }
  if (opts.help) {
    usage();
    process.exit(0);
  }
  const server = createServer(opts);
  server.on('error', (err) => {
    process.stderr.write(`FIXTURE_LISTEN_ERROR ${err.message}\n`);
    process.exit(1);
  });
  server.listen(opts.port, opts.host, () => {
    const addr = server.address();
    const port = typeof addr === 'object' && addr ? addr.port : opts.port;
    // 固定输出：实际端口
    process.stdout.write(`FIXTURE_LISTENING port=${port}\n`);
    process.stdout.write(
      `FIXTURE_CONFIG host=${opts.host} port=${port} root=${opts.root} range=${opts.noRange ? 'off' : 'on'} etag=${
        opts.noEtag ? 'off' : opts.etagVersion
      } throttleBps=${opts.throttleBps} chunkSize=${opts.chunkSize} faultOnce=${opts.faultOnce ?? 'off'}\n`
    );
  });
  const shutdown = (signal) => {
    process.stdout.write(`FIXTURE_SHUTDOWN signal=${signal}\n`);
    try {
      server.close(() => process.exit(0));
      if (typeof server.closeAllConnections === 'function') server.closeAllConnections();
      setTimeout(() => process.exit(0), 500).unref();
    } catch {
      process.exit(0);
    }
  };
  process.on('SIGINT', () => shutdown('SIGINT'));
  process.on('SIGTERM', () => shutdown('SIGTERM'));
}

const isMain = process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isMain) {
  main();
}

export { createServer, parseArgs, synthBlock, parseRangeHeader, hlsSegmentSeed };

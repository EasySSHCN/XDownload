#!/usr/bin/env node
/**
 * GW-WIRE-20261222 · gwproto.ets 纯函数面等价单测（零网络）。
 *
 * 同款路径（test-gatewaybridge.cjs 口径）：DevEco Studio 内置 typescript 转译
 * gatewaybridge.ets + gwproto.ets（纯 TS 子集、无 @kit 依赖）后在 Node 进程内断言，
 * 被 assert 的正是 assembleHap 编进 HAP 的同一份源文件。
 * gwproto 的 `import … from './gatewaybridge'` 以 require shim 喂已转译的
 * gatewaybridge 导出，保证 mapErrorCode 真源单链（errors.v2.json 20 码）。
 *
 * 真源：internal/gateway/gateway.go（线格式）+ internal/enginefacade/types.go
 * （EventsResyncResult/Event/TaskSummary）+ contracts/v2/errors.v2.json。
 * exit 0 = 全部通过；任何断言失败 exit 1。
 */
'use strict';
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const REPO = path.resolve(__dirname, '..', '..');
const ETS_DIR = path.join(REPO, 'harmony', 'entry', 'src', 'main', 'ets', 'common');
const TS_DIR = 'C:/Program Files/Huawei/DevEco Studio/tools/hvigor/hvigor/node_modules/typescript';
const ts = require(TS_DIR);

let pass = 0, fail = 0;
function check(name, fn) {
  try { fn(); pass++; console.log(`[PASS] ${name}`); }
  catch (e) { fail++; console.log(`[FAIL] ${name}: ${e.message}`); }
}
function assertEq(actual, expected, label) {
  if (actual !== expected) throw new Error(`${label || 'assertEq'}: actual=${JSON.stringify(actual)} expected=${JSON.stringify(expected)}`);
}
function assertTrue(v, label) { if (v !== true) throw new Error(`${label || 'assertTrue'}: got ${JSON.stringify(v)}`); }

// ---- 转译 gatewaybridge.ets（无依赖，先入沙盒供 require shim 复用） ----
function transpile(file) {
  const src = fs.readFileSync(path.join(ETS_DIR, file), 'utf8');
  return ts.transpileModule(src, {
    compilerOptions: { target: ts.ScriptTarget.ES2020, module: ts.ModuleKind.CommonJS },
    fileName: file,
  }).outputText;
}
const bridgeSandbox = { exports: {}, module: { exports: {} }, require: () => { throw new Error('no deps'); } };
vm.runInNewContext(transpile('gatewaybridge.ets'), bridgeSandbox);
const bridge = bridgeSandbox.exports;

// ---- 转译 gwproto.ets（require('./gatewaybridge') → 已转译导出） ----
const protoJs = transpile('gwproto.ets');
const sandbox = {
  exports: {}, module: { exports: {} },
  require: (p) => { if (String(p).endsWith('gatewaybridge')) return bridge; throw new Error('unexpected require ' + p); },
};
vm.runInNewContext(protoJs, sandbox);
const g = sandbox.exports;

// ---- 1. 配对响应校验（POST /gw/pair） ----
check('pair ok: paired=true contractVersion=2 (gateway.go handlePair shape)', () => {
  const body = JSON.stringify({ v: 2, paired: true, engine: { version: '1.4.20', abi: 2, caps: [], sessionSeq: 3, contractVersion: 2, minClientVersion: 1 } });
  const o = g.parsePairResponse(200, body);
  assertTrue(o.ok === true, 'ok');
  assertEq(o.kind, 'paired', 'kind');
  assertEq(o.contractVersion, 2, 'cv');
  assertEq(o.sessionSeq, 3, 'sessionSeq');
  assertEq(o.errCode, '', 'errCode');
});
check('pair 401 → unauthorized + E_INVALID (authorize() 统一 401)', () => {
  const o = g.parsePairResponse(401, JSON.stringify({ error: { code: 'E_INVALID', message: 'unauthorized: token required (pair first)' } }));
  assertTrue(o.ok === false);
  assertEq(o.kind, 'unauthorized', 'kind');
  assertEq(o.errCode, 'E_INVALID', 'errCode');
});
check('pair wrong contractVersion → bad-version + E_VERSION', () => {
  const body = JSON.stringify({ v: 3, paired: true, engine: { contractVersion: 3, sessionSeq: 1 } });
  const o = g.parsePairResponse(200, body);
  assertTrue(o.ok === false);
  assertEq(o.kind, 'bad-version', 'kind');
  assertEq(o.errCode, 'E_VERSION', 'errCode');
});
check('pair unreachable: 500 / malformed json / paired-missing', () => {
  assertEq(g.parsePairResponse(500, 'oops').kind, 'unreachable', '500');
  assertEq(g.parsePairResponse(500, 'oops').errCode, 'E_BAD_RESPONSE', '500 code');
  assertEq(g.parsePairResponse(200, 'not-json{').kind, 'unreachable', 'malformed');
  assertEq(g.parsePairResponse(200, JSON.stringify({ paired: false })).kind, 'unreachable', 'paired=false');
  const noEngine = g.parsePairResponse(200, JSON.stringify({ paired: true }));
  assertEq(noEngine.kind, 'unreachable', 'engine missing');
  assertEq(noEngine.contractVersion, 0, 'cv default 0');
});
check('httpStatusToErrorCode: 401/400→E_INVALID, 404→E_NOT_FOUND, 413→E_PAYLOAD_TOO_LARGE, 0→E_NETWORK, other→E_BAD_RESPONSE', () => {
  assertEq(g.httpStatusToErrorCode(401), 'E_INVALID', '401');
  assertEq(g.httpStatusToErrorCode(403), 'E_INVALID', '403');
  assertEq(g.httpStatusToErrorCode(400), 'E_INVALID', '400');
  assertEq(g.httpStatusToErrorCode(405), 'E_INVALID', '405');
  assertEq(g.httpStatusToErrorCode(404), 'E_NOT_FOUND', '404');
  assertEq(g.httpStatusToErrorCode(413), 'E_PAYLOAD_TOO_LARGE', '413');
  assertEq(g.httpStatusToErrorCode(0), 'E_NETWORK', '0');
  assertEq(g.httpStatusToErrorCode(502), 'E_BAD_RESPONSE', '502');
});
check('pair errCode feeds mapErrorCode (bridge 20 码单链)', () => {
  const e = bridge.mapErrorCode(g.parsePairResponse(401, '{}').errCode);
  assertEq(e.code, 'E_INVALID', 'code');
  assertEq(e.i18nKey, 'err.E_INVALID', 'i18nKey');
});

// ---- 2. v2 RPC 信封与响应解析（POST /gw/rpc） ----
check('buildRpcEnvelope: v=2 hard-cut + params default {} + timeoutMs passthrough', () => {
  const e1 = g.buildRpcEnvelope('gw-1', 'task.list', null);
  assertEq(e1.v, 2, 'v');
  assertEq(e1.id, 'gw-1', 'id');
  assertEq(e1.method, 'task.list', 'method');
  assertEq(JSON.stringify(e1.params), '{}', 'params default');
  assertEq(e1.timeoutMs, undefined, 'no timeout');
  const e2 = g.buildRpcEnvelope('gw-2', 'url.probe', { urls: ['https://a/f'] }, 8000);
  assertEq(JSON.stringify(e2.params), JSON.stringify({ urls: ['https://a/f'] }), 'params passthrough');
  assertEq(e2.timeoutMs, 8000, 'timeoutMs');
});
check('parseRpcResponse: result passthrough (enginefacade 原样透传)', () => {
  const body = JSON.stringify({ v: 2, id: 'gw-1', result: { items: [{ id: 'task-1', rev: 7, state: 'downloading' }], total: 1, rev: 7 } });
  const o = g.parseRpcResponse(body);
  assertTrue(o.ok === true, 'ok');
  assertEq(JSON.parse(o.resultText).items[0].id, 'task-1', 'result text');
  assertEq(o.error, null, 'no error');
});
check('parseRpcResponse: error code → mapErrorCode（未知回落 E_INTERNAL retryable=true）', () => {
  const known = g.parseRpcResponse(JSON.stringify({ v: 2, id: 'x', error: { code: 'E_VERSION', message: 'v1 rejected' } }));
  assertTrue(known.ok === false);
  assertEq(known.error.code, 'E_VERSION', 'E_VERSION');
  assertEq(known.error.retryable, false, 'retryable');
  assertEq(known.error.i18nKey, 'err.E_VERSION', 'i18nKey');
  assertEq(known.error.detail, 'v1 rejected', 'detail');
  const unknown = g.parseRpcResponse(JSON.stringify({ v: 2, id: 'x', error: { code: 'E_WEIRD', message: '?' } }));
  assertEq(unknown.error.code, 'E_INTERNAL', 'unknown fallback');
  assertEq(unknown.error.retryable, true, 'unknown retryable');
  const bad = g.parseRpcResponse('not-json{');
  assertEq(bad.error.code, 'E_BAD_RESPONSE', 'malformed');
});

// ---- 3. SSE 帧解析（GET /gw/events） ----
check('extractSseFrames: resync 首帧 + data 帧 + keepalive 注释 + 多 data 行', () => {
  const input = 'event: resync\ndata: {"v":2,"seq":9}\n\ndata: {"v":2,"seq":10,"type":"task.upsert"}\n\n: keepalive\n\n';
  const s = g.extractSseFrames(input);
  assertEq(s.frames.length, 2, 'frame count');
  assertEq(s.frames[0].event, 'resync', 'resync event');
  assertEq(s.frames[0].data, '{"v":2,"seq":9}', 'resync data');
  assertEq(s.frames[1].event, 'message', 'default event');
  assertEq(s.rest, '', 'no rest');
});
check('extractSseFrames: partial tail 留 rest（跨 chunk 帧不丢）+ CRLF 归一', () => {
  const s1 = g.extractSseFrames('event: resync\ndata: {"v":2,"seq":9}\n\ndata: {"v":2,"seq"');
  assertEq(s1.frames.length, 1, 'complete only');
  assertTrue(s1.rest.startsWith('data: {"v":2,"seq"'), 'tail kept');
  const s2 = g.extractSseFrames(s1.rest + ':1,"type":"engine.state"}\n\n');
  assertEq(s2.frames.length, 1, 'assembled');
  assertEq(JSON.parse(s2.frames[0].data).type, 'engine.state', 'assembled type');
  const crlf = g.extractSseFrames('event: resync\r\ndata: A\r\n\r\n');
  assertEq(crlf.frames.length, 1, 'crlf frame');
  assertEq(crlf.frames[0].data, 'A', 'crlf data');
});
check('parseEventFrame: v2 envelope → {seq,type,dataText}; 非 v2/畸形 → null; data:null → 空串', () => {
  const ev = g.parseEventFrame({ event: 'message', data: JSON.stringify({ v: 2, seq: 11, ts: 1, type: 'task.upsert', data: { task: { id: 't1' }, changed: ['speedBps'] } }) });
  assertEq(ev.seq, 11, 'seq');
  assertEq(ev.type, 'task.upsert', 'type');
  assertEq(JSON.parse(ev.dataText).task.id, 't1', 'dataText');
  assertTrue(g.parseEventFrame({ event: 'message', data: '{"v":1,"seq":1,"type":"x","data":{}}' }) === null, 'v1 null');
  assertTrue(g.parseEventFrame({ event: 'message', data: 'oops' }) === null, 'malformed null');
  const nullData = g.parseEventFrame({ event: 'message', data: JSON.stringify({ v: 2, seq: 12, type: 'queue.stats', data: null }) });
  assertEq(nullData.dataText, '', 'null data');
});
check('parseResyncText: CallEnvelope result（EventsResyncResult：sessionSeq/seq/tasks/reset）', () => {
  const snap = {
    v: 2, id: '', method: 'events.resync',
    result: { sessionSeq: 2, seq: 30, tasks: [{ id: 't1', state: 'downloading' }, { id: 't2', state: 'completed' }], stats: { active: 1 }, settingsRev: 4, reset: true }
  };
  const s = g.parseResyncText(JSON.stringify(snap));
  assertTrue(s !== null, 'parsed');
  assertEq(s.seq, 30, 'seq');
  assertEq(s.sessionSeq, 2, 'sessionSeq');
  assertEq(s.reset, true, 'reset');
  assertEq(s.tasks.length, 2, 'tasks');
  assertEq(s.tasks[1].id, 't2', 'task id');
  assertTrue(g.parseResyncText(JSON.stringify({ v: 2, error: { code: 'E_VERSION', message: 'x' } })) === null, 'error null');
  assertTrue(g.parseResyncText('{}') === null, 'no result null');
});

// ---- 4. 增量合并（resync 全量重建 / upsert / removed / seq 游标） ----
check('mergeResync: reset=true 清空重建 + lastSeq=max(prev, snap.seq)', () => {
  const prev = { old: { id: 'old' } };
  const op = g.mergeResync(prev, { sessionSeq: 2, seq: 40, reset: true, tasks: [{ id: 't1', state: 'waiting' }, { id: 't2', state: 'downloading' }] }, 10);
  assertEq(Object.keys(op.store).length, 2, 'cleared+filled');
  assertEq(op.store['t1'].state, 'waiting', 'task1');
  assertEq(op.count, 2, 'count');
  assertEq(op.lastSeq, 40, 'lastSeq');
  assertEq(Object.keys(prev).length, 1, 'input untouched (pure fn)');
});
check('mergeResync: reset=false 增量保留旧任务 + seq 倒退不回退游标', () => {
  const prev = { t9: { id: 't9' } };
  const op = g.mergeResync(prev, { sessionSeq: 2, seq: 5, reset: false, tasks: [{ id: 't1' }] }, 50);
  assertEq(Object.keys(op.store).length, 2, 'kept t9 + added t1');
  assertEq(op.lastSeq, 50, 'seq not regressed');
});
check('mergeUpsert / mergeRemoved: id 缺失跳过、removed 计数、删除后不残留', () => {
  let store = { t1: { id: 't1', state: 'downloading' } };
  let op = g.mergeUpsert(store, { id: 't1', state: 'completed' });
  store = op.store;
  assertEq(store['t1'].state, 'completed', 'upsert overwrite');
  op = g.mergeUpsert(store, { state: 'no-id' });
  assertEq(op.action, 'upsert-skip', 'no-id skip');
  op = g.mergeUpsert(store, { id: 't2', name: 'x' });
  store = op.store;
  assertEq(Object.keys(store).length, 2, 'added t2');
  op = g.mergeRemoved(store, { id: 't2' });
  store = op.store;
  assertEq(op.count, 1, 'removed count');
  assertEq(Object.keys(store).length, 1, 't2 gone');
  op = g.mergeRemoved(store, { id: 'zz' });
  assertEq(op.count, 0, 'miss');
});
check('taskSummaryJson: TaskSummary 对象 → JSON 文本（nxdOnTaskUpsert 直推体）', () => {
  const s = g.taskSummaryJson({ id: 'task-1', rev: 7, kind: 'magnet', state: 'downloading', name: 'example', totalBytes: 1048576, completedBytes: 524288, speedBps: 65536, etaSec: 8 });
  const p = JSON.parse(s);
  assertEq(p.state, 'downloading', 'state');
  assertEq(p.speedBps, 65536, 'speedBps (bytes/s, XdModelsV2 单位)');
});

// ---- 5. resync 增量信封（断线重连 prefill） ----
check('buildResyncEnvelope: sinceSeq>0 → {sinceSeq:n} 增量 / 0 → {} 全量', () => {
  const inc = g.buildResyncEnvelope('gw-9', 42);
  assertEq(inc.method, 'events.resync', 'method');
  assertEq(inc.v, 2, 'v');
  assertEq(JSON.stringify(inc.params), '{"sinceSeq":42}', 'incremental');
  const full = g.buildResyncEnvelope('gw-9', 0);
  assertEq(JSON.stringify(full.params), '{}', 'full');
});

// ---- 6. PAIR-PREFILL-20261222：配对页 debug prefill 纯函数（pairprefill.ets） ----
// 转译 pairprefill.ets（无 @kit 依赖，纯 TS 子集）后入沙盒
const prefillSandbox = { exports: {}, module: { exports: {} }, require: () => { throw new Error('no deps'); } };
vm.runInNewContext(transpile('pairprefill.ets'), prefillSandbox);
const pf = prefillSandbox.exports;

check('parsePairPrefill: 全参数 want → present=true + autoSubmit=1（E2E 主路径）', () => {
  const o = pf.parsePairPrefill({
    xdPairHost: '10.0.0.10', xdPairPort: '22445',
    xdPairToken: 'deadbeefdeadbeefdeadbeefdeadbeef', xdPairAutoSubmit: '1'
  });
  assertTrue(o.present === true, 'present');
  assertEq(o.host, '10.0.0.10', 'host');
  assertEq(o.port, '22445', 'port');
  assertEq(o.token, 'deadbeefdeadbeefdeadbeefdeadbeef', 'token');
  assertTrue(o.autoSubmit === true, 'autoSubmit');
});

check('parsePairPrefill: autoSubmit 真值域（true/1→true；0/缺失→false）+ host 缺失→present=false + 错值 token 原样透传', () => {
  assertTrue(pf.parsePairPrefill({ xdPairHost: 'h', xdPairAutoSubmit: 'true' }).autoSubmit === true, "'true'");
  assertTrue(pf.parsePairPrefill({ xdPairHost: 'h', xdPairAutoSubmit: 1 }).autoSubmit === true, 'number 1');
  assertTrue(pf.parsePairPrefill({ xdPairHost: 'h', xdPairAutoSubmit: '0' }).autoSubmit === false, "'0'");
  assertTrue(pf.parsePairPrefill({ xdPairHost: 'h' }).autoSubmit === false, 'missing');
  const wrong = pf.parsePairPrefill({ xdPairHost: 'h', xdPairToken: 'wrong-token' });
  assertEq(wrong.token, 'wrong-token', 'wrong token passthrough (401 path)');
  assertTrue(pf.parsePairPrefill({ xdPairToken: 'x' }).present === false, 'no host');
  assertTrue(pf.parsePairPrefill({ xdPairHost: '  ' }).present === false, 'blank host');
  assertTrue(pf.parsePairPrefill(undefined).present === false, 'no params');
});

check('buildPairPrefillUrl: host+port → http://h:p（LAN debug 网关 http）+ 带 scheme 透传 + 空 host 空 URL', () => {
  assertEq(pf.buildPairPrefillUrl('10.0.0.10', '22445'), 'http://10.0.0.10:22445', 'host:port');
  assertEq(pf.buildPairPrefillUrl('10.0.0.10', ''), 'http://10.0.0.10', 'no port');
  assertEq(pf.buildPairPrefillUrl('https://api.xdownload.cn/', '443'), 'https://api.xdownload.cn/', 'scheme passthrough');
  assertEq(pf.buildPairPrefillUrl('', '22445'), '', 'empty host');
});

// ---- 7. GW-ROBUST-20261223：网络错误分类 / 非200响应体 / 退避抖动 / 持久化预检 ----
check('classifyNetError: timeout/refused/reset/dns/other（大小写不敏感）', () => {
  assertEq(g.classifyNetError('connect Timeout after 8000ms'), 'timeout', 'timeout');
  assertEq(g.classifyNetError('socket connect Timed Out'), 'timeout', 'timed out');
  assertEq(g.classifyNetError('ECONNREFUSED 127.0.0.1:22445'), 'refused', 'refused');
  assertEq(g.classifyNetError('connection REFUSED'), 'refused', 'refused uc');
  assertEq(g.classifyNetError('connection was RESET by peer'), 'reset', 'reset');
  assertEq(g.classifyNetError('stream ABORTED'), 'reset', 'aborted');
  assertEq(g.classifyNetError('getaddrinfo ENOTFOUND host'), 'dns', 'dns');
  assertEq(g.classifyNetError('Failed to RESOLVE host'), 'dns', 'resolve');
  assertEq(g.classifyNetError('some other failure'), 'other', 'other');
  assertEq(g.classifyNetError(''), 'other', 'empty');
});
check('netKindToErrorCode: timeout → E_TIMEOUT / 其余 → E_NETWORK', () => {
  assertEq(g.netKindToErrorCode('timeout'), 'E_TIMEOUT', 'timeout');
  assertEq(g.netKindToErrorCode('refused'), 'E_NETWORK', 'refused');
  assertEq(g.netKindToErrorCode('other'), 'E_NETWORK', 'other');
});
check('parseRpcHttpFailure: 401/403 → E_INVALID（401/403 区分提示）', () => {
  const o401 = g.parseRpcHttpFailure(401, 'plain text body');
  assertEq(o401.error.code, 'E_INVALID', '401 code');
  const o403 = g.parseRpcHttpFailure(403, JSON.stringify({ not: 'json-error' }));
  assertEq(o403.error.code, 'E_INVALID', '403 code');
});
check('parseRpcHttpFailure: 响应体 JSON error.code 单链（E_VERSION 区分 / 未知码回落）', () => {
  const ev = g.parseRpcHttpFailure(415, JSON.stringify({ v: 2, error: { code: 'E_VERSION', message: 'v1 rejected' } }));
  assertEq(ev.error.code, 'E_VERSION', 'E_VERSION passthrough');
  assertEq(ev.error.retryable, false, 'E_VERSION not retryable');
  const unk = g.parseRpcHttpFailure(400, JSON.stringify({ error: { code: 'E_WEIRD', message: '?' } }));
  assertEq(unk.error.code, 'E_INTERNAL', 'unknown fallback');
  const nf = g.parseRpcHttpFailure(404, '');
  assertEq(nf.error.code, 'E_NOT_FOUND', '404 empty body');
  const srv = g.parseRpcHttpFailure(503, 'gateway crashed');
  assertEq(srv.error.code, 'E_BAD_RESPONSE', '5xx');
});
check('jitterBackoffDelay: 指数退避 + ±20% 抖动边界 + max 截断', () => {
  assertEq(g.jitterBackoffDelay(0, 1000, 15000, 0.2, 0), 800, 'rnd=0 → 下界 -20%');
  assertEq(g.jitterBackoffDelay(0, 1000, 15000, 0.2, 1), 1200, 'rnd=1 → 上界 +20%');
  assertEq(g.jitterBackoffDelay(2, 1000, 15000, 0.2, 0), 3200, 'attempt=2 下界');
  assertEq(g.jitterBackoffDelay(2, 1000, 15000, 0.2, 0.5), 4000, 'attempt=2 中值');
  assertEq(g.jitterBackoffDelay(5, 1000, 15000, 0.2, 0), 12000, 'cap 下界 -20%');
  assertEq(g.jitterBackoffDelay(5, 1000, 15000, 0.2, 1), 18000, 'cap 上界 +20%');
  assertTrue(g.jitterBackoffDelay(9, 1000, 15000, 0.2, 0.999) > 0, 'always positive');
});
check('validatePersistedPair: url+token 齐备才允许自动重连（重启回配对页口径）', () => {
  assertTrue(g.validatePersistedPair('http://10.0.0.10:22445', 'deadbeef') === true, 'both present');
  assertTrue(g.validatePersistedPair('  http://10.0.0.10:22445  ', ' tok ') === true, 'trim ok');
  assertTrue(g.validatePersistedPair('', 'tok') === false, 'no url');
  assertTrue(g.validatePersistedPair('http://h', '') === false, 'no token');
  assertTrue(g.validatePersistedPair('   ', '   ') === false, 'blank');
});

console.log(`\nGWPROTO-EQUIV-TEST=${fail === 0 ? 'PASS' : 'FAIL'} passed=${pass} failed=${fail}`);
process.exit(fail === 0 ? 0 : 1);

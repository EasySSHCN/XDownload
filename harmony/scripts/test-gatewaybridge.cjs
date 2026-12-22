#!/usr/bin/env node
/**
 * T4-ARCH-20261222 · gatewaybridge.ets 纯函数面等价单测（零网络）。
 *
 * 背景：@ohos/hypium 本地缓存缺失（ohpm install 需外发网络，本轮红线禁止），
 * 采用等价路径：用 DevEco Studio 内置 typescript 将 gatewaybridge.ets（纯 TS 子集，
 * 无 @kit 依赖）转译为 JS 后在本 Node 进程内执行断言 —— 被 assert 的正是
 * assembleHap 编译进 HAP 的同一份源文件。
 *
 * 对齐真源：mobile/contracts/v2/errors.v2.json（20 码 + retryable 逐码比对）。
 * exit 0 = 全部通过；任何断言失败 exit 1。
 */
'use strict';
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const REPO = path.resolve(__dirname, '..', '..');
const ETS = path.join(REPO, 'harmony', 'entry', 'src', 'main', 'ets', 'common', 'gatewaybridge.ets');
const ERRJSON = path.join(REPO, 'mobile', 'contracts', 'v2', 'errors.v2.json');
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

// ---- 转译并执行 gatewaybridge.ets ----
const src = fs.readFileSync(ETS, 'utf8');
const js = ts.transpileModule(src, {
  compilerOptions: { target: ts.ScriptTarget.ES2020, module: ts.ModuleKind.CommonJS },
  fileName: 'gatewaybridge.ets',
}).outputText;
const sandbox = { exports: {}, module: { exports: {} } };
vm.runInNewContext(js, sandbox);
const g = sandbox.exports;

// ---- 真源 JSON ----
const truth = JSON.parse(fs.readFileSync(ERRJSON, 'utf8'));
const truthCodes = Object.keys(truth.codes);
const truthRetryable = {};
for (const c of truthCodes) truthRetryable[c] = truth.codes[c].retryable;

// ---- 1. 20 码全集逐码比对真源 ----
check('v2 20-code set matches errors.v2.json exactly', () => {
  assertEq(g.XD_V2_ERROR_CODES.length, 20, 'code count');
  const sortedA = [...g.XD_V2_ERROR_CODES].sort();
  const sortedB = [...truthCodes].sort();
  assertEq(JSON.stringify(sortedA), JSON.stringify(sortedB), 'code set');
});
check('retryable table matches errors.v2.json per code', () => {
  for (const c of g.XD_V2_ERROR_CODES) {
    const e = g.mapErrorCode(c);
    assertEq(e.retryable, truthRetryable[c], `retryable(${c})`);
    assertEq(e.code, c, `code(${c})`);
    assertEq(e.i18nKey, `err.${c}`, `i18nKey(${c})`);
  }
});
check('isKnownErrorCode true for all 20 / false for unknown', () => {
  for (const c of g.XD_V2_ERROR_CODES) assertTrue(g.isKnownErrorCode(c), c);
  assertTrue(!g.isKnownErrorCode('E_NOPE'), 'E_NOPE');
  assertTrue(!g.isKnownErrorCode(''), 'empty');
});
check('mapErrorCode unknown falls back to E_INTERNAL retryable=true', () => {
  const e = g.mapErrorCode('E_UNKNOWN_X', 'why');
  assertEq(e.code, 'E_INTERNAL', 'code');
  assertEq(e.retryable, true, 'retryable');
  assertEq(e.i18nKey, 'err.E_INTERNAL', 'i18nKey');
  assertEq(e.detail, 'why', 'detail');
});
check('retryable defaults: network/timeout/probe true; checksum/state false', () => {
  assertTrue(g.mapErrorCode('E_NETWORK').retryable === true);
  assertTrue(g.mapErrorCode('E_TIMEOUT').retryable === true);
  assertTrue(g.mapErrorCode('E_PROBE_FAILED').retryable === true);
  assertTrue(g.mapErrorCode('E_CHECKSUM_MISMATCH').retryable === false);
  assertTrue(g.mapErrorCode('E_STATE').retryable === false);
});

// ---- 2. URL/kind 判定 ----
check('classifyUrl kind cases (7)', () => {
  assertEq(g.classifyUrl('http://a/b.mp4'), 'http');
  assertEq(g.classifyUrl('HTTPS://A/b.mp4'), 'https');
  assertEq(g.classifyUrl('magnet:?xt=urn:btih:abcd'), 'magnet');
  assertEq(g.classifyUrl('https://a.com/x/file.torrent?dl=1'), 'torrent');
  assertEq(g.classifyUrl('https://a.com/live/index.m3u8#frag'), 'm3u8');
  assertEq(g.classifyUrl(''), 'unknown');
  assertEq(g.classifyUrl('ftp://a/b'), 'unknown');
});
check('isDirectlyAddableKind', () => {
  assertTrue(g.isDirectlyAddableKind('https') === true);
  assertTrue(g.isDirectlyAddableKind('magnet') === true);
  assertTrue(g.isDirectlyAddableKind('torrent') === false);
  assertTrue(g.isDirectlyAddableKind('unknown') === false);
});

// ---- 3. 四语言词条键矩阵 ----
check('error i18n key matrix: 20 codes x 4 langs, prefix err.', () => {
  const m = g.errorI18nKeyMatrix();
  const keys = Object.keys(m);
  assertEq(keys.length, 20, 'matrix size');
  for (const c of keys) {
    assertEq(m[c].length, 4, `langs(${c})`);
    for (const k of m[c]) assertEq(k, `err.${c}`, `key(${c})`);
  }
  assertEq(g.XD_LANGS.join(','), 'zh-CN,zh-TW,en,ko', 'langs');
});

// ---- 4. R1-SHELL-20261222 新增纯函数面 ----
check('sanitizeFileName strips path separators / empty fallback', () => {
  assertEq(g.sanitizeFileName('a/b\\c.mp4'), 'a_b_c.mp4', 'separators');
  assertEq(g.sanitizeFileName('  '), 'download.bin', 'blank');
  assertEq(g.sanitizeFileName(''), 'download.bin', 'empty');
  assertEq(g.sanitizeFileName('///'), '___', 'all-sep → underscores');
  assertEq(g.sanitizeFileName('ok.zip'), 'ok.zip', 'normal');
});
check('normalizeGatewayBase: strip ui/, add scheme, add trailing slash', () => {
  assertEq(g.normalizeGatewayBase('https://x.cn/gw/ui/'), 'https://x.cn/gw/', 'strip ui');
  assertEq(g.normalizeGatewayBase('https://x.cn/gw/ui'), 'https://x.cn/gw/', 'strip ui no-slash');
  assertEq(g.normalizeGatewayBase('x.cn/gw'), 'https://x.cn/gw/', 'add scheme');
  assertEq(g.normalizeGatewayBase('http://x.cn/gw'), 'http://x.cn/gw/', 'keep http');
  assertEq(g.normalizeGatewayBase(''), '', 'empty');
});
check('parseShareUrls: filter unknown, dedupe, cap', () => {
  const u1 = 'https://a.com/f.zip';
  const u2 = 'magnet:?xt=urn:btih:abc';
  assertEq(JSON.stringify(g.parseShareUrls(`${u1}\nnot-a-url\n${u2} ${u1}`)),
    JSON.stringify([u1, u2]), 'filter+dedupe');
  assertEq(g.parseShareUrls('ftp://x').length, 0, 'unknown dropped');
  const many = [];
  for (let i = 0; i < 60; i++) many.push(`https://a.com/${i}.zip`);
  assertEq(g.parseShareUrls(many.join('\n')).length, 50, 'cap=50');
});
check('mapLegacyExportCode: legacy → v2 mapping', () => {
  assertEq(g.mapLegacyExportCode('E_BUSY'), 'E_CONFLICT', 'E_BUSY');
  assertEq(g.mapLegacyExportCode('E_NO_GATEWAY'), 'E_INVALID', 'E_NO_GATEWAY');
  assertEq(g.mapLegacyExportCode('E_EMPTY'), 'E_NOT_FOUND', 'E_EMPTY');
  assertEq(g.mapLegacyExportCode('E_WRITE'), 'E_STORAGE_COMMIT', 'E_WRITE');
  assertEq(g.mapLegacyExportCode('E_NETWORK'), 'E_NETWORK', 'passthrough known');
  assertEq(g.mapLegacyExportCode('E_WEIRD'), 'E_INTERNAL', 'unknown fallback');
});
check('mapErrorCode from mapped legacy code yields v2 error object', () => {
  const e = g.mapErrorCode(g.mapLegacyExportCode('E_WRITE'), 'write failed');
  assertEq(e.code, 'E_STORAGE_COMMIT', 'code');
  assertEq(e.retryable, true, 'retryable');
  assertEq(e.i18nKey, 'err.E_STORAGE_COMMIT', 'i18nKey');
  assertEq(e.detail, 'write failed', 'detail');
});
check('engineStatusJson roundtrip fields', () => {
  const p = JSON.parse(g.engineStatusJson(3, 1048576, 42, 'bt-job'));
  assertEq(p.active, 3, 'active');
  assertEq(p.speed, 1048576, 'speed');
  assertEq(p.pct, 42, 'pct');
  assertEq(p.name, 'bt-job', 'name');
  assertEq(JSON.parse(g.engineStatusJson(0, 0, -1, null)).name, '', 'null name → ""');
});
check('taskUpsertJson terminal payloads', () => {
  const ok = JSON.parse(g.taskUpsertJson('t1', true));
  assertEq(ok.status, 'completed', 'ok status');
  assertEq(ok.pct, 100, 'ok pct');
  const bad = JSON.parse(g.taskUpsertJson('t2', false));
  assertEq(bad.status, 'failed', 'fail status');
  assertEq(bad.pct, -1, 'fail pct');
});
check('NxdShellEvents 7-face contract names present in source', () => {
  const src = fs.readFileSync(ETS, 'utf8');
  const faces = ['nxdOnProgress', 'nxdOnExportProgress', 'nxdOnExportResult',
    'nxdOnNetworkMetered', 'nxdAndroidBack', 'nxdOnTaskUpsert', 'nxdOnEngineState'];
  for (const f of faces) assertTrue(src.includes(f), `face ${f}`);
  const bridge = ['nxdPlatform', 'downloadTask', 'vibrate', 'getHaptic', 'setHaptic',
    'exportLegacy', 'openNewTask', 'engineStatus'];
  for (const m of bridge) assertTrue(src.includes(m), `bridge ${m}`);
});

console.log(`\nGATEWAYBRIDGE-EQUIV-TEST=${fail === 0 ? 'PASS' : 'FAIL'} passed=${pass} failed=${fail}`);
process.exit(fail === 0 ? 0 : 1);

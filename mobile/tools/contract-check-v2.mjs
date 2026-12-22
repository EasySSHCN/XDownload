// contract-check-v2.mjs — XDownload mobile contract v2 的零依赖校验（由 contract-check.mjs 调用）
// 仅使用 Node.js 内置模块；不执行构建/网络。校验 v2 schema/errors、v1→v2 兼容约束、
// v1 冻结文件哈希零差异，以及 contracts/v2/examples 正负例。

import { readFileSync, readdirSync, existsSync } from 'node:fs';
import { createHash } from 'node:crypto';
import { join, dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { validateValue, validateRef, resolveRef } from './contract-runner/schema-lite.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const contractsDir = resolve(here, '../contracts');
const v2Dir = join(contractsDir, 'v2');
const schemaPath = join(v2Dir, 'engine-api.v2.schema.json');
const errorsPath = join(v2Dir, 'errors.v2.json');
const examplesDir = join(v2Dir, 'examples');

const JSON_SAFE_MAX = 9007199254740991;
const EXPECTED_LANGUAGES = ['zh-CN', 'zh-TW', 'en', 'ko'];
const EXPECTED_V2_METHODS = [
  'engine.start', 'engine.info', 'engine.stop',
  'task.add', 'task.list', 'task.get', 'task.action',
  'task.selectFiles', 'task.update', 'task.reorder',
  'settings.get', 'settings.patch', 'queue.stats', 'events.resync',
  'url.probe'
];
const EXPECTED_V2_EVENTS = [
  'engine.state', 'queue.stats', 'task.upsert', 'task.removed',
  'task.notify', 'settings.changed', 'engine.warning'
];
const EXPECTED_V2_TASK_REQUIRED = [
  'id', 'rev', 'kind', 'state', 'name', 'totalBytes', 'completedBytes',
  'speedBps', 'etaSec', 'connections', 'targetRef', 'relPath', 'error',
  'createdAt', 'startedAt', 'completedAt'
];
const EXPECTED_V2_TASK_OPTIONAL = ['limitBps', 'effectiveLimitBps', 'checksum', 'metadataState'];
const EXPECTED_V2_ERROR_CODES = [
  'E_STATE', 'E_NOT_FOUND', 'E_INVALID', 'E_STORAGE_PERMISSION', 'E_STORAGE_CAPABILITY',
  'E_STORAGE_COMMIT', 'E_STORAGE_EXPORT', 'E_DISK_FULL', 'E_NETWORK', 'E_LIMIT',
  'E_CANCELLED', 'E_UNSUPPORTED', 'E_CONFLICT', 'E_INTERNAL', 'E_PAYLOAD_TOO_LARGE',
  'E_BAD_RESPONSE', 'E_TIMEOUT', 'E_VERSION', 'E_CHECKSUM_MISMATCH', 'E_PROBE_FAILED'
];
const EXPECTED_SETTING_KEYS = [
  'defaultTargetRef', 'defaultRelDir', 'conflict', 'maxConcurrent', 'connectionsPerTask', 'globalLimitBps'
];

// v1 冻结文件（schema/errors/examples/generated）基线 SHA-256：任何变化即 v2 校验失败。
const V1_FREEZE_SHA = {
  'engine-api.schema.json': '5415f0070b43b214ce325ba52bd9491942acad6d8c3a06e64cd9cb60e3721144',
  'errors.json': '1acfef51b45ca4b688d0b46916c7932f5094cd2bd4e0772c1d921562595a0a68',
  'generated/GENERATED.md': 'bd1111ae704c6e4a51fe4657e35a08718ad3c8e9533fd73cb3b747b529bafd92',
  'generated/kotlin/XdAliases.kt': 'c08e997944e1ae7921edc2b4145c4a6513ae4211d9bdc7e23369ecb97a49eb8f',
  'generated/kotlin/XdConstants.kt': 'e2e60df51ab25e2c53f1ff20ad9c070d4ad691998b11dbc8ef1f3a3dacbc3e60',
  'generated/kotlin/XdEnums.kt': 'd60a639892f09fa2235e0ce2c2bbac47b357a1ffa60323f1102154e9edb3de9a',
  'generated/kotlin/XdModels.kt': 'bb1b789536a4a4093bcd9b4d3b7072dd7511a3f5f780319445b4d9b8671b4463',
  'generated/arkts/XdConstants.ets': '44744689155226373253e093f09e7394ef684dc5b22a2515ca2e47180411a909',
  'generated/arkts/XdEnums.ets': 'a9550ff0ada328f2a9e6949a8acc10877b1d04373855a96cc328ee3b657304a0',
  'generated/arkts/XdGuards.ets': '18bad5685a4d8df1dc075fa2f2cda4d96a0a1c087c467facd5703c14a9f53d10',
  'generated/arkts/XdModels.ets': '9f420e9fcdc5510594e117106bbcd0032447663ff45127466953b1e710c8ea82',
  'examples/error.response.json': '6da17c0253c88a5a4b6805332ffa1bb7add773f76bc90d9c623c454de42e1bb9',
  'examples/events-resync.request.json': '462b971cc393d87ebe94052e5dd12347e9a155575b9afce2b344a982e3720bc4',
  'examples/invalid-missing-v.request.json': 'cf3ad7520a305e8507c42cb4e18e73bada984e4f48b6712a8b69ea3a29633b28',
  'examples/invalid-ms-timestamp.event.json': '81ffccf5b52a289f5e265d64c0e902c63e1a500feb4d742be71080f80e7a2fc5',
  'examples/invalid-task-rev-zero.event.json': '1e4a554de515b695d46997bf09f938dc8266b35d936fce5a6e9cecc8b85d1219',
  'examples/settings-patch.request.json': 'a66dccdd6f2dba13c01abb4e28a81786c668e39f96374c0cc9a587fb0a1e2318',
  'examples/task-add.request.json': '561dc4ba5d434552315b73288be0bf5c0c702a6a9e95915fb8081008220ba359',
  'examples/task-add.response.json': 'a64aa22289a4b840285da231eb54b94ef610479d3c116487a76e358ba3e5dde5',
  'examples/task-upsert.event.json': '14e0964973990f16a75c4d819df78106465310c2377a8176d88b832dd4673355'
};

function sha256File(path) {
  return createHash('sha256').update(readFileSync(path)).digest('hex');
}

function sameSet(a, b) {
  const sa = new Set(a);
  const sb = new Set(b);
  if (sa.size !== sb.size) return false;
  for (const x of sa) if (!sb.has(x)) return false;
  return true;
}

function diffSets(actual, expected) {
  const a = new Set(actual);
  const e = new Set(expected);
  return { missing: expected.filter((x) => !a.has(x)), extra: actual.filter((x) => !e.has(x)) };
}

function refName(node) {
  return node && node.$ref;
}

export function runV2Check() {
  let passCount = 0;
  const failures = [];
  const ok = (name, detail = '') => {
    passCount += 1;
    console.log(`PASS v2 ${name}${detail ? ' — ' + detail : ''}`);
  };
  const fail = (name, detail) => {
    failures.push({ name, detail });
    console.error(`FAIL v2 ${name} — ${detail}`);
  };
  const check = (name, cond, detail = '') => {
    if (cond) ok(name, typeof detail === 'function' ? detail() : detail);
    else fail(name, typeof detail === 'function' ? detail() : (detail || 'condition failed'));
  };

  let schema;
  let errorsDoc;
  let v1Schema;
  let v1Errors;
  try {
    schema = JSON.parse(readFileSync(schemaPath, 'utf8'));
    errorsDoc = JSON.parse(readFileSync(errorsPath, 'utf8'));
    v1Schema = JSON.parse(readFileSync(join(contractsDir, 'engine-api.schema.json'), 'utf8'));
    v1Errors = JSON.parse(readFileSync(join(contractsDir, 'errors.json'), 'utf8'));
  } catch (err) {
    fail('load v2 contract', err.message);
    console.error(`V2-CHECK FAIL failures=${failures.length} checks=${passCount}`);
    return false;
  }
  const defs = schema.$defs ?? {};
  const v1Defs = v1Schema.$defs ?? {};

  // ---------- 1. 元信息与硬切版本 ----------
  check('schema.$schema is JSON Schema 2020-12', schema.$schema === 'https://json-schema.org/draft/2020-12/schema', String(schema.$schema));
  check('schema.$id is v2', schema.$id === 'https://xdownload.cn/schemas/mobile/engine-api.v2.schema.json', String(schema.$id));
  check('schema.$defs present', defs && Object.keys(defs).length > 0);
  const rootRefs = (schema.oneOf ?? []).map((b) => b && b.$ref);
  check('root oneOf covers Request/Response/Event', rootRefs.length === 3 && sameSet(rootRefs, ['#/$defs/Request', '#/$defs/Response', '#/$defs/Event']), rootRefs.join(', '));

  // 所有 $ref 可解析
  const refProblems = [];
  (function walk(node, path) {
    if (node === null || typeof node !== 'object') return;
    if (Array.isArray(node)) return node.forEach((item, i) => walk(item, `${path}[${i}]`));
    if (typeof node.$ref === 'string') {
      try { resolveRef(node.$ref, schema); } catch (err) { refProblems.push(`${path}.$ref: ${err.message}`); }
    }
    for (const [k, v] of Object.entries(node)) if (k !== '$ref') walk(v, `${path}.${k}`);
  })(schema, '$');
  check('all $ref resolve', refProblems.length === 0, refProblems.join('; '));

  check('ContractVersion const is 2', defs.ContractVersion?.const === 2, String(defs.ContractVersion?.const));
  const envelopeV = (name) => {
    const p = defs[name]?.properties?.v;
    if (!p) return undefined;
    return p.$ref ? resolveRef(p.$ref, schema)?.const : p.const;
  };
  check('Request/Response/Event v is const 2 (hard cut)', ['Request', 'Response', 'Event'].every((n) => envelopeV(n) === 2));
  check('Event envelope requires v/seq/ts/type/data', ['v', 'seq', 'ts', 'type', 'data'].every((k) => (defs.Event?.required ?? []).includes(k)));
  check('EngineInfoResult contractVersion=2 / minClientVersion=2 / abi=1', (() => {
    const p = defs.EngineInfoResult?.properties ?? {};
    const r = defs.EngineInfoResult?.required ?? [];
    return p.contractVersion?.const === 2 && p.minClientVersion?.const === 2 && p.abi?.const === 1 &&
      ['contractVersion', 'minClientVersion'].every((k) => r.includes(k));
  })(), JSON.stringify(defs.EngineInfoResult?.properties));

  check('timestamps bounded to epoch seconds (max 4102444800)', defs.EpochSec?.maximum === 4102444800, `maximum=${String(defs.EpochSec?.maximum)}`);
  check('TaskSummary.rev minimum is 1', defs.TaskSummary?.properties?.rev?.minimum === 1, `minimum=${String(defs.TaskSummary?.properties?.rev?.minimum)}`);
  check('JSON integers bounded to 2^53-1 (ByteCount/BytesPerSec/rev)', defs.ByteCount?.maximum === JSON_SAFE_MAX && defs.BytesPerSec?.maximum === JSON_SAFE_MAX && defs.TaskSummary?.properties?.rev?.maximum === JSON_SAFE_MAX, `ByteCount=${String(defs.ByteCount?.maximum)} BytesPerSec=${String(defs.BytesPerSec?.maximum)}`);
  check('TaskListResult.nextCursor optional string, omitted on last page', defs.TaskListResult?.properties?.nextCursor?.type === 'string' && !(defs.TaskListResult?.required ?? []).includes('nextCursor'));
  const qs = defs.QueueStats?.properties ?? {};
  check('QueueStats.sessionDown/sessionUp are ByteCount bytes (not rate)', qs.sessionDown?.$ref === '#/$defs/ByteCount' && qs.sessionUp?.$ref === '#/$defs/ByteCount');
  check('envelope open objects bound by method/type (no sealed union)', defs.Request?.properties?.params?.type === 'object' && defs.Response?.properties?.result?.type === 'object' && defs.Event?.properties?.data?.type === 'object' && !defs.Request?.properties?.params?.oneOf && !defs.Event?.properties?.data?.oneOf);

  // ---------- 2. 错误码（Q2/Q8） ----------
  const schemaErrorCodes = defs.ErrorCode?.enum ?? [];
  const errorFileCodes = Object.keys(errorsDoc.codes ?? {});
  check('schema ErrorCode enum matches expected 20 codes', sameSet(schemaErrorCodes, EXPECTED_V2_ERROR_CODES), () => JSON.stringify(diffSets(schemaErrorCodes, EXPECTED_V2_ERROR_CODES)));
  check('schema ErrorCode enum matches errors.v2.json codes', sameSet(schemaErrorCodes, errorFileCodes), () => JSON.stringify(diffSets(schemaErrorCodes, errorFileCodes)));
  check('errors.v2.json schemaVersion is 2', errorsDoc.schemaVersion === 2, String(errorsDoc.schemaVersion));
  check('errors.v2.json languages/keyPrefix unchanged', JSON.stringify(errorsDoc.languages) === JSON.stringify(EXPECTED_LANGUAGES) && errorsDoc.keyPrefix === 'err.');
  const errProblems = [];
  for (const code of EXPECTED_V2_ERROR_CODES) {
    const entry = errorsDoc.codes?.[code];
    if (!entry) { errProblems.push(`${code}: missing`); continue; }
    if (typeof entry.retryable !== 'boolean') errProblems.push(`${code}: retryable not boolean`);
    for (const lang of EXPECTED_LANGUAGES) if (entry.keys?.[lang] !== `err.${code}`) errProblems.push(`${code}.${lang}: bad key`);
  }
  check('every v2 error code has default retryable + four language keys', errProblems.length === 0, errProblems.join('; '));
  check('E_CHECKSUM_MISMATCH retryable=false', errorsDoc.codes?.E_CHECKSUM_MISMATCH?.retryable === false, String(errorsDoc.codes?.E_CHECKSUM_MISMATCH?.retryable));
  const v1ErrorCompat = Object.entries(v1Errors.codes ?? {}).every(([code, entry]) => {
    const v2 = errorsDoc.codes?.[code];
    return v2 && v2.retryable === entry.retryable && JSON.stringify(v2.keys) === JSON.stringify(entry.keys);
  });
  check('v1 18 error codes/keys/retryable unchanged in v2', v1ErrorCompat);
  check('Error object requires code/retryable with detail optional', ['code', 'retryable'].every((k) => (defs.Error?.required ?? []).includes(k)) && 'detail' in (defs.Error?.properties ?? {}));

  // ---------- 3. Q2 校验状态 ----------
  const cos = defs.ChecksumStatus ?? {};
  check('ChecksumStatus required algo/expected/actual/status', ['algo', 'expected', 'actual', 'status'].every((k) => (cos.required ?? []).includes(k)));
  check('ChecksumStatusKind enum pending/verifying/verified/mismatch/skipped', sameSet(defs.ChecksumStatusKind?.enum ?? [], ['pending', 'verifying', 'verified', 'mismatch', 'skipped']));
  check('ChecksumStatus.skipped requires reason (conditional)', (() => {
    const branch = (cos.allOf ?? []).find((b) => b?.if?.properties?.status?.const === 'skipped');
    if (!branch) return false;
    const sample = { algo: 'sha256', expected: 'aa', actual: null, status: 'skipped' };
    const errs = validateRef(sample, '#/$defs/ChecksumStatus', schema);
    return errs.some((e) => e.includes('reason'));
  })(), 'skipped without reason rejected');
  check('TaskSummary.checksum optional -> ChecksumStatus', defs.TaskSummary?.properties?.checksum?.$ref === '#/$defs/ChecksumStatus' && !(defs.TaskSummary?.required ?? []).includes('checksum'));
  check('TaskField includes checksum', (defs.TaskField?.enum ?? []).includes('checksum'));

  // ---------- 4. Q3 限速 / Q4 更新字段 ----------
  check('TaskSummary.limitBps/effectiveLimitBps optional BytesPerSec', defs.TaskSummary?.properties?.limitBps?.$ref === '#/$defs/BytesPerSec' && defs.TaskSummary?.properties?.effectiveLimitBps?.$ref === '#/$defs/BytesPerSec' && !(defs.TaskSummary?.required ?? []).includes('limitBps') && !(defs.TaskSummary?.required ?? []).includes('effectiveLimitBps'));
  check('limitBps docs: 0=global-only, effective=min, download direction only', (() => {
    const d = String(defs.TaskSummary?.properties?.limitBps?.description ?? '');
    return d.includes('缺席=0') && d.includes('effectiveLimitBps') && d.includes('min') && d.includes('下载方向');
  })());
  check('TaskAddOptions.limitBps/selectedFiles schema', defs.TaskAddOptions?.properties?.limitBps?.$ref === '#/$defs/BytesPerSec' && defs.TaskAddOptions?.properties?.selectedFiles?.minItems === 1 && defs.TaskAddOptions?.properties?.selectedFiles?.uniqueItems === true);
  const patch = defs.TaskUpdatePatch ?? {};
  check('TaskUpdatePatch fields per proposal §3.2', sameSet(Object.keys(patch.properties ?? {}), ['limitBps', 'connections', 'checksum', 'headersRef', 'proxyRef', 'sourceUrls', 'fileName']) && patch.minProperties === 1);
  check('TaskUpdatePatch docs: BT/magnet only limitBps/connections; unpaused source/checksum E_STATE', (() => {
    const d = String(patch.description ?? '');
    return d.includes('BT/magnet') && d.includes('limitBps/connections') && d.includes('E_STATE') && d.includes('paused');
  })());
  check('task.update params/result models present', defs.methods?.['task.update']?.params?.$ref === '#/$defs/TaskUpdateParams' && defs.methods?.['task.update']?.result?.$ref === '#/$defs/TaskUpdateResult' && defs.TaskUpdateParams?.properties?.rev?.minimum === 1);
  check('task.selectFiles params/result models present', defs.methods?.['task.selectFiles']?.params?.$ref === '#/$defs/TaskSelectFilesParams' && defs.TaskSelectFilesParams?.properties?.selected?.minItems === 1 && defs.TaskSelectFilesParams?.properties?.selected?.uniqueItems === true);
  check('task.reorder params/result models present', defs.methods?.['task.reorder']?.params?.$ref === '#/$defs/TaskReorderParams' && defs.methods?.['task.reorder']?.result?.$ref === '#/$defs/TaskReorderResult' && defs.TaskReorderResult?.required?.includes('ok'));
  check('TaskAction enum = v1 + retry + retrigger_publish', sameSet(defs.TaskActionParams?.properties?.action?.enum ?? [], ['pause', 'resume', 'remove', 'retry', 'retrigger_publish']));
  check('TaskDetail.publishRetryable optional bool (S2b2 retry publish)', defs.TaskDetail?.properties?.publishRetryable?.type === 'boolean' && !(defs.TaskDetail?.required ?? []).includes('publishRetryable'));

  // ---------- 5. Q5 url.probe ----------
  check('url.probe method params/result', defs.methods?.['url.probe']?.params?.$ref === '#/$defs/UrlProbeParams' && defs.methods?.['url.probe']?.result?.$ref === '#/$defs/ProbeResult');
  check('url.probe timeout binding max 5000', (() => {
    const b = (defs.Request?.allOf ?? []).find((x) => x?.if?.properties?.method?.const === 'url.probe');
    return b?.then?.properties?.timeoutMs?.maximum === 5000 && b?.then?.properties?.params?.$ref === '#/$defs/UrlProbeParams';
  })(), 'timeoutMs<=5000');
  check('ProbeResult required 7 fields + nullable fields', (() => {
    const r = defs.ProbeResult?.required ?? [];
    const need = ['kind', 'contentType', 'statusCode', 'finalUrl', 'totalBytes', 'fileNameHint', 'probedAt'];
    const nullable = ['contentType', 'statusCode', 'finalUrl', 'totalBytes', 'fileNameHint'].every((k) => {
      const branches = defs.ProbeResult?.properties?.[k]?.anyOf ?? [];
      return branches.some((b) => b.type === 'null');
    });
    return need.every((k) => r.includes(k)) && nullable && sameSet(defs.ProbeKind?.enum ?? [], ['http', 'hls', 'unknown']);
  })());
  check('url.probe docs: 5000ms/5 redirects/headersRef/HLS suggestion', (() => {
    const d = String(defs.UrlProbeParams?.description ?? '');
    return d.includes('5000') && d.includes('5 次') && d.includes('headersRef') && d.includes('HLS') && d.includes('建议');
  })());

  // ---------- 6. Q1/Q7 方法/事件/设置/详情 ----------
  const methodEnum = defs.Request?.properties?.method?.enum ?? [];
  const methodDefs = Object.keys(defs.methods ?? {}).filter((k) => k !== 'description');
  check('Request.method enum equals v2 method set (15)', sameSet(methodEnum, EXPECTED_V2_METHODS), () => JSON.stringify(diffSets(methodEnum, EXPECTED_V2_METHODS)));
  check('$defs.methods keys equal v2 method set', sameSet(methodDefs, EXPECTED_V2_METHODS), () => JSON.stringify(diffSets(methodDefs, EXPECTED_V2_METHODS)));
  check('no events.subscribe JSON method (G-13: FFI only)', !methodEnum.includes('events.subscribe') && !methodDefs.includes('events.subscribe') && String(defs.EngineInfoResult?.properties?.caps?.description ?? '').includes('events.subscribe'));
  check('no .torrent import method (Q9: magnet only)', !methodDefs.some((m) => m.toLowerCase().includes('torrent')) && String(defs.TaskAddParams?.description ?? '').includes('magnet'));
  const bindingProblems = [];
  for (const method of EXPECTED_V2_METHODS) {
    const branch = (defs.Request?.allOf ?? []).find((b) => b?.if?.properties?.method?.const === method);
    if (!branch) { bindingProblems.push(`${method}: missing if/then`); continue; }
    if (branch.then?.properties?.params?.$ref !== defs.methods?.[method]?.params?.$ref) bindingProblems.push(`${method}: params ref mismatch`);
  }
  check('Request if/then param bindings match methods map', bindingProblems.length === 0, bindingProblems.join('; '));
  const eventEnum = defs.Event?.properties?.type?.enum ?? [];
  const eventDataKeys = Object.keys(defs.eventData ?? {}).filter((k) => k !== 'description');
  check('Event.type/eventData still v1 7 events', sameSet(eventEnum, EXPECTED_V2_EVENTS) && sameSet(eventDataKeys, EXPECTED_V2_EVENTS));
  const eventBind = [];
  for (const t of EXPECTED_V2_EVENTS) {
    const b = (defs.Event?.allOf ?? []).find((x) => x?.if?.properties?.type?.const === t);
    if (!b || b.then?.properties?.data?.$ref !== defs.eventData?.[t]?.$ref) eventBind.push(t);
  }
  check('Event if/then data bindings unchanged', eventBind.length === 0, eventBind.join(', '));
  check('SettingKey/SettingValues/SettingKey unchanged 6 keys (no BT settings)', sameSet(defs.SettingKey?.enum ?? [], EXPECTED_SETTING_KEYS) && sameSet(defs.SettingsValues?.required ?? [], EXPECTED_SETTING_KEYS) && sameSet(Object.keys(defs.SettingsValues?.properties ?? {}), EXPECTED_SETTING_KEYS) && sameSet(Object.keys(defs.SettingsPatch?.properties ?? {}), EXPECTED_SETTING_KEYS));
  check('settings.get group only supported group (all), no BT group', defs.SettingsGroup?.enum?.length === 1 && defs.SettingsGroup.enum[0] === 'all' && defs.SettingsGetParams?.properties?.group?.anyOf?.some((b) => b.$ref === '#/$defs/SettingsGroup'));
  check('TaskSummary required unchanged 16; props = required + 4 optional', sameSet(defs.TaskSummary?.required ?? [], EXPECTED_V2_TASK_REQUIRED) && sameSet(Object.keys(defs.TaskSummary?.properties ?? {}), [...EXPECTED_V2_TASK_REQUIRED, ...EXPECTED_V2_TASK_OPTIONAL]));
  check('TaskField enum equals TaskSummary property names', sameSet(defs.TaskField?.enum ?? [], Object.keys(defs.TaskSummary?.properties ?? {})));
  check('MetadataState enum fetching/ready/failed; metadataState optional', sameSet(defs.MetadataState?.enum ?? [], ['fetching', 'ready', 'failed']) && defs.TaskSummary?.properties?.metadataState?.$ref === '#/$defs/MetadataState' && !(defs.TaskSummary?.required ?? []).includes('metadataState'));
  const detail = defs.TaskDetail ?? {};
  const detailBlocks = ['files', 'peers', 'connectionList', 'segments', 'trackers'];
  check('task.get result is TaskDetail; detail required = TaskSummary required', defs.methods?.['task.get']?.result?.$ref === '#/$defs/TaskDetail' && sameSet(detail.required ?? [], EXPECTED_V2_TASK_REQUIRED));
  check('TaskDetail contains all TaskSummary fields + 5 detail blocks + metrics', (() => {
    const props = detail.properties ?? {};
    const h = detailBlocks.every((k) => props[k]?.type === 'array' && props[k].maxItems > 0);
    return Object.keys(defs.TaskSummary?.properties ?? {}).every((k) => k in props) && h && ['avgSpeedBps', 'elapsedSec', 'sourceUrls', 'truncated'].every((k) => k in props);
  })());
  check('TaskDetail array caps files 512 / peers 200 / connectionList 100 / segments 512 / trackers 100', (() => {
    const p = detail.properties ?? {};
    return p.files?.maxItems === 512 && p.peers?.maxItems === 200 && p.connectionList?.maxItems === 100 && p.segments?.maxItems === 512 && p.trackers?.maxItems === 100;
  })());
  check('TaskDetail.connections stays integer; connection list is connectionList', detail.properties?.connections?.type === 'integer' && !!detail.properties?.connectionList?.items?.$ref && String(detail.description ?? '').includes('connectionList'));
  check('detail entries models present (FileEntry/PeerEntry/ConnectionEntry/SegmentEntry/TrackerEntry)', ['FileEntry', 'PeerEntry', 'ConnectionEntry', 'SegmentEntry', 'TrackerEntry'].every((k) => defs[k]?.type === 'object' && (defs[k].required ?? []).length > 0));
  check('FileEntry path rejects absolute/.. /backslash (sanitized relative)', (() => {
    const pat = String(defs.FileEntry?.properties?.path?.pattern ?? '');
    if (!pat) return false;
    const re = new RegExp(pat, 'u');
    return !re.test('../evil') && !re.test('/abs') && !re.test('a\\b') && re.test('dir/file.bin');
  })());
  check('TrackerEntry url allows only udp/http/https', (() => {
    const re = new RegExp(String(defs.TrackerEntry?.properties?.url?.pattern ?? 'x^'), 'u');
    return re.test('udp://tracker.example:1337/announce') && re.test('https://t.example/announce') && !re.test('file:///etc/passwd') && !re.test('wss://t.example');
  })());
  check('deleteFiles G-12 doc: no host ops / E_UNSUPPORTED', String(defs.TaskActionParams?.properties?.deleteFiles?.description ?? '').includes('E_UNSUPPORTED'));
  check('BT target staging/rollback & SAF/MediaStore downgrade documented (Q6)', (() => {
    const d = String(defs.TaskAddOptions?.description ?? '');
    return d.includes('staging') && d.includes('回滚') && d.includes('SAF/MediaStore') && d.includes('降级');
  })());

  // ---------- 7. v1 -> v2 兼容约束 ----------
  const compat = [];
  if (!sameSet(v1Defs.Request?.properties?.method?.enum ?? [], methodEnum)) {
    const missing = Object.keys(v1Defs.methods ?? {}).filter((k) => k !== 'description' && !methodDefs.includes(k));
    if (missing.length) compat.push(`v1 methods missing: ${missing.join(',')}`);
  }
  for (const m of Object.keys(v1Defs.methods ?? {}).filter((k) => k !== 'description')) {
    const a = v1Defs.methods[m];
    const b = defs.methods?.[m];
    if (!b) { compat.push(`method ${m} missing`); continue; }
    if (a.params?.$ref !== b.params?.$ref) compat.push(`${m} params changed`);
    if (m !== 'task.get' && a.result?.$ref !== b.result?.$ref) compat.push(`${m} result changed`);
  }
  for (const t of EXPECTED_V2_EVENTS) {
    if (v1Defs.eventData?.[t]?.$ref !== defs.eventData?.[t]?.$ref) compat.push(`event ${t} data changed`);
  }
  for (const f of v1Defs.TaskSummary?.required ?? []) {
    if (JSON.stringify(v1Defs.TaskSummary.properties[f]) !== JSON.stringify(defs.TaskSummary?.properties?.[f])) compat.push(`TaskSummary.${f} changed`);
  }
  for (const [k, v] of Object.entries(v1Defs.TaskSummary?.properties ?? {})) {
    if (JSON.stringify(v) !== JSON.stringify(defs.TaskSummary?.properties?.[k])) compat.push(`TaskSummary.${k} schema changed`);
    if (JSON.stringify(v) !== JSON.stringify(defs.TaskDetail?.properties?.[k])) compat.push(`TaskDetail.${k} differs from v1 TaskSummary`);
  }
  for (const e of ['TaskKind', 'TaskState', 'ConflictPolicy', 'SettingKey']) {
    if (!sameSet(v1Defs[e]?.enum ?? [], defs[e]?.enum ?? [])) compat.push(`${e} enum changed`);
  }
  for (const e of ['TaskField', 'TaskAction']) {
    const a = new Set(v1Defs[e]?.enum ?? []);
    for (const x of a) if (!(defs[e]?.enum ?? []).includes(x)) compat.push(`${e} lost ${x}`);
  }
  if (JSON.stringify(v1Defs.Request?.required) !== JSON.stringify(defs.Request?.required)) compat.push('Request.required changed');
  if (JSON.stringify(v1Defs.Response?.required) !== JSON.stringify(defs.Response?.required)) compat.push('Response.required changed');
  if (JSON.stringify(v1Defs.Event?.required) !== JSON.stringify(defs.Event?.required)) compat.push('Event.required changed');
  check('v1→v2 compatibility: no v1 method/event/model/required narrowed or changed', compat.length === 0, compat.join('; '));

  // ---------- 8. v1 冻结文件零差异 ----------
  const hashProblems = [];
  for (const [rel, expected] of Object.entries(V1_FREEZE_SHA)) {
    const abs = join(contractsDir, ...rel.split('/'));
    if (!existsSync(abs)) { hashProblems.push(`${rel}: missing`); continue; }
    const actual = sha256File(abs);
    if (actual !== expected) hashProblems.push(`${rel}: ${actual} != ${expected}`);
  }
  check(`v1 frozen files unchanged (${Object.keys(V1_FREEZE_SHA).length} files SHA-256)`, hashProblems.length === 0, hashProblems.join('; '));

  // ---------- 9. v2 examples 校验 ----------
  let files = [];
  try {
    files = readdirSync(examplesDir).filter((f) => f.endsWith('.json')).sort();
  } catch (err) {
    fail('v2 examples directory readable', err.message);
  }
  const suffixMap = [['.request.json', 'Request'], ['.response.json', 'Response'], ['.event.json', 'Event']];
  const fileMethodSlug = { 'task-add-v2.request.json': 'task.add', 'task-update-v2.request.json': 'task.update', 'task-get-v2.response.json': 'task.get', 'url-probe-v2.response.json': 'url.probe' };
  let validCount = 0;
  let invalidCount = 0;
  for (const file of files) {
    const expectInvalid = file.startsWith('invalid-');
    const match = suffixMap.find(([suf]) => file.endsWith(suf));
    if (!match) { fail(`v2 example ${file}`, 'unrecognized filename suffix'); continue; }
    const [, defName] = match;
    let body;
    try {
      body = JSON.parse(readFileSync(join(examplesDir, file), 'utf8'));
    } catch (err) {
      fail(`v2 example ${file}`, `JSON parse error: ${err.message}`);
      continue;
    }
    const errs = validateValue(body, { $ref: `#/$defs/${defName}` }, '$', schema);
    if (expectInvalid) {
      if (errs.length > 0) { invalidCount += 1; ok(`example ${file} rejected as expected`, errs[0]); }
      else fail(`v2 example ${file}`, 'expected invalid but validated as valid');
      continue;
    }
    if (errs.length > 0) { fail(`v2 example ${file}`, errs.join('; ')); continue; }
    if (defName === 'Request') {
      const method = body.method;
      if (!EXPECTED_V2_METHODS.includes(method)) { fail(`v2 example ${file}`, `method ${method} outside v2 set`); continue; }
      const paramsRef = defs.methods?.[method]?.params?.$ref;
      if (paramsRef) {
        const perrs = validateRef(body.params, paramsRef, schema);
        if (perrs.length > 0) { fail(`v2 example ${file}`, `params: ${perrs.join('; ')}`); continue; }
      }
    }
    if (defName === 'Response' && body.ok === false) {
      const code = body.error?.code;
      if (!(code in (errorsDoc.codes ?? {}))) { fail(`v2 example ${file}`, `error.code ${code} absent from errors.v2.json`); continue; }
      if (typeof body.error?.retryable !== 'boolean') { fail(`v2 example ${file}`, 'error.retryable not boolean'); continue; }
      if (file === 'error-checksum-mismatch.response.json') {
        if (code !== 'E_CHECKSUM_MISMATCH') { fail(`v2 example ${file}`, `expected E_CHECKSUM_MISMATCH, got ${code}`); continue; }
        if (body.error.retryable !== errorsDoc.codes[code].retryable) { fail(`v2 example ${file}`, `retryable ${body.error.retryable} != errors default ${errorsDoc.codes[code].retryable}`); continue; }
        if (!String(body.error.detail ?? '').startsWith('checksum mismatch')) { fail(`v2 example ${file}`, 'detail compatibility text missing'); continue; }
      }
    }
    if (defName === 'Response' && body.ok === true) {
      const method = fileMethodSlug[file];
      const resultRef = method ? defs.methods?.[method]?.result?.$ref : null;
      if (resultRef) {
        const rerrs = validateRef(body.result, resultRef, schema);
        if (rerrs.length > 0) { fail(`v2 example ${file}`, `result: ${rerrs.join('; ')}`); continue; }
      }
    }
    validCount += 1;
    ok(`v2 example ${file} valid (${defName})`);
  }
  check('v2 examples: at least 4 valid', validCount >= 4, `valid=${validCount}`);
  check('v2 examples: at least 1 invalid', invalidCount >= 1, `invalid=${invalidCount}`);
  check('v2 examples: unknown files rejected', files.every((f) => suffixMap.some(([s]) => f.endsWith(s))));

  const summary = `${files.length} files (${validCount} valid, ${invalidCount} invalid expected)`;
  if (failures.length === 0) {
    console.log(`V2-CHECK PASS checks=${passCount} examples=${summary}`);
    return true;
  }
  console.error(`V2-CHECK FAIL failures=${failures.length} checks=${passCount} examples=${summary}`);
  for (const failure of failures) console.error(`  - ${failure.name}: ${failure.detail}`);
  return false;
}

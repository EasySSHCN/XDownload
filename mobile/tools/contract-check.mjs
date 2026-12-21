#!/usr/bin/env node
// contract-check.mjs — XDownload mobile contract v1 draft 的零依赖校验脚本
// 用法（仓库根或任意目录）：node mobile/tools/contract-check.mjs
// 退出码：0 = 全部通过；1 = 存在失败项。
// 零依赖：仅使用 Node.js 内置模块（node:fs / node:path / node:url）。

import { readFileSync, readdirSync } from 'node:fs';
import { join, dirname, basename, resolve, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

// v2 扩展入口（默认无参数仍只跑 v1，输出/检查计数不变）：
//   --v2    仅校验 v2（contracts/v2 + generated/v2 的 v1 冻结对照）
//   --both  先校验 v2，再校验 v1（v1 输出保持原样，退出码取两者与）
const cliArgs = process.argv.slice(2);
const checkMode = cliArgs.includes('--both') ? 'both' : cliArgs.includes('--v2') ? 'v2' : 'v1';
let v2Failed = false;
if (checkMode === 'v2' || checkMode === 'both') {
  const { runV2Check } = await import('./contract-check-v2.mjs');
  const v2Ok = runV2Check();
  v2Failed = !v2Ok;
  if (checkMode === 'v2') process.exit(v2Ok ? 0 : 1);
}

const here = dirname(fileURLToPath(import.meta.url));
const contractsDir = resolve(here, '../contracts');
const schemaPath = join(contractsDir, 'engine-api.schema.json');
const errorsPath = join(contractsDir, 'errors.json');
const examplesDir = join(contractsDir, 'examples');

const EXPECTED_METHODS = [
  'engine.start',
  'engine.info',
  'engine.stop',
  'task.add',
  'task.list',
  'task.get',
  'task.action',
  'settings.get',
  'settings.patch',
  'queue.stats',
  'events.resync'
];

const EXPECTED_EVENTS = [
  'engine.state',
  'queue.stats',
  'task.upsert',
  'task.removed',
  'task.notify',
  'settings.changed',
  'engine.warning'
];

const EXPECTED_TASK_FIELDS = [
  'id',
  'rev',
  'kind',
  'state',
  'name',
  'totalBytes',
  'completedBytes',
  'speedBps',
  'etaSec',
  'connections',
  'targetRef',
  'relPath',
  'error',
  'createdAt',
  'startedAt',
  'completedAt'
];

const EXPECTED_SETTING_KEYS = [
  'defaultTargetRef',
  'defaultRelDir',
  'conflict',
  'maxConcurrent',
  'connectionsPerTask',
  'globalLimitBps'
];

const EXPECTED_LANGUAGES = ['zh-CN', 'zh-TW', 'en', 'ko'];
const EXPECTED_ERROR_CODES = [
  'E_STATE',
  'E_NOT_FOUND',
  'E_INVALID',
  'E_STORAGE_PERMISSION',
  'E_STORAGE_CAPABILITY',
  'E_STORAGE_COMMIT',
  'E_STORAGE_EXPORT',
  'E_DISK_FULL',
  'E_NETWORK',
  'E_LIMIT',
  'E_CANCELLED',
  'E_UNSUPPORTED',
  'E_CONFLICT',
  'E_INTERNAL',
  'E_PAYLOAD_TOO_LARGE',
  'E_BAD_RESPONSE',
  'E_TIMEOUT',
  'E_VERSION'
];

const failures = [];
let passCount = 0;

function ok(name, detail = '') {
  passCount += 1;
  console.log(`PASS ${name}${detail ? ' — ' + detail : ''}`);
}

function fail(name, detail) {
  failures.push({ name, detail });
  console.error(`FAIL ${name} — ${detail}`);
}

function check(name, condition, detail) {
  if (condition) ok(name, detail ?? '');
  else fail(name, detail ?? 'condition failed');
}

function readJson(path) {
  return JSON.parse(readFileSync(path, 'utf8'));
}

// ---------- 最小 JSON Schema 2020-12 校验器（覆盖本契约用到的关键字） ----------

function typeOf(value) {
  if (value === null) return 'null';
  if (Array.isArray(value)) return 'array';
  if (Number.isInteger(value)) return 'integer';
  if (typeof value === 'number') return 'number';
  return typeof value;
}

function matchesType(value, type) {
  const actual = typeOf(value);
  if (type === 'number') return actual === 'number' || actual === 'integer';
  return actual === type;
}

function resolveRef(ref, root) {
  if (typeof ref !== 'string' || !ref.startsWith('#/')) {
    throw new Error(`unsupported $ref: ${String(ref)}`);
  }
  let node = root;
  for (const rawSeg of ref.slice(2).split('/')) {
    const seg = rawSeg.replace(/~1/g, '/').replace(/~0/g, '~');
    if (node === null || typeof node !== 'object' || !(seg in node)) {
      throw new Error(`unresolved $ref: ${ref}`);
    }
    node = node[seg];
  }
  return node;
}

function validateValue(value, schema, path, root) {
  if (schema === true) return [];
  if (schema === false) return [`${path}: forbidden by schema=false`];
  if (schema === null || typeof schema !== 'object') return [];

  const errors = [];

  if (typeof schema.$ref === 'string') {
    let target;
    try {
      target = resolveRef(schema.$ref, root);
    } catch (err) {
      return [`${path}: ${err.message}`];
    }
    errors.push(...validateValue(value, target, path, root));
  }

  if (schema.type !== undefined) {
    const types = Array.isArray(schema.type) ? schema.type : [schema.type];
    if (!types.some((t) => matchesType(value, t))) {
      errors.push(`${path}: expected type ${types.join('|')}, got ${typeOf(value)}`);
      return errors;
    }
  }

  if (schema.const !== undefined && JSON.stringify(value) !== JSON.stringify(schema.const)) {
    errors.push(`${path}: expected const ${JSON.stringify(schema.const)}, got ${JSON.stringify(value)}`);
  }

  if (Array.isArray(schema.enum)) {
    const hit = schema.enum.some((e) => JSON.stringify(e) === JSON.stringify(value));
    if (!hit) {
      errors.push(`${path}: value ${JSON.stringify(value)} not in enum [${schema.enum.join(', ')}]`);
    }
  }

  if (typeof value === 'number') {
    if (schema.minimum !== undefined && value < schema.minimum) {
      errors.push(`${path}: ${value} < minimum ${schema.minimum}`);
    }
    if (schema.maximum !== undefined && value > schema.maximum) {
      errors.push(`${path}: ${value} > maximum ${schema.maximum}`);
    }
  }

  if (typeof value === 'string') {
    if (schema.minLength !== undefined && value.length < schema.minLength) {
      errors.push(`${path}: length ${value.length} < minLength ${schema.minLength}`);
    }
    if (schema.maxLength !== undefined && value.length > schema.maxLength) {
      errors.push(`${path}: length ${value.length} > maxLength ${schema.maxLength}`);
    }
    if (schema.pattern !== undefined) {
      let re;
      try {
        re = new RegExp(schema.pattern, 'u');
      } catch (err) {
        errors.push(`${path}: invalid schema pattern ${schema.pattern}: ${err.message}`);
        re = null;
      }
      if (re && !re.test(value)) {
        errors.push(`${path}: string ${JSON.stringify(value)} does not match pattern ${schema.pattern}`);
      }
    }
  }

  if (Array.isArray(value)) {
    if (schema.minItems !== undefined && value.length < schema.minItems) {
      errors.push(`${path}: array length ${value.length} < minItems ${schema.minItems}`);
    }
    if (schema.maxItems !== undefined && value.length > schema.maxItems) {
      errors.push(`${path}: array length ${value.length} > maxItems ${schema.maxItems}`);
    }
    if (schema.uniqueItems === true) {
      const seen = new Set(value.map((item) => JSON.stringify(item)));
      if (seen.size !== value.length) errors.push(`${path}: array items are not unique`);
    }
    if (schema.items !== undefined) {
      value.forEach((item, index) => {
        errors.push(...validateValue(item, schema.items, `${path}[${index}]`, root));
      });
    }
  }

  if (value !== null && typeof value === 'object' && !Array.isArray(value)) {
    if (Array.isArray(schema.required)) {
      for (const key of schema.required) {
        if (!(key in value)) errors.push(`${path}: missing required property ${key}`);
      }
    }
    if (schema.minProperties !== undefined && Object.keys(value).length < schema.minProperties) {
      errors.push(`${path}: property count ${Object.keys(value).length} < minProperties ${schema.minProperties}`);
    }
    if (schema.maxProperties !== undefined && Object.keys(value).length > schema.maxProperties) {
      errors.push(`${path}: property count ${Object.keys(value).length} > maxProperties ${schema.maxProperties}`);
    }
    if (schema.properties !== undefined && typeof schema.properties === 'object') {
      for (const [key, subSchema] of Object.entries(schema.properties)) {
        if (key in value) {
          errors.push(...validateValue(value[key], subSchema, `${path}.${key}`, root));
        }
      }
    }
    if (schema.additionalProperties !== undefined) {
      const known = new Set(Object.keys(schema.properties ?? {}));
      for (const key of Object.keys(value)) {
        if (known.has(key)) continue;
        if (schema.additionalProperties === false) {
          errors.push(`${path}: unexpected property ${key}`);
        } else if (typeof schema.additionalProperties === 'object') {
          errors.push(...validateValue(value[key], schema.additionalProperties, `${path}.${key}`, root));
        }
      }
    }
  }

  if (Array.isArray(schema.allOf)) {
    for (const subSchema of schema.allOf) {
      errors.push(...validateValue(value, subSchema, path, root));
    }
  }

  if (Array.isArray(schema.anyOf)) {
    const results = schema.anyOf.map((subSchema) => validateValue(value, subSchema, path, root));
    if (!results.some((r) => r.length === 0)) {
      errors.push(`${path}: anyOf matched 0 branches (${results.map((r) => r[0]).join(' | ')})`);
    }
  }

  if (Array.isArray(schema.oneOf)) {
    const results = schema.oneOf.map((subSchema) => validateValue(value, subSchema, path, root));
    const matched = results.filter((r) => r.length === 0).length;
    if (matched !== 1) {
      const firsts = results.filter((r) => r.length > 0).map((r) => r[0]).join(' | ');
      errors.push(`${path}: oneOf matched ${matched} branches (${firsts})`);
    }
  }

  if (schema.not !== undefined) {
    const negated = validateValue(value, schema.not, path, root);
    if (negated.length === 0) errors.push(`${path}: value matched forbidden 'not' schema`);
  }

  if (schema.if !== undefined) {
    const cond = validateValue(value, schema.if, path, root);
    if (cond.length === 0) {
      if (schema.then !== undefined) errors.push(...validateValue(value, schema.then, path, root));
    } else if (schema.else !== undefined) {
      errors.push(...validateValue(value, schema.else, path, root));
    }
  }

  return errors;
}

function collectRefProblems(node, root, path, problems) {
  if (node === null || typeof node !== 'object') return;
  if (Array.isArray(node)) {
    node.forEach((item, index) => collectRefProblems(item, root, `${path}[${index}]`, problems));
    return;
  }
  if (typeof node.$ref === 'string') {
    try {
      resolveRef(node.$ref, root);
    } catch (err) {
      problems.push(`${path}.$ref: ${err.message}`);
    }
  }
  for (const [key, value] of Object.entries(node)) {
    if (key === '$ref') continue;
    collectRefProblems(value, root, `${path}.${key}`, problems);
  }
}

function sameSet(a, b) {
  const sa = new Set(a);
  const sb = new Set(b);
  if (sa.size !== sb.size) return false;
  for (const item of sa) if (!sb.has(item)) return false;
  return true;
}

function diffSets(actual, expected) {
  const a = new Set(actual);
  const e = new Set(expected);
  const missing = expected.filter((x) => !a.has(x));
  const extra = actual.filter((x) => !e.has(x));
  return { missing, extra };
}

// ---------- 主流程 ----------

let schema;
let errorsDoc;
try {
  schema = readJson(schemaPath);
  errorsDoc = readJson(errorsPath);
} catch (err) {
  console.error(`FAIL load — ${err.message}`);
  process.exit(1);
}

// 1. schema 元信息与信封
check(
  'schema.$schema is JSON Schema 2020-12',
  schema.$schema === 'https://json-schema.org/draft/2020-12/schema',
  String(schema.$schema)
);

const defs = schema.$defs ?? {};
check('schema.$defs present', defs && typeof defs === 'object' && Object.keys(defs).length > 0);

const rootRefs = (schema.oneOf ?? []).map((b) => b && b.$ref);
check(
  'root oneOf covers Request/Response/Event',
  rootRefs.length === 3 &&
    rootRefs.includes('#/$defs/Request') &&
    rootRefs.includes('#/$defs/Response') &&
    rootRefs.includes('#/$defs/Event'),
  rootRefs.join(', ')
);

const refProblems = [];
collectRefProblems(schema, schema, '$', refProblems);
check('all $ref resolve', refProblems.length === 0, refProblems.join('; '));

function constOfVersion(defName) {
  const prop = defs[defName]?.properties?.v;
  if (!prop) return undefined;
  if (prop.$ref) {
    try {
      return resolveRef(prop.$ref, schema)?.const;
    } catch {
      return undefined;
    }
  }
  return prop.const;
}
check(
  'v is const 1 in Request/Response/Event',
  ['Request', 'Response', 'Event'].every((n) => constOfVersion(n) === 1)
);

check(
  'Event envelope requires v/seq/ts/type/data',
  ['v', 'seq', 'ts', 'type', 'data'].every((k) => (defs.Event?.required ?? []).includes(k))
);
let epochMax;
try {
  epochMax = resolveRef('#/$defs/EpochSec', schema).maximum;
} catch {
  epochMax = undefined;
}
check(
  'timestamps bounded to epoch seconds (max 4102444800)',
  epochMax === 4102444800,
  `maximum=${String(epochMax)}`
);

const JSON_SAFE_MAX = 9007199254740991;
const taskRevMin = defs.TaskSummary?.properties?.rev?.minimum;
check(
  'TaskSummary.rev minimum is 1 (frozen)',
  taskRevMin === 1,
  `minimum=${String(taskRevMin)}`
);
check(
  'JSON integers bounded to 2^53-1 (ByteCount/BytesPerSec)',
  defs.ByteCount?.maximum === JSON_SAFE_MAX &&
    defs.BytesPerSec?.maximum === JSON_SAFE_MAX &&
    defs.TaskSummary?.properties?.rev?.maximum === JSON_SAFE_MAX,
  `ByteCount=${String(defs.ByteCount?.maximum)} BytesPerSec=${String(defs.BytesPerSec?.maximum)}`
);
const nextCursorSchema = defs.TaskListResult?.properties?.nextCursor;
check(
  'TaskListResult.nextCursor optional, string only, omitted on last page',
  nextCursorSchema?.type === 'string' &&
    nextCursorSchema?.minLength === 1 &&
    !(defs.TaskListResult?.required ?? []).includes('nextCursor'),
  JSON.stringify(nextCursorSchema?.type)
);
const queueStatsProps = defs.QueueStats?.properties ?? {};
check(
  'QueueStats.sessionDown/sessionUp are ByteCount bytes (not rate)',
  queueStatsProps.sessionDown?.$ref === '#/$defs/ByteCount' &&
    queueStatsProps.sessionUp?.$ref === '#/$defs/ByteCount' &&
    String(queueStatsProps.sessionDown?.description ?? '').includes('字节') &&
    String(queueStatsProps.sessionDown?.description ?? '').includes('非速率'),
  'desc=' + String(queueStatsProps.sessionDown?.description ?? '').slice(0, 60)
);
check(
  'envelope open objects bound by method/type (no sealed union)',
  defs.Request?.properties?.params?.type === 'object' &&
    defs.Response?.properties?.result?.type === 'object' &&
    defs.Event?.properties?.data?.type === 'object' &&
    !defs.Request?.properties?.params?.oneOf &&
    !defs.Event?.properties?.data?.oneOf,
  'params/result/data are open objects'
);

// 2. 错误码：schema 枚举与 errors.json 一致
const schemaErrorCodes = defs.ErrorCode?.enum ?? [];
const errorFileCodes = Object.keys(errorsDoc.codes ?? {});
check(
  'schema ErrorCode enum matches expected 18 codes',
  sameSet(schemaErrorCodes, EXPECTED_ERROR_CODES),
  JSON.stringify(diffSets(schemaErrorCodes, EXPECTED_ERROR_CODES))
);
check(
  'schema ErrorCode enum matches errors.json codes',
  sameSet(schemaErrorCodes, errorFileCodes),
  JSON.stringify(diffSets(schemaErrorCodes, errorFileCodes))
);
check(
  'Error object requires code/retryable with detail optional',
  ['code', 'retryable'].every((k) => (defs.Error?.required ?? []).includes(k)) &&
    'detail' in (defs.Error?.properties ?? {})
);
check(
  'errors.json languages are zh-CN/zh-TW/en/ko',
  JSON.stringify(errorsDoc.languages) === JSON.stringify(EXPECTED_LANGUAGES),
  JSON.stringify(errorsDoc.languages)
);
check('errors.json keyPrefix is "err."', errorsDoc.keyPrefix === 'err.', String(errorsDoc.keyPrefix));

const errorEntryProblems = [];
for (const code of EXPECTED_ERROR_CODES) {
  const entry = errorsDoc.codes?.[code];
  if (!entry) {
    errorEntryProblems.push(`${code}: missing entry`);
    continue;
  }
  if (typeof entry.retryable !== 'boolean') errorEntryProblems.push(`${code}: retryable not boolean`);
  for (const lang of EXPECTED_LANGUAGES) {
    const key = entry.keys?.[lang];
    if (key !== `err.${code}`) errorEntryProblems.push(`${code}.${lang}: expected err.${code}, got ${String(key)}`);
  }
}
check('every error code has default retryable + four language keys', errorEntryProblems.length === 0, errorEntryProblems.join('; '));

// 3. 模型字段完整性
const taskRequired = defs.TaskSummary?.required ?? [];
const taskProps = Object.keys(defs.TaskSummary?.properties ?? {});
check(
  'TaskSummary required/properties match expected 16 fields',
  sameSet(taskRequired, EXPECTED_TASK_FIELDS) && sameSet(taskProps, EXPECTED_TASK_FIELDS),
  JSON.stringify({
    required: diffSets(taskRequired, EXPECTED_TASK_FIELDS),
    properties: diffSets(taskProps, EXPECTED_TASK_FIELDS)
  })
);
const taskFieldEnum = defs.TaskField?.enum ?? [];
check(
  'TaskField enum equals TaskSummary property names',
  sameSet(taskFieldEnum, taskProps),
  JSON.stringify(diffSets(taskFieldEnum, taskProps))
);

const settingsRequired = defs.SettingsValues?.required ?? [];
const settingsProps = Object.keys(defs.SettingsValues?.properties ?? {});
const settingKeyEnum = defs.SettingKey?.enum ?? [];
check(
  'SettingsValues required/properties/SettingKey match 6 minimal keys',
  sameSet(settingsRequired, EXPECTED_SETTING_KEYS) &&
    sameSet(settingsProps, EXPECTED_SETTING_KEYS) &&
    sameSet(settingKeyEnum, EXPECTED_SETTING_KEYS),
  JSON.stringify({
    required: diffSets(settingsRequired, EXPECTED_SETTING_KEYS),
    properties: diffSets(settingsProps, EXPECTED_SETTING_KEYS),
    settingKey: diffSets(settingKeyEnum, EXPECTED_SETTING_KEYS)
  })
);

// 4. 方法与事件集合
const methodEnum = defs.Request?.properties?.method?.enum ?? [];
const methodDefs = Object.keys(defs.methods ?? {}).filter((k) => k !== 'description');
check(
  'Request.method enum equals minimal method set',
  sameSet(methodEnum, EXPECTED_METHODS),
  JSON.stringify(diffSets(methodEnum, EXPECTED_METHODS))
);
check(
  '$defs.methods keys equal minimal method set',
  sameSet(methodDefs, EXPECTED_METHODS),
  JSON.stringify(diffSets(methodDefs, EXPECTED_METHODS))
);

const methodBindingProblems = [];
for (const method of EXPECTED_METHODS) {
  const branch = (defs.Request?.allOf ?? []).find(
    (b) => b?.if?.properties?.method?.const === method
  );
  if (!branch) {
    methodBindingProblems.push(`${method}: missing if/then binding`);
    continue;
  }
  const expectedRef = defs.methods?.[method]?.params?.$ref;
  const actualRef = branch.then?.properties?.params?.$ref;
  if (!expectedRef || expectedRef !== actualRef) {
    methodBindingProblems.push(`${method}: params ref ${String(actualRef)} != methods ref ${String(expectedRef)}`);
  }
}
check('Request if/then param bindings match methods map', methodBindingProblems.length === 0, methodBindingProblems.join('; '));

const eventEnum = defs.Event?.properties?.type?.enum ?? [];
const eventDataKeys = Object.keys(defs.eventData ?? {}).filter((k) => k !== 'description');
check(
  'Event.type enum equals minimal event set',
  sameSet(eventEnum, EXPECTED_EVENTS),
  JSON.stringify(diffSets(eventEnum, EXPECTED_EVENTS))
);
check(
  '$defs.eventData keys equal minimal event set',
  sameSet(eventDataKeys, EXPECTED_EVENTS),
  JSON.stringify(diffSets(eventDataKeys, EXPECTED_EVENTS))
);

const eventBindingProblems = [];
for (const eventType of EXPECTED_EVENTS) {
  const branch = (defs.Event?.allOf ?? []).find(
    (b) => b?.if?.properties?.type?.const === eventType
  );
  if (!branch) {
    eventBindingProblems.push(`${eventType}: missing if/then binding`);
    continue;
  }
  const actualRef = branch.then?.properties?.data?.$ref;
  if (actualRef !== defs.eventData?.[eventType]?.$ref) {
    eventBindingProblems.push(`${eventType}: data ref mismatch`);
  }
}
check('Event if/then data bindings match eventData map', eventBindingProblems.length === 0, eventBindingProblems.join('; '));

// 5. examples 校验
let files = [];
try {
  files = readdirSync(examplesDir).filter((f) => f.endsWith('.json')).sort();
} catch (err) {
  fail('examples directory readable', err.message);
}

const schemaBySuffix = [
  ['.request.json', 'Request'],
  ['.response.json', 'Response'],
  ['.event.json', 'Event']
];

let validExampleCount = 0;
let invalidExampleCount = 0;

for (const file of files) {
  const expectedInvalid = file.startsWith('invalid-');
  const match = schemaBySuffix.find(([suffix]) => file.endsWith(suffix));
  if (!match) {
    fail(`example ${file}`, 'unrecognized filename suffix (expected .request.json / .response.json / .event.json)');
    continue;
  }
  const [, defName] = match;
  const fullPath = join(examplesDir, file);
  let body;
  try {
    body = readJson(fullPath);
  } catch (err) {
    fail(`example ${file}`, `JSON parse error: ${err.message}`);
    continue;
  }
  const errs = validateValue(body, { $ref: `#/$defs/${defName}` }, '$', schema);
  if (expectedInvalid) {
    if (errs.length > 0) {
      invalidExampleCount += 1;
      ok(`example ${file} rejected as expected`, errs[0]);
    } else {
      fail(`example ${file}`, 'expected invalid but validated as valid');
    }
    continue;
  }
  if (errs.length > 0) {
    fail(`example ${file}`, errs.join('; '));
    continue;
  }
  validExampleCount += 1;

  // 语义复核
  if (defName === 'Request') {
    if (!EXPECTED_METHODS.includes(body.method)) {
      fail(`example ${file}`, `method ${body.method} is outside minimal method set`);
      continue;
    }
  }
  if (defName === 'Response' && body.ok === false) {
    const code = body.error?.code;
    if (!(code in (errorsDoc.codes ?? {}))) {
      fail(`example ${file}`, `error.code ${code} absent from errors.json`);
      continue;
    }
    if (typeof body.error?.retryable !== 'boolean') {
      fail(`example ${file}`, 'error.retryable is not boolean');
      continue;
    }
    if (file === 'error.response.json' && body.error.retryable !== errorsDoc.codes[code].retryable) {
      fail(`example ${file}`, `error.retryable ${body.error.retryable} != errors.json default ${errorsDoc.codes[code].retryable}`);
      continue;
    }
  }
  ok(`example ${file} valid (${defName})`);
}

check('examples: at least 4 valid', validExampleCount >= 4, `valid=${validExampleCount}`);
check('examples: at least 1 invalid', invalidExampleCount >= 1, `invalid=${invalidExampleCount}`);
check('examples: unknown files rejected', files.every((f) => schemaBySuffix.some(([s]) => f.endsWith(s))));

// 6. 汇总
const exampleSummary = `${files.length} files (${validExampleCount} valid, ${invalidExampleCount} invalid expected)`;
if (failures.length === 0) {
  console.log(`CONTRACT-CHECK PASS checks=${passCount} examples=${exampleSummary}`);
  if (checkMode === 'both') console.log(`CONTRACT-CHECK v2=${v2Failed ? 'FAIL' : 'PASS'}`);
  process.exit(v2Failed ? 1 : 0);
} else {
  console.error(`CONTRACT-CHECK FAIL failures=${failures.length} checks=${passCount} examples=${exampleSummary}`);
  for (const failure of failures) {
    console.error(`  - ${failure.name}: ${failure.detail}`);
  }
  process.exit(1);
}

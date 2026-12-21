// ArkTS emitter: strict-style interfaces, string enums, type aliases and runtime guards.
// Generated code uses unknown-based narrowing and carries no explicit dynamic type keyword.
// Output is split into small files (constants / enums / models / guards) for usability.

import { GENERATOR_VERSION } from './model.mjs';

function quote(value) {
  return JSON.stringify(value);
}

function header(model, sourceHashes) {
  const schemaFile = model.sourceInfo?.schemaFile ?? 'engine-api.schema.json';
  const errorsFile = model.sourceInfo?.errorsFile ?? 'errors.json';
  return [
    `// GENERATED — 勿手改，源：${schemaFile}`,
    `// 源 SHA-256: ${schemaFile} ${sourceHashes[schemaFile]}`,
    `// 源 SHA-256: ${errorsFile} ${sourceHashes[errorsFile]}`,
    `// 生成器: mobile/tools/codegen/generate.mjs (v${GENERATOR_VERSION})`,
    `// 契约版本: ${model.contractVersion}`,
    '// 可空性约定: required 字段无 ?；required + nullable 使用 T | null；optional 字段使用 ?。',
    '// 缺席 vs null: 可选字段缺席表示默认语义；显式 null 仅在该字段类型含 null 时合法。'
  ];
}

function literal(value) {
  if (typeof value === 'string') return quote(value);
  if (typeof value === 'boolean') return String(value);
  if (value === null) return 'null';
  return String(value);
}

function tsBase(expr) {
  switch (expr.kind) {
    case 'named':
      return expr.name;
    case 'string':
      return 'string';
    case 'integer':
    case 'number':
      return 'number';
    case 'boolean':
      return 'boolean';
    case 'map':
      return 'Record<string, unknown>';
    case 'array':
      return `Array<${tsType(expr.item)}>`;
    case 'const':
      return literal(expr.value);
    case 'union':
      return expr.options.map((option) => tsType(option)).join(' | ');
    case 'unknown':
      return 'unknown';
    default:
      throw new Error(`unsupported expression kind: ${expr.kind}`);
  }
}

function tsType(expr) {
  const base = tsBase(expr);
  if (!expr.nullable || base === 'unknown') return base;
  return `${base} | null`;
}

function regexLiteral(pattern) {
  return `/${pattern.replace(/\//g, '\\/')}/`;
}

function tsBaseCheck(expr, access, model, seenAliases) {
  switch (expr.kind) {
    case 'named': {
      const entry = model.byName.get(expr.name);
      if (!entry) return 'false';
      if (entry.kind === 'enum' || entry.kind === 'object') {
        return `is${entry.name}(${access})`;
      }
      if (entry.kind === 'alias') {
        if (seenAliases.has(entry.name)) return 'false';
        const nextSeen = new Set(seenAliases);
        nextSeen.add(entry.name);
        if (entry.target.kind === 'ref') {
          return tsCheckExpr({ kind: 'named', name: entry.target.name, nullable: false }, access, model, nextSeen);
        }
        if (entry.target.kind === 'const') {
          return `${access} === ${literal(entry.target.value)}`;
        }
        return tsCheckExpr(entry.target.expr, access, model, nextSeen);
      }
      return 'false';
    }
    case 'string': {
      const parts = [`typeof ${access} === "string"`];
      if (expr.minLength !== undefined) parts.push(`${access}.length >= ${expr.minLength}`);
      if (expr.maxLength !== undefined) parts.push(`${access}.length <= ${expr.maxLength}`);
      if (expr.pattern !== undefined) parts.push(`${regexLiteral(expr.pattern)}.test(${access})`);
      return parts.length === 1 ? parts[0] : `(${parts.join(' && ')})`;
    }
    case 'integer': {
      const args = [access];
      if (expr.minimum !== undefined) args.push(String(expr.minimum));
      if (expr.maximum !== undefined) {
        if (expr.minimum === undefined) args.push('undefined');
        args.push(String(expr.maximum));
      }
      return `isIntegerNumber(${args.join(', ')})`;
    }
    case 'number': {
      const parts = [`typeof ${access} === "number"`, `Number.isFinite(${access})`];
      if (expr.minimum !== undefined) parts.push(`${access} >= ${expr.minimum}`);
      if (expr.maximum !== undefined) parts.push(`${access} <= ${expr.maximum}`);
      return `(${parts.join(' && ')})`;
    }
    case 'boolean':
      return `typeof ${access} === "boolean"`;
    case 'map':
      return `isRecord(${access})`;
    case 'array': {
      const parts = [`Array.isArray(${access})`];
      if (expr.minItems !== undefined) parts.push(`${access}.length >= ${expr.minItems}`);
      if (expr.uniqueItems) parts.push(`new Set(${access}).size === ${access}.length`);
      const itemCheck = tsCheckExpr(expr.item, 'item', model, seenAliases);
      parts.push(`${access}.every((item: unknown) => (${itemCheck}))`);
      return `(${parts.join(' && ')})`;
    }
    case 'const':
      return `${access} === ${literal(expr.value)}`;
    case 'union':
      return `(${expr.options.map((option) => tsCheckExpr(option, access, model, seenAliases)).join(' || ')})`;
    case 'unknown':
      return 'true';
    default:
      throw new Error(`unsupported expression kind: ${expr.kind}`);
  }
}

function tsCheckExpr(expr, access, model, seenAliases = new Set()) {
  const base = tsBaseCheck(expr, access, model, seenAliases);
  if (expr.nullable) {
    return `(${access} === null || (${base}))`;
  }
  return base;
}

function enumGuardLines(entry) {
  const lines = [];
  lines.push(`/** ${entry.path}。 */`);
  lines.push(`export function is${entry.name}(value: unknown): value is ${entry.name} {`);
  const comparisons = entry.values.map((v) => `value === ${entry.name}.${v.constName}`);
  if (comparisons.length <= 3) {
    lines.push(`  return ${comparisons.join(' || ')};`);
  } else {
    lines.push('  return (');
    comparisons.forEach((comparison, index) => {
      const tail = index === comparisons.length - 1 ? '' : ' ||';
      lines.push(`    ${comparison}${tail}`);
    });
    lines.push('  );');
  }
  lines.push('}');
  return lines;
}

function objectGuardLines(entry, model) {
  const lines = [];
  lines.push(`/** ${entry.path}。 */`);
  lines.push(`export function is${entry.name}(value: unknown): value is ${entry.name} {`);
  lines.push('  if (!isRecord(value)) {');
  lines.push('    return false;');
  lines.push('  }');
  if (entry.schema.minProperties !== undefined) {
    lines.push(`  if (Object.keys(value).length < ${entry.schema.minProperties}) {`);
    lines.push('    return false;');
    lines.push('  }');
  }
  if (entry.schema.maxProperties !== undefined) {
    lines.push(`  if (Object.keys(value).length > ${entry.schema.maxProperties}) {`);
    lines.push('    return false;');
    lines.push('  }');
  }
  if (entry.fields.length === 0) {
    lines.push('  return true;');
    lines.push('}');
    return lines;
  }
  for (const field of entry.fields) {
    const access = `value.${field.name}`;
    const check = tsCheckExpr(field.type, access, model);
    if (field.required) {
      lines.push(`  if (!hasOwn(value, ${quote(field.name)})) {`);
      lines.push('    return false;');
      lines.push('  }');
      lines.push(`  if (!(${check})) {`);
      lines.push('    return false;');
      lines.push('  }');
    } else {
      lines.push(`  if (${access} !== undefined && !(${check})) {`);
      lines.push('    return false;');
      lines.push('  }');
    }
  }
  if (entry.name === 'Response') {
    lines.push('  if (value.ok === true) {');
    lines.push('    if (!hasOwn(value, "result") || !isRecord(value.result) || hasOwn(value, "error")) {');
    lines.push('      return false;');
    lines.push('    }');
    lines.push('  } else if (value.ok === false) {');
    lines.push('    if (!hasOwn(value, "error") || !isErrorObject(value.error) || hasOwn(value, "result")) {');
    lines.push('      return false;');
    lines.push('    }');
    lines.push('  }');
  }
  lines.push('  return true;');
  lines.push('}');
  return lines;
}

function errorRetryableLines(errorEnum) {
  const lines = [];
  lines.push('export function errorRetryableDefault(code: ErrorCode): boolean {');
  const retryable = errorEnum.values.filter((v) => v.defaultRetryable === true);
  if (retryable.length === 0) {
    lines.push('  return false;');
  } else {
    lines.push('  switch (code) {');
    for (const value of retryable) {
      lines.push(`    case ErrorCode.${value.constName}:`);
    }
    lines.push('      return true;');
    lines.push('    default:');
    lines.push('      return false;');
    lines.push('  }');
  }
  lines.push('}');
  return lines;
}

function finish(lines) {
  return `${lines.join('\n').replace(/\n+$/, '')}\n`;
}

export function emitArkTs(model, sourceHashes) {
  const files = new Map();

  // ---- XdEnums.ets ----
  const enums = [...header(model, sourceHashes)];
  enums.push('');
  enums.push('// ---------- 枚举 ----------');
  for (const entry of model.enums) {
    enums.push(`/** ${entry.path}。${entry.name === 'ErrorCode' ? '默认 retryable 见 errorRetryableDefault。' : ''} */`);
    enums.push(`export enum ${entry.name} {`);
    for (const value of entry.values) {
      enums.push(`  ${value.constName} = ${quote(value.wire)},`);
    }
    enums.push('}');
    enums.push('');
  }
  enums.push(...errorRetryableLines(model.byName.get('ErrorCode')));
  files.set('arkts/XdEnums.ets', finish(enums));

  // ---- XdModels.ets ----
  const models = [...header(model, sourceHashes)];
  models.push(`import { ${model.enums.map((e) => e.name).join(', ')} } from './XdEnums';`);
  models.push('');
  models.push('// ---------- 类型别名 ----------');
  for (const entry of model.aliases) {
    let target;
    if (entry.target.kind === 'ref') target = entry.target.name;
    else if (entry.target.kind === 'const') target = literal(entry.target.value);
    else target = tsBase(entry.target.expr);
    models.push(`/** ${entry.path}。 */`);
    models.push(`export type ${entry.name} = ${target};`);
    models.push('');
  }
  models.push('// ---------- 数据模型 ----------');
  for (const entry of model.objects) {
    models.push(`/** ${entry.path}。 */`);
    models.push(`export interface ${entry.name} {`);
    for (const field of entry.fields) {
      const optional = field.required ? '' : '?';
      models.push(`  ${field.name}${optional}: ${tsType(field.type)};`);
    }
    models.push('}');
    models.push('');
  }
  files.set('arkts/XdModels.ets', finish(models));

  // ---- XdConstants.ets ----
  const constants = [...header(model, sourceHashes)];
  constants.push("import { EventType, RequestMethod } from './XdEnums';");
  constants.push('');
  constants.push('// ---------- 契约常量 ----------');
  constants.push(`export const XD_CONTRACT_VERSION: number = ${model.contractVersion};`);
  constants.push('');
  constants.push('export const XD_METHODS: RequestMethod[] = [');
  for (const value of model.methodEnum.values) {
    constants.push(`  RequestMethod.${value.constName},`);
  }
  constants.push('];');
  constants.push('');
  constants.push('export const XD_EVENT_TYPES: EventType[] = [');
  for (const value of model.eventEnum.values) {
    constants.push(`  EventType.${value.constName},`);
  }
  constants.push('];');
  files.set('arkts/XdConstants.ets', finish(constants));

  // ---- XdGuards.ets ----
  const guards = [...header(model, sourceHashes)];
  guards.push("import {");
  const enumNames = model.enums.map((e) => e.name);
  enumNames.forEach((name, index) => {
    guards.push(`  ${name}${index === enumNames.length - 1 ? '' : ','}`);
  });
  guards.push("} from './XdEnums';");
  guards.push("import {");
  const objectNames = model.objects.map((o) => o.name);
  objectNames.forEach((name, index) => {
    guards.push(`  ${name}${index === objectNames.length - 1 ? '' : ','}`);
  });
  guards.push("} from './XdModels';");
  guards.push('');
  guards.push('// ---------- 类型守卫 ----------');
  guards.push('// 守卫覆盖生成的枚举与对象字段形状；Request.params 按 method、Event.data 按 type 的细分绑定由 schema allOf 表达，调用点按 XD_METHODS / XD_EVENT_TYPES 分派到对应模型。');
  guards.push('');
  guards.push('function isRecord(value: unknown): value is Record<string, unknown> {');
  guards.push('  return typeof value === "object" && value !== null && !Array.isArray(value);');
  guards.push('}');
  guards.push('');
  guards.push('function hasOwn(value: Record<string, unknown>, key: string): boolean {');
  guards.push('  return Object.prototype.hasOwnProperty.call(value, key);');
  guards.push('}');
  guards.push('');
  guards.push('function isIntegerNumber(value: unknown, minimum?: number, maximum?: number): value is number {');
  guards.push('  if (typeof value !== "number" || !Number.isInteger(value)) {');
  guards.push('    return false;');
  guards.push('  }');
  guards.push('  if (minimum !== undefined && value < minimum) {');
  guards.push('    return false;');
  guards.push('  }');
  guards.push('  if (maximum !== undefined && value > maximum) {');
  guards.push('    return false;');
  guards.push('  }');
  guards.push('  return true;');
  guards.push('}');
  guards.push('');
  for (const entry of model.enums) {
    guards.push(...enumGuardLines(entry));
    guards.push('');
  }
  for (const entry of model.objects) {
    guards.push(...objectGuardLines(entry, model));
    guards.push('');
  }
  files.set('arkts/XdGuards.ets', finish(guards));

  return files;
}

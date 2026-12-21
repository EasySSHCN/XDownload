// Kotlin emitter: plain data classes, enums and type aliases, split into small files.
// Generated code avoids serializer annotations so it compiles with the Kotlin stdlib alone.

import { GENERATOR_VERSION, KOTLIN_PACKAGE } from './model.mjs';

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
    '// 可空性约定: required 字段无默认值；required + nullable 使用 T?；optional 字段统一使用 T? = null。',
    '// 缺席 vs null: 生成类型仅表达可空性；解析层须先判断字段是否存在（present + null 才是 null；缺席按默认语义）。',
    `package ${KOTLIN_PACKAGE}`,
    ''
  ];
}

function ktBase(expr) {
  switch (expr.kind) {
    case 'named':
      return expr.name;
    case 'string':
      return 'String';
    case 'integer':
      return 'Long';
    case 'number':
      return 'Double';
    case 'boolean':
      return 'Boolean';
    case 'map':
      return 'Map<String, Any?>';
    case 'array':
      return `List<${ktType(expr.item)}>`;
    case 'const':
      if (typeof expr.value === 'string') return 'String';
      if (typeof expr.value === 'boolean') return 'Boolean';
      if (Number.isInteger(expr.value)) return 'Long';
      return 'Double';
    case 'unknown':
      return 'Any?';
    case 'union':
      throw new Error('Kotlin emitter received a multi-branch union');
    default:
      throw new Error(`unsupported expression kind: ${expr.kind}`);
  }
}

function ktType(expr) {
  const base = ktBase(expr);
  if (!expr.nullable) return base;
  return base.endsWith('?') ? base : `${base}?`;
}

function aliasTarget(entry) {
  if (entry.target.kind === 'ref') return entry.target.name;
  if (entry.target.kind === 'const') {
    if (typeof entry.target.value === 'string') return 'String';
    if (typeof entry.target.value === 'boolean') return 'Boolean';
    if (Number.isInteger(entry.target.value)) return 'Long';
    return 'Double';
  }
  return ktBase(entry.target.expr);
}

function aliasComment(entry) {
  if (entry.target.kind === 'const') {
    return `${entry.path} 的常量类型（const = ${String(entry.target.value)}）。`;
  }
  if (entry.target.kind === 'ref') {
    return `${entry.path} 的别名（指向 ${entry.target.name}）。`;
  }
  const expr = entry.target.expr;
  if (expr.kind === 'integer') {
    const range = [];
    if (expr.minimum !== undefined) range.push(`最小 ${expr.minimum}`);
    if (expr.maximum !== undefined) range.push(`最大 ${expr.maximum}`);
    return `${entry.path} 的整数别名${range.length ? `（${range.join('，')}）` : ''}。`;
  }
  if (expr.kind === 'string' && expr.pattern) {
    return `${entry.path} 的字符串别名（pattern ${expr.pattern}）。`;
  }
  if (expr.kind === 'string') return `${entry.path} 的字符串别名。`;
  return `${entry.path} 的别名。`;
}

function constComment(expr) {
  if (expr.kind === 'const') return ` // const: ${quote(expr.value)}`;
  return '';
}

function enumLines(entry) {
  const lines = [];
  lines.push(`/** ${entry.path}。${entry.name === 'ErrorCode' ? 'defaultRetryable 取自 errors.json。' : ''} */`);
  if (entry.name === 'ErrorCode') {
    lines.push(`enum class ${entry.name}(val wire: String, val defaultRetryable: Boolean) {`);
    for (const value of entry.values) {
      lines.push(`    ${value.constName}(${quote(value.wire)}, ${value.defaultRetryable}),`);
    }
  } else {
    lines.push(`enum class ${entry.name}(val wire: String) {`);
    for (const value of entry.values) {
      lines.push(`    ${value.constName}(${quote(value.wire)}),`);
    }
  }
  lines.push('    ;');
  lines.push('');
  lines.push('    companion object {');
  lines.push(`        fun fromWire(value: String): ${entry.name}? = values().firstOrNull { it.wire == value }`);
  lines.push('    }');
  lines.push('}');
  return lines;
}

function objectLines(entry) {
  const lines = [];
  const minProperties = entry.schema.minProperties !== undefined ? `（minProperties=${entry.schema.minProperties}）` : '';
  lines.push(`/** ${entry.path}${minProperties}。 */`);
  if (entry.fields.length === 0) {
    lines.push(`class ${entry.name}`);
    return lines;
  }
  lines.push(`data class ${entry.name}(`);
  entry.fields.forEach((field, index) => {
    const base = ktBase(field.type);
    const needsMark = field.type.nullable || !field.required;
    const typeText = needsMark && !base.endsWith('?') ? `${base}?` : base;
    const defaultValue = field.required ? '' : ' = null';
    const comma = index === entry.fields.length - 1 ? '' : ',';
    lines.push(`    val ${field.name}: ${typeText}${defaultValue}${comma}${constComment(field.type)}`);
  });
  lines.push(')');
  return lines;
}

function constantNameBlock(loaderName, values) {
  const lines = [`object ${loaderName} {`];
  for (const value of values) {
    lines.push(`    const val ${value.constName}: String = ${quote(value.wire)}`);
  }
  lines.push('');
  lines.push(`    val all: List<String> = listOf(${values.map((v) => v.constName).join(', ')})`);
  lines.push('}');
  return lines;
}

function finish(lines) {
  return `${lines.join('\n').replace(/\n+$/, '')}\n`;
}

export function emitKotlin(model, sourceHashes) {
  const files = new Map();

  const constants = [...header(model, sourceHashes)];
  constants.push('// ---------- 契约常量 ----------');
  constants.push(`const val XD_CONTRACT_VERSION: Long = ${model.contractVersion}L`);
  constants.push('');
  constants.push(...constantNameBlock('XdMethods', model.methodEnum.values));
  constants.push('');
  constants.push(...constantNameBlock('XdEvents', model.eventEnum.values));
  files.set('kotlin/XdConstants.kt', finish(constants));

  const aliases = [...header(model, sourceHashes)];
  aliases.push('// ---------- 类型别名 ----------');
  for (const entry of model.aliases) {
    aliases.push(`/** ${aliasComment(entry)} */`);
    aliases.push(`typealias ${entry.name} = ${aliasTarget(entry)}`);
    aliases.push('');
  }
  files.set('kotlin/XdAliases.kt', finish(aliases));

  const enums = [...header(model, sourceHashes)];
  enums.push('// ---------- 枚举 ----------');
  for (const entry of model.enums) {
    enums.push(...enumLines(entry));
    enums.push('');
  }
  files.set('kotlin/XdEnums.kt', finish(enums));

  const models = [...header(model, sourceHashes)];
  models.push('// ---------- 数据模型 ----------');
  for (const entry of model.objects) {
    models.push(...objectLines(entry));
    models.push('');
  }
  files.set('kotlin/XdModels.kt', finish(models));

  return files;
}

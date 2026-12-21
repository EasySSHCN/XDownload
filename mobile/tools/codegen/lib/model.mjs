// Contract model builder: schema + errors.json -> deterministic type IR.
// Zero dependencies. No timestamps or environment-specific data enter the IR.

import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

export const GENERATOR_NAME = 'xdownload-mobile-codegen';
export const GENERATOR_VERSION = '1.0.0';
export const KOTLIN_PACKAGE = 'cn.xdownload.mobile.contract';

export const CONTRACT_PROFILES = {
  v1: {
    schemaRel: 'engine-api.schema.json',
    errorsRel: 'errors.json',
    schemaFile: 'engine-api.schema.json',
    errorsFile: 'errors.json',
    schemaPath: 'mobile/contracts/engine-api.schema.json',
    errorsPath: 'mobile/contracts/errors.json'
  },
  v2: {
    schemaRel: 'v2/engine-api.v2.schema.json',
    errorsRel: 'v2/errors.v2.json',
    schemaFile: 'engine-api.v2.schema.json',
    errorsFile: 'errors.v2.json',
    schemaPath: 'mobile/contracts/v2/engine-api.v2.schema.json',
    errorsPath: 'mobile/contracts/v2/errors.v2.json'
  }
};

export const DEFAULT_SOURCE_INFO = CONTRACT_PROFILES.v1;

const SKIP_DEFS = new Set(['methods', 'eventData']);
const NAME_OVERRIDES = new Map([['Error', 'ErrorObject']]);

// Every inline enum / inline object in the schema has an explicit generated name.
// A new inline shape without an entry here causes generation to fail loudly.
const INLINE_TYPE_NAMES = {
  'ChecksumSpec.algo': 'ChecksumAlgo',
  'TaskListParams.filter': 'TaskFilter',
  'TaskListParams.sort': 'TaskSort',
  'TaskListParams.sort.key': 'TaskSortKey',
  'TaskGetParams.include[]': 'TaskInclude',
  'TaskActionParams.action': 'TaskAction',
  'TaskNotifyEventData.kind': 'TaskNotifyKind',
  'Request.method': 'RequestMethod',
  'Event.type': 'EventType',
  'EngineStartParams.logLevel': 'LogLevel',
  'TaskAddParams.urls[]': 'TaskAddUrl',
  'TaskAddResult.tasks[]': 'TaskAddTaskResult'
};

export function sha256Hex(buffer) {
  return createHash('sha256').update(buffer).digest('hex');
}

export function loadContractSources(contractsDir, profile = 'v1') {
  const sourceInfo = CONTRACT_PROFILES[profile];
  if (!sourceInfo) throw new Error(`unknown contract profile: ${String(profile)}`);
  const schemaPath = join(contractsDir, ...sourceInfo.schemaRel.split('/'));
  const errorsPath = join(contractsDir, ...sourceInfo.errorsRel.split('/'));
  const schemaBuffer = readFileSync(schemaPath);
  const errorsBuffer = readFileSync(errorsPath);
  const schema = JSON.parse(schemaBuffer.toString('utf8'));
  const errorsDoc = JSON.parse(errorsBuffer.toString('utf8'));
  return {
    schema,
    errorsDoc,
    sourceInfo,
    sourceHashes: {
      [sourceInfo.schemaFile]: sha256Hex(schemaBuffer),
      [sourceInfo.errorsFile]: sha256Hex(errorsBuffer)
    }
  };
}

function refToDefKey(ref) {
  if (typeof ref !== 'string' || !ref.startsWith('#/$defs/')) {
    throw new Error(`unsupported $ref: ${String(ref)}`);
  }
  return ref.slice('#/$defs/'.length);
}

function generatedName(defKey) {
  return NAME_OVERRIDES.get(defKey) ?? defKey;
}

function refToTypeName(ref) {
  return generatedName(refToDefKey(ref));
}

function isNullSchema(schema) {
  return schema && schema.type === 'null';
}

function enumConstantName(wire) {
  return wire
    .replace(/([a-z0-9])([A-Z])/g, '$1_$2')
    .replace(/[^A-Za-z0-9]+/g, '_')
    .toUpperCase()
    .replace(/^_+|_+$/g, '');
}

export function buildContractModel(schema, errorsDoc, sourceInfo = DEFAULT_SOURCE_INFO) {
  const defs = schema.$defs;
  if (!defs || typeof defs !== 'object') {
    throw new Error('schema.$defs missing');
  }

  const schemaErrorCodes = defs.ErrorCode?.enum;
  if (!Array.isArray(schemaErrorCodes) || schemaErrorCodes.length === 0) {
    throw new Error('schema ErrorCode.enum missing');
  }
  const errorCodes = Object.keys(errorsDoc.codes ?? {});
  const schemaSet = new Set(schemaErrorCodes);
  const errorSet = new Set(errorCodes);
  const onlySchema = schemaErrorCodes.filter((c) => !errorSet.has(c));
  const onlyErrors = errorCodes.filter((c) => !schemaSet.has(c));
  if (onlySchema.length > 0 || onlyErrors.length > 0) {
    throw new Error(
      `ErrorCode set mismatch: schema-only=[${onlySchema.join(', ')}] errors-only=[${onlyErrors.join(', ')}]`
    );
  }
  for (const code of schemaErrorCodes) {
    if (typeof errorsDoc.codes[code]?.retryable !== 'boolean') {
      throw new Error(`errors.json retryable for ${code} is not boolean`);
    }
  }

  const contractVersion = defs.ContractVersion?.const;
  if (typeof contractVersion !== 'number') {
    throw new Error('ContractVersion.const is not a number');
  }

  const entries = [];
  const byName = new Map();
  const byPath = new Map();

  function register(entry) {
    if (byName.has(entry.name)) {
      throw new Error(`generated name collision: ${entry.name}`);
    }
    if (byPath.has(entry.path)) {
      throw new Error(`generated path collision: ${entry.path}`);
    }
    entries.push(entry);
    byName.set(entry.name, entry);
    byPath.set(entry.path, entry);
  }

  function registerSynthetic(kind, path, schemaNode) {
    const name = INLINE_TYPE_NAMES[path];
    if (!name) {
      throw new Error(`unregistered inline type path: ${path}`);
    }
    if (kind === 'enum') {
      register({ kind: 'enum', name, path, schema: schemaNode });
      return;
    }
    register({ kind: 'object', name, path, schema: schemaNode });
    scanObject(path, schemaNode);
  }

  function discoverInline(path, schemaNode) {
    if (!schemaNode || typeof schemaNode !== 'object') return;

    if (typeof schemaNode.$ref === 'string') return;

    if (Array.isArray(schemaNode.anyOf)) {
      const nonNull = schemaNode.anyOf.filter((b) => !isNullSchema(b));
      if (nonNull.length === 1) discoverInline(path, nonNull[0]);
      return;
    }

    if (Array.isArray(schemaNode.type)) {
      const nonNull = schemaNode.type.filter((t) => t !== 'null');
      if (nonNull.length === 1) {
        discoverInline(path, { ...schemaNode, type: nonNull[0] });
      }
      return;
    }

    if (schemaNode.items) {
      discoverInline(`${path}[]`, schemaNode.items);
      return;
    }

    if (Array.isArray(schemaNode.enum)) {
      registerSynthetic('enum', path, schemaNode);
      return;
    }

    if (
      (schemaNode.type === 'object' || schemaNode.properties) &&
      schemaNode.properties &&
      Object.keys(schemaNode.properties).length > 0
    ) {
      registerSynthetic('object', path, schemaNode);
    }
  }

  function scanObject(path, schemaNode) {
    for (const [propName, propSchema] of Object.entries(schemaNode.properties ?? {})) {
      discoverInline(`${path}.${propName}`, propSchema);
    }
  }

  for (const [defKey, schemaNode] of Object.entries(defs)) {
    if (SKIP_DEFS.has(defKey)) continue;
    const path = defKey;
    const name = generatedName(defKey);

    if (Array.isArray(schemaNode.enum)) {
      register({ kind: 'enum', name, path, schema: schemaNode });
    } else if (typeof schemaNode.$ref === 'string') {
      register({ kind: 'alias', name, path, schema: schemaNode, target: { kind: 'ref', name: refToTypeName(schemaNode.$ref) } });
    } else if (schemaNode.const !== undefined) {
      register({ kind: 'alias', name, path, schema: schemaNode, target: { kind: 'const', value: schemaNode.const } });
    } else if (
      schemaNode.type === 'object' ||
      (schemaNode.properties && typeof schemaNode.properties === 'object')
    ) {
      register({ kind: 'object', name, path, schema: schemaNode });
      scanObject(path, schemaNode);
    } else if (typeof schemaNode.type === 'string') {
      register({ kind: 'alias', name, path, schema: schemaNode, target: { kind: 'scalar' } });
    } else {
      throw new Error(`unsupported definition shape: ${defKey}`);
    }
  }

  function resolveExpr(schemaNode, path) {
    if (typeof schemaNode.$ref === 'string') {
      const name = refToTypeName(schemaNode.$ref);
      if (!byName.has(name)) throw new Error(`unresolved generated type: ${name}`);
      return { kind: 'named', name, nullable: false };
    }

    if (Array.isArray(schemaNode.anyOf)) {
      const branches = schemaNode.anyOf;
      const nullable = branches.some((b) => isNullSchema(b));
      const nonNull = branches.filter((b) => !isNullSchema(b));
      const resolved = nonNull.map((b) => resolveExpr(b, path));
      if (resolved.length === 1) {
        return { ...resolved[0], nullable: resolved[0].nullable || nullable };
      }
      return { kind: 'union', options: resolved, nullable };
    }

    if (Array.isArray(schemaNode.type)) {
      const nullable = schemaNode.type.includes('null');
      const types = schemaNode.type.filter((t) => t !== 'null');
      if (types.length !== 1) {
        throw new Error(`unsupported multi-type expression at ${path}`);
      }
      const resolved = resolveExpr({ ...schemaNode, type: types[0] }, path);
      return { ...resolved, nullable: resolved.nullable || nullable };
    }

    if (Array.isArray(schemaNode.enum)) {
      const entry = byPath.get(path);
      if (!entry || entry.kind !== 'enum') {
        throw new Error(`inline enum has no registered type at ${path}`);
      }
      return { kind: 'named', name: entry.name, nullable: false };
    }

    if (schemaNode.const !== undefined) {
      return { kind: 'const', value: schemaNode.const, nullable: false };
    }

    if (schemaNode.type === 'object' || schemaNode.properties) {
      if (schemaNode.properties && Object.keys(schemaNode.properties).length > 0) {
        const entry = byPath.get(path);
        if (!entry || entry.kind !== 'object') {
          throw new Error(`inline object has no registered type at ${path}`);
        }
        return { kind: 'named', name: entry.name, nullable: false };
      }
      return { kind: 'map', nullable: false };
    }

    if (schemaNode.type === 'array') {
      const item = schemaNode.items ? resolveExpr(schemaNode.items, `${path}[]`) : { kind: 'unknown', nullable: false };
      return {
        kind: 'array',
        item,
        minItems: schemaNode.minItems,
        uniqueItems: schemaNode.uniqueItems === true,
        nullable: false
      };
    }

    if (schemaNode.type === 'string') {
      return {
        kind: 'string',
        minLength: schemaNode.minLength,
        maxLength: schemaNode.maxLength,
        pattern: schemaNode.pattern,
        nullable: false
      };
    }

    if (schemaNode.type === 'integer') {
      return {
        kind: 'integer',
        minimum: schemaNode.minimum,
        maximum: schemaNode.maximum,
        nullable: false
      };
    }

    if (schemaNode.type === 'number') {
      return {
        kind: 'number',
        minimum: schemaNode.minimum,
        maximum: schemaNode.maximum,
        nullable: false
      };
    }

    if (schemaNode.type === 'boolean') {
      return { kind: 'boolean', nullable: false };
    }

    return { kind: 'unknown', nullable: false };
  }

  for (const entry of entries) {
    if (entry.kind === 'object') {
      const required = new Set(entry.schema.required ?? []);
      entry.fields = Object.entries(entry.schema.properties ?? {}).map(([name, propSchema]) => {
        const expr = resolveExpr(propSchema, `${entry.path}.${name}`);
        return {
          name,
          type: expr,
          required: required.has(name),
          nullable: expr.nullable === true
        };
      });
    }
    if (entry.kind === 'alias' && entry.target.kind === 'scalar') {
      entry.target.expr = resolveExpr(entry.schema, entry.path);
    }
    if (entry.kind === 'enum') {
      const seen = new Set();
      entry.values = entry.schema.enum.map((wire) => {
        const constName = enumConstantName(wire);
        if (seen.has(constName)) {
          throw new Error(`enum constant collision in ${entry.name}: ${constName}`);
        }
        seen.add(constName);
        const value = { wire, constName };
        if (entry.name === 'ErrorCode') {
          value.defaultRetryable = errorsDoc.codes[wire].retryable;
        }
        return value;
      });
    }
  }

  for (const entry of entries) {
    if (entry.kind === 'alias' && entry.target.kind === 'ref' && !byName.has(entry.target.name)) {
      throw new Error(`unresolved alias target: ${entry.target.name}`);
    }
  }

  const enums = entries.filter((e) => e.kind === 'enum');
  const objects = entries.filter((e) => e.kind === 'object');
  const aliases = entries.filter((e) => e.kind === 'alias');

  const methods = Object.entries(defs.methods ?? {})
    .filter(([key]) => key !== 'description')
    .map(([name, body]) => ({
      name,
      paramsType: refToTypeName(body.params.$ref),
      resultType: refToTypeName(body.result.$ref)
    }));

  const events = Object.entries(defs.eventData ?? {})
    .filter(([key]) => key !== 'description')
    .map(([name, refSchema]) => ({
      name,
      dataType: refToTypeName(refSchema.$ref)
    }));

  const methodEnum = byName.get('RequestMethod');
  const eventEnum = byName.get('EventType');
  if (!methodEnum || methodEnum.kind !== 'enum') throw new Error('RequestMethod enum missing');
  if (!eventEnum || eventEnum.kind !== 'enum') throw new Error('EventType enum missing');

  return {
    schema,
    errorsDoc,
    contractVersion,
    sourceInfo,
    entries,
    byName,
    byPath,
    enums,
    objects,
    aliases,
    methods,
    events,
    methodEnum,
    eventEnum
  };
}

export { enumConstantName, generatedName };

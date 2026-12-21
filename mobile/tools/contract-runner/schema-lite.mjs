// schema-lite.mjs — 零依赖的 JSON Schema 子集校验器（覆盖 engine-api.schema.json 用到的关键字）
// 关键字：$ref（仅 #/ 内部指针）、type、const、enum、minimum、maximum、minLength、maxLength、
// pattern、minItems、maxItems、uniqueItems、items、required、minProperties、maxProperties、
// properties、additionalProperties、allOf、anyOf、oneOf、not、if/then/else。
// 与 mobile/tools/contract-check.mjs 的校验语义保持一致（同一契约真源，避免硬编码模型）。

export function typeOf(value) {
  if (value === null) return 'null';
  if (Array.isArray(value)) return 'array';
  if (Number.isInteger(value)) return 'integer';
  if (typeof value === 'number') return 'number';
  return typeof value;
}

export function matchesType(value, type) {
  const actual = typeOf(value);
  if (type === 'number') return actual === 'number' || actual === 'integer';
  return actual === type;
}

export function resolveRef(ref, root) {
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

export function validateValue(value, schema, path, root) {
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
    if (!hit) errors.push(`${path}: value ${JSON.stringify(value)} not in enum [${schema.enum.join(', ')}]`);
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

// 校验 value 是否满足 root schema 内部指针 ref 指向的节点
export function validateRef(value, ref, root, path = '$') {
  return validateValue(value, { $ref: ref }, path, root);
}

// util.mjs — contract-runner / mock-adapter 共用的小工具（零依赖）

export function deepEqual(a, b) {
  if (a === b) return true;
  if (Number.isNaN(a) && Number.isNaN(b)) return true;
  if (a === null || b === null || typeof a !== 'object' || typeof b !== 'object') return false;
  const aArr = Array.isArray(a);
  const bArr = Array.isArray(b);
  if (aArr !== bArr) return false;
  if (aArr) {
    if (a.length !== b.length) return false;
    for (let i = 0; i < a.length; i += 1) if (!deepEqual(a[i], b[i])) return false;
    return true;
  }
  const ak = Object.keys(a);
  const bk = Object.keys(b);
  if (ak.length !== bk.length) return false;
  for (const k of ak) {
    if (!Object.prototype.hasOwnProperty.call(b, k)) return false;
    if (!deepEqual(a[k], b[k])) return false;
  }
  return true;
}

export function parsePath(expr) {
  if (typeof expr !== 'string' || expr === '') return [];
  const tokens = [];
  let buf = '';
  let i = 0;
  while (i < expr.length) {
    const ch = expr[i];
    if (ch === '.') {
      if (buf) {
        tokens.push(buf);
        buf = '';
      }
      i += 1;
    } else if (ch === '[') {
      if (buf) {
        tokens.push(buf);
        buf = '';
      }
      const j = expr.indexOf(']', i);
      if (j === -1) throw new Error(`bad path (missing ]): ${expr}`);
      const inner = expr.slice(i + 1, j);
      tokens.push(/^\d+$/.test(inner) ? Number(inner) : inner);
      i = j + 1;
    } else {
      buf += ch;
      i += 1;
    }
  }
  if (buf) tokens.push(buf);
  return tokens;
}

export function getPath(root, expr) {
  if (!expr) return root;
  let cur = root;
  for (const t of parsePath(expr)) {
    if (cur === null || cur === undefined) return undefined;
    if (typeof cur !== 'object') return undefined;
    cur = cur[t];
  }
  return cur;
}

export function setPath(root, expr, value) {
  const tokens = parsePath(expr);
  if (!tokens.length) throw new Error('setPath: empty path');
  let cur = root;
  for (let i = 0; i < tokens.length - 1; i += 1) {
    const t = tokens[i];
    const next = tokens[i + 1];
    if (cur[t] === undefined || cur[t] === null || typeof cur[t] !== 'object') {
      cur[t] = typeof next === 'number' ? [] : {};
    }
    cur = cur[t];
  }
  cur[tokens[tokens.length - 1]] = value;
}

export function deletePath(root, expr) {
  const tokens = parsePath(expr);
  if (!tokens.length) return false;
  let cur = root;
  for (let i = 0; i < tokens.length - 1; i += 1) {
    if (cur === null || cur === undefined || typeof cur !== 'object') return false;
    cur = cur[tokens[i]];
  }
  if (cur === null || cur === undefined || typeof cur !== 'object') return false;
  const last = tokens[tokens.length - 1];
  if (Array.isArray(cur) && typeof last === 'number') {
    if (last < 0 || last >= cur.length) return false;
    cur.splice(last, 1);
    return true;
  }
  if (!(last in cur)) return false;
  delete cur[last];
  return true;
}

const PLACEHOLDER = /\{([A-Za-z_][A-Za-z0-9_.]*)\}/g;

// 字符串中的 {name} 用 vars 替换；整串恰为 {name} 时保留原值类型（数字/布尔/对象）
export function interpolate(value, vars) {
  if (typeof value === 'string') {
    const whole = /^\{([A-Za-z_][A-Za-z0-9_.]*)\}$/.exec(value);
    if (whole) {
      if (!Object.prototype.hasOwnProperty.call(vars, whole[1])) {
        throw new Error(`unresolved placeholder {${whole[1]}}`);
      }
      return vars[whole[1]];
    }
    return value.replace(PLACEHOLDER, (m, key) => {
      if (!Object.prototype.hasOwnProperty.call(vars, key)) {
        throw new Error(`unresolved placeholder {${key}} in ${JSON.stringify(value)}`);
      }
      return String(vars[key]);
    });
  }
  if (Array.isArray(value)) return value.map((v) => interpolate(v, vars));
  if (value !== null && typeof value === 'object') {
    const out = {};
    for (const [k, v] of Object.entries(value)) out[k] = interpolate(v, vars);
    return out;
  }
  return value;
}

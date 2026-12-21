// Shared strict JSON / UTF-8 helpers for P2 design-source gates (zero dependencies).
import { readFileSync } from 'node:fs';
import { createHash } from 'node:crypto';

export function readUtf8File(path) {
  const bytes = readFileSync(path);
  const hadBom = bytes.length >= 3 && bytes[0] === 0xEF && bytes[1] === 0xBB && bytes[2] === 0xBF;
  const body = hadBom ? bytes.subarray(3) : bytes;
  let text;
  try {
    text = new TextDecoder('utf-8', { fatal: true }).decode(body);
  } catch {
    const error = new Error('invalid UTF-8 byte sequence');
    error.code = 'invalid_utf8';
    throw error;
  }
  return { text, bytes, hadBom };
}

export function sha256Hex(value) {
  const buf = Buffer.isBuffer(value) ? value : Buffer.from(String(value), 'utf8');
  return createHash('sha256').update(buf).digest('hex').toUpperCase();
}

// Recursive-descent JSON parser that records duplicate object keys (JSON.parse keeps only the last).
export function parseJsonStrict(text) {
  let i = 0;
  const duplicates = [];
  const fail = (msg) => {
    const error = new Error(`${msg} at offset ${i}`);
    error.code = 'json_parse_error';
    throw error;
  };
  const skipWs = () => {
    while (i < text.length && (text[i] === ' ' || text[i] === '\t' || text[i] === '\r' || text[i] === '\n')) i += 1;
  };
  const parseString = () => {
    if (text[i] !== '"') fail('expected string');
    i += 1;
    let out = '';
    while (i < text.length) {
      const c = text[i];
      i += 1;
      if (c === '"') return out;
      if (c === '\\') {
        const e = text[i];
        i += 1;
        if (e === undefined) fail('unterminated escape');
        if (e === '"') out += '"';
        else if (e === '\\') out += '\\';
        else if (e === '/') out += '/';
        else if (e === 'b') out += '\b';
        else if (e === 'f') out += '\f';
        else if (e === 'n') out += '\n';
        else if (e === 'r') out += '\r';
        else if (e === 't') out += '\t';
        else if (e === 'u') {
          const hex = text.slice(i, i + 4);
          if (!/^[0-9a-fA-F]{4}$/.test(hex)) fail('bad unicode escape');
          out += String.fromCharCode(parseInt(hex, 16));
          i += 4;
        } else {
          fail(`bad escape \\${e}`);
        }
      } else {
        if (c.charCodeAt(0) < 0x20) fail('raw control char in string');
        out += c;
      }
    }
    return fail('unterminated string');
  };
  const parseValue = (path) => {
    skipWs();
    const c = text[i];
    if (c === '{') {
      i += 1;
      const obj = {};
      const seen = new Set();
      skipWs();
      if (text[i] === '}') {
        i += 1;
        return obj;
      }
      for (;;) {
        skipWs();
        if (text[i] !== '"') fail('expected object key');
        const key = parseString();
        if (seen.has(key)) duplicates.push(path ? `${path}.${key}` : key);
        seen.add(key);
        skipWs();
        if (text[i] !== ':') fail('expected colon');
        i += 1;
        const value = parseValue(path ? `${path}.${key}` : key);
        Object.defineProperty(obj, key, { value, enumerable: true, writable: true, configurable: true });
        skipWs();
        if (text[i] === ',') {
          i += 1;
          continue;
        }
        if (text[i] === '}') {
          i += 1;
          break;
        }
        fail('expected comma or closing brace');
      }
      return obj;
    }
    if (c === '[') {
      i += 1;
      const arr = [];
      skipWs();
      if (text[i] === ']') {
        i += 1;
        return arr;
      }
      for (;;) {
        arr.push(parseValue(`${path}[${arr.length}]`));
        skipWs();
        if (text[i] === ',') {
          i += 1;
          continue;
        }
        if (text[i] === ']') {
          i += 1;
          break;
        }
        fail('expected comma or closing bracket');
      }
      return arr;
    }
    if (c === '"') return parseString();
    if (text.startsWith('true', i)) {
      i += 4;
      return true;
    }
    if (text.startsWith('false', i)) {
      i += 5;
      return false;
    }
    if (text.startsWith('null', i)) {
      i += 4;
      return null;
    }
    const m = /^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?/.exec(text.slice(i));
    if (m) {
      i += m[0].length;
      return Number(m[0]);
    }
    return fail('unexpected token');
  };
  const value = parseValue('');
  skipWs();
  if (i < text.length) fail('trailing data');
  return { value, duplicates };
}

// Parse a JSON file and return { value, duplicates, hadBom, bytes, text }; throws on invalid UTF-8/JSON.
export function readJsonFileStrict(path) {
  const { text, bytes, hadBom } = readUtf8File(path);
  const { value, duplicates } = parseJsonStrict(text);
  return { value, duplicates, hadBom, bytes, text };
}

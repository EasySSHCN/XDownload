#!/usr/bin/env node
// XDownload Mobile P2 i18n source lint + Android strings parity gate (zero dependencies).
// Source: mobile/design/locales/{zh-CN,zh-TW,en,ko}.json
// Derived landing under parity check: mobile/android/app/src/main/res/values*/strings.xml
// Usage: node mobile/tools/i18n-lint.mjs [--design-dir <dir>] [--res-dir <dir>] [--json-out <file>]
//        node mobile/tools/i18n-lint.mjs --self-test
//        node mobile/tools/i18n-lint.mjs --export-from-android (bootstrap source from current Android strings)
// Exit codes: 0 = OK, 1 = lint/parity failure, 2 = bad arguments.

import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import { readJsonFileStrict, readUtf8File } from './lib/strict-json.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const mobileDir = resolve(here, '..');
const LOCALES = [
  { id: 'zh-CN', file: 'zh-CN.json', resDir: 'values' },
  { id: 'zh-TW', file: 'zh-TW.json', resDir: 'values-zh-rTW' },
  { id: 'en', file: 'en.json', resDir: 'values-en' },
  { id: 'ko', file: 'ko.json', resDir: 'values-ko' }
];
const BASE_LOCALE = 'zh-CN';
const VALUE_MAX_CHARS = 240;
const LABEL_MAX_CHARS = 16;
const LABEL_KEYS = new Set([
  'nav_tasks', 'nav_mine', 'task_new_download', 'task_add', 'task_cancel', 'task_pause', 'task_resume',
  'task_remove', 'm_card_retry', 'm_new_cancel', 'm_new_add', 'm_new_storage_private', 'm_new_storage_public',
  'm_detail_back', 'settings_apply', 'settings_decrease', 'settings_increase', 'settings_engine_retry',
  'tasks_retry', 'notif_action_pause_all', 'notif_action_resume', 'notif_action_open_app', 'notif_rationale_allow',
  'notif_rationale_later', 'tasks_engine_degraded_action', 'settings_notif_enable', 'settings_notif_open'
]);
const PH_RE = /%(\d+\$)?([sd])/g;

const DEFAULTS = {
  designDir: join(mobileDir, 'design', 'locales'),
  resDir: join(mobileDir, 'android', 'app', 'src', 'main', 'res')
};

function displayPath(path) {
  const rel = relative(process.cwd(), path).split(sep).join('/');
  return rel || '.';
}

function parseArgs(argv) {
  const opts = { ...DEFAULTS, selfTest: false, exportFromAndroid: false, jsonOut: null, help: false };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--self-test') opts.selfTest = true;
    else if (arg === '--export-from-android') opts.exportFromAndroid = true;
    else if (arg === '--help' || arg === '-h') opts.help = true;
    else if (arg === '--design-dir' || arg === '--res-dir' || arg === '--json-out') {
      const value = argv[i + 1];
      if (!value || value.startsWith('--')) throw new Error(`${arg} requires a value`);
      if (arg === '--design-dir') opts.designDir = resolve(process.cwd(), value);
      if (arg === '--res-dir') opts.resDir = resolve(process.cwd(), value);
      if (arg === '--json-out') opts.jsonOut = resolve(process.cwd(), value);
      i += 1;
    } else {
      throw new Error(`unknown argument: ${arg}`);
    }
  }
  return opts;
}

function decodeXmlEntities(text) {
  return text
    .replace(/&#x([0-9A-Fa-f]+);/g, (_, hex) => String.fromCodePoint(parseInt(hex, 16)))
    .replace(/&#(\d+);/g, (_, dec) => String.fromCodePoint(Number(dec)))
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&apos;/g, "'")
    .replace(/&amp;/g, '&');
}

function decodeAndroidString(raw) {
  const xmlDecoded = decodeXmlEntities(raw);
  return xmlDecoded.replace(/\\(u[0-9a-fA-F]{4}|.)/g, (_, esc) => {
    if (esc[0] === 'u' && esc.length === 5) return String.fromCharCode(parseInt(esc.slice(1), 16));
    if (esc === 'n') return '\n';
    if (esc === 't') return '\t';
    if (esc === 'r') return '\r';
    return esc;
  });
}

function parseAndroidXml(filePath, locale, errors) {
  const file = readUtf8File(filePath);
  if (file.hadBom) errors.push(`android_bom_present locale=${locale}`);
  const text = file.text.replace(/<!--[\s\S]*?-->/g, '');
  const map = new Map();
  const duplicates = [];
  const re = /<string\b([^>]*)>([\s\S]*?)<\/string>/g;
  let m;
  while ((m = re.exec(text))) {
    const nameMatch = /\bname\s*=\s*"([^"]+)"/.exec(m[1]);
    if (!nameMatch) {
      errors.push(`android_string_name_missing locale=${locale}`);
      continue;
    }
    const key = nameMatch[1];
    if (map.has(key)) duplicates.push(key);
    map.set(key, decodeAndroidString(m[2]));
  }
  for (const d of duplicates) errors.push(`android_duplicate_key locale=${locale} key=${d}`);
  return map;
}

function loadLocaleSource(filePath, locale, errors) {
  let file;
  try {
    file = readJsonFileStrict(filePath);
  } catch (error) {
    const code = error.code === 'json_parse_error'
      ? 'source_parse_error'
      : error.code === 'invalid_utf8' ? 'source_invalid_utf8' : 'source_read_error';
    errors.push(`${code} locale=${locale} detail=${String(error.message).replace(/\s+/g, '_').slice(0, 120)}`);
    return null;
  }
  if (file.hadBom) errors.push(`source_bom_present locale=${locale}`);
  for (const d of file.duplicates) errors.push(`duplicate_key locale=${locale} key=${d}`);
  const doc = file.value;
  if (!doc || typeof doc !== 'object' || Array.isArray(doc)) {
    errors.push(`source_not_object locale=${locale}`);
    return null;
  }
  if (doc.schemaVersion !== 1) errors.push(`source_schema_version_invalid locale=${locale}`);
  if (doc.locale !== locale) errors.push(`source_locale_field_mismatch locale=${locale} actual=${JSON.stringify(doc.locale)}`);
  if (!doc.messages || typeof doc.messages !== 'object' || Array.isArray(doc.messages)) {
    errors.push(`source_messages_invalid locale=${locale}`);
    return null;
  }
  const map = new Map();
  for (const [key, value] of Object.entries(doc.messages)) {
    if (typeof value !== 'string') {
      errors.push(`non_string_value locale=${locale} key=${key}`);
      continue;
    }
    map.set(key, value);
  }
  return map;
}

function placeholderSignature(value) {
  return [...value.matchAll(PH_RE)].map((m) => m[0]).sort().join(',');
}

function validateValue(locale, key, value, errors) {
  if (!/^[A-Za-z][A-Za-z0-9_]*$/.test(key)) errors.push(`bad_key_name locale=${locale} key=${key}`);
  if (value.trim() === '') errors.push(`empty_value locale=${locale} key=${key}`);
  if (value.includes('\uFFFD')) errors.push(`encoding_replacement_char locale=${locale} key=${key}`);
  if (/[\u0000-\u0008\u000B\u000C\u000E-\u001F\u007F]/.test(value)) errors.push(`encoding_control_char locale=${locale} key=${key}`);
  const length = [...value].length;
  if (length > VALUE_MAX_CHARS) errors.push(`value_too_long locale=${locale} key=${key} len=${length} max=${VALUE_MAX_CHARS}`);
  if (LABEL_KEYS.has(key) && length > LABEL_MAX_CHARS) errors.push(`label_too_long locale=${locale} key=${key} len=${length} max=${LABEL_MAX_CHARS}`);

  const matches = [...value.matchAll(PH_RE)];
  const leftover = value.replace(PH_RE, '').replace(/%%/g, '');
  if (leftover.includes('%')) errors.push(`malformed_placeholder locale=${locale} key=${key}`);
  const positional = matches.filter((m) => m[1]);
  const nonPositional = matches.filter((m) => !m[1]);
  if (positional.length > 0 && nonPositional.length > 0) {
    errors.push(`mixed_positional_placeholders locale=${locale} key=${key}`);
  }
  if (positional.length > 0) {
    const indices = [...new Set(positional.map((m) => Number(m[1].slice(0, -1))))].sort((a, b) => a - b);
    if (indices.some((x, i) => x !== i + 1)) {
      errors.push(`placeholder_index_gap locale=${locale} key=${key} indices=${indices.join(',')}`);
    }
    const types = new Map();
    for (const m of matches) {
      if (!m[1]) continue;
      const idx = m[1].slice(0, -1);
      const type = m[2];
      if (types.has(idx) && types.get(idx) !== type) {
        errors.push(`placeholder_type_conflict locale=${locale} key=${key} index=${idx}`);
      }
      types.set(idx, type);
    }
  }
}

export function runLint(options) {
  const errors = [];
  const sourceMaps = {};
  const androidMaps = {};
  for (const loc of LOCALES) {
    const path = join(options.designDir, loc.file);
    if (!existsSync(path)) {
      errors.push(`source_missing locale=${loc.id} file=${loc.file}`);
      sourceMaps[loc.id] = null;
      continue;
    }
    sourceMaps[loc.id] = loadLocaleSource(path, loc.id, errors);
  }
  for (const loc of LOCALES) {
    const path = join(options.resDir, loc.resDir, 'strings.xml');
    if (!existsSync(path)) {
      errors.push(`android_missing_file locale=${loc.id} file=${loc.resDir}/strings.xml`);
      androidMaps[loc.id] = null;
      continue;
    }
    try {
      androidMaps[loc.id] = parseAndroidXml(path, loc.id, errors);
    } catch (error) {
      const code = error.code === 'invalid_utf8' ? 'android_invalid_utf8' : 'android_parse_error';
      errors.push(`${code} locale=${loc.id} detail=${String(error.message).replace(/\s+/g, '_').slice(0, 120)}`);
      androidMaps[loc.id] = null;
    }
  }

  let maxLength = 0;
  let valueCount = 0;
  for (const loc of LOCALES) {
    const map = sourceMaps[loc.id];
    if (!map) continue;
    valueCount += map.size;
    for (const [key, value] of map) {
      if ([...value].length > maxLength) maxLength = [...value].length;
      validateValue(loc.id, key, value, errors);
    }
  }

  const base = sourceMaps[BASE_LOCALE];
  let placeholderKeys = 0;
  if (base) {
    for (const [key, value] of base) {
      if (placeholderSignature(value) !== '') placeholderKeys += 1;
    }
    for (const loc of LOCALES) {
      if (loc.id === BASE_LOCALE) continue;
      const map = sourceMaps[loc.id];
      if (!map) continue;
      for (const key of base.keys()) {
        if (!map.has(key)) errors.push(`missing_key locale=${loc.id} key=${key}`);
      }
      for (const key of map.keys()) {
        if (!base.has(key)) errors.push(`extra_key locale=${loc.id} key=${key}`);
      }
      for (const [key, value] of map) {
        if (!base.has(key)) continue;
        const expected = placeholderSignature(base.get(key));
        const actual = placeholderSignature(value);
        if (expected !== actual) {
          errors.push(`placeholder_mismatch locale=${loc.id} key=${key} base=[${expected}] actual=[${actual}]`);
        }
      }
    }
  }

  for (const loc of LOCALES) {
    const src = sourceMaps[loc.id];
    const android = androidMaps[loc.id];
    if (!src || !android) continue;
    for (const key of src.keys()) {
      if (!android.has(key)) errors.push(`android_missing_key locale=${loc.id} key=${key}`);
    }
    for (const key of android.keys()) {
      if (!src.has(key)) errors.push(`android_extra_key locale=${loc.id} key=${key}`);
    }
    for (const [key, value] of src) {
      if (android.has(key) && android.get(key) !== value) {
        errors.push(`android_value_mismatch locale=${loc.id} key=${key}`);
      }
    }
  }

  return {
    ok: errors.length === 0,
    errors,
    keys: base ? base.size : 0,
    locales: LOCALES.length,
    values: valueCount,
    placeholderKeys,
    labelKeys: LABEL_KEYS.size,
    maxLength,
    androidParity: LOCALES.every((l) => sourceMaps[l.id] && androidMaps[l.id]) ? 'OK' : 'INCOMPLETE'
  };
}

function escapeAndroidXml(value) {
  return value
    .replace(/\\/g, '\\\\')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '\\"')
    .replace(/'/g, "\\'")
    .replace(/\n/g, '\\n');
}

function exportFromAndroid(options) {
  const errors = [];
  const maps = {};
  for (const loc of LOCALES) {
    const xmlPath = join(options.resDir, loc.resDir, 'strings.xml');
    if (!existsSync(xmlPath)) {
      console.error(`I18N-EXPORT FAIL missing ${loc.resDir}/strings.xml`);
      return false;
    }
    try {
      maps[loc.id] = parseAndroidXml(xmlPath, loc.id, errors);
    } catch (error) {
      console.error(`I18N-EXPORT FAIL ${loc.id} ${error.message}`);
      return false;
    }
  }
  if (errors.length > 0) {
    for (const e of errors) console.error(`I18N-EXPORT-ERROR ${e}`);
    console.error(`I18N-EXPORT FAIL errors=${errors.length}`);
    return false;
  }
  mkdirSync(options.designDir, { recursive: true });
  for (const loc of LOCALES) {
    const doc = {
      schemaVersion: 1,
      locale: loc.id,
      androidResourceDir: loc.resDir,
      source: `android-res:${loc.resDir}/strings.xml`,
      messages: Object.fromEntries(maps[loc.id])
    };
    const path = join(options.designDir, loc.file);
    writeFileSync(path, `${JSON.stringify(doc, null, 2)}\n`);
    console.log(`I18N-EXPORT WROTE ${displayPath(path)} keys=${maps[loc.id].size}`);
  }
  console.log('I18N-EXPORT OK locales=4 (bootstrap from Android strings.xml; design source is canonical after this step)');
  return true;
}

const SELFTEST_BASE = {
  'zh-CN': { app_name: '下载器', task_add: '添加 %1$s', hint: '提示' },
  'zh-TW': { app_name: '下載器', task_add: '新增 %1$s', hint: '提示' },
  en: { app_name: 'Downloader', task_add: 'Add %1$s', hint: 'Hint' },
  ko: { app_name: '다운로더', task_add: '추가 %1$s', hint: '힌트' }
};

function writeI18nFixture(root, mutate = {}) {
  const docs = {};
  for (const loc of LOCALES) {
    docs[loc.id] = {
      schemaVersion: 1,
      locale: loc.id,
      androidResourceDir: loc.resDir,
      source: `android-res:${loc.resDir}/strings.xml`,
      messages: { ...SELFTEST_BASE[loc.id] }
    };
  }
  if (mutate.docs) mutate.docs(docs);
  mkdirSync(join(root, 'design', 'locales'), { recursive: true });
  for (const loc of LOCALES) {
    let jsonText = `${JSON.stringify(docs[loc.id], null, 2)}\n`;
    if (mutate.rawJson && mutate.rawJson[loc.id]) jsonText = mutate.rawJson[loc.id](jsonText);
    const jsonPath = join(root, 'design', 'locales', loc.file);
    if (mutate.rawBytes && mutate.rawBytes[loc.id]) writeFileSync(jsonPath, mutate.rawBytes[loc.id](Buffer.from(jsonText, 'utf8')));
    else writeFileSync(jsonPath, jsonText);

    let xmlMessages = { ...docs[loc.id].messages };
    if (mutate.xml && mutate.xml[loc.id]) xmlMessages = mutate.xml[loc.id](xmlMessages);
    let lines = '<?xml version="1.0" encoding="utf-8"?>\n<resources>\n';
    for (const [key, value] of Object.entries(xmlMessages)) {
      lines += `    <string name="${key}">${escapeAndroidXml(value)}</string>\n`;
    }
    if (mutate.extraXml && mutate.extraXml[loc.id]) lines += `${mutate.extraXml[loc.id]}\n`;
    lines += '</resources>\n';
    const resDir = join(root, 'res', loc.resDir);
    mkdirSync(resDir, { recursive: true });
    writeFileSync(join(resDir, 'strings.xml'), lines);
  }
  return { designDir: join(root, 'design', 'locales'), resDir: join(root, 'res') };
}

function runSelfTest() {
  const cases = [
    { name: 'valid', mutate: {}, expectOk: true },
    {
      name: 'missing-key',
      mutate: { docs: (d) => { delete d.en.messages.task_add; } },
      expect: /missing_key locale=en key=task_add/
    },
    {
      name: 'placeholder-mismatch',
      mutate: { docs: (d) => { d.ko.messages.task_add = '추가 %1$d'; } },
      expect: /placeholder_mismatch locale=ko key=task_add/
    },
    {
      name: 'empty-value',
      mutate: { docs: (d) => { d['zh-TW'].messages.hint = '   '; } },
      expect: /empty_value locale=zh-TW key=hint/
    },
    {
      name: 'duplicate-key',
      mutate: { rawJson: { 'zh-CN': (t) => t.replace('"messages": {', '"messages": {\n      "hint": "重复",') } },
      expect: /duplicate_key locale=zh-CN key=messages\.hint/
    },
    {
      name: 'invalid-utf8',
      mutate: { rawBytes: { en: (b) => { const copy = Buffer.from(b); copy[5] = 0xFF; return copy; } } },
      expect: /source_invalid_utf8 locale=en/
    },
    {
      name: 'replacement-char',
      mutate: { docs: (d) => { d['zh-TW'].messages.app_name = '下\uFFFD器'; } },
      expect: /encoding_replacement_char locale=zh-TW key=app_name/
    },
    {
      name: 'value-too-long',
      mutate: { docs: (d) => { d.en.messages.hint = 'x'.repeat(VALUE_MAX_CHARS + 1); } },
      expect: /value_too_long locale=en key=hint/
    },
    {
      name: 'label-too-long',
      mutate: { docs: (d) => { d.ko.messages.task_add = `${'가'.repeat(15)} %1$s`; } },
      expect: /label_too_long locale=ko key=task_add/
    },
    {
      name: 'android-value-mismatch',
      mutate: { xml: { en: (m) => { m.app_name = 'DownloaderX'; return m; } } },
      expect: /android_value_mismatch locale=en key=app_name/
    },
    {
      name: 'android-duplicate-key',
      mutate: { extraXml: { 'zh-CN': '    <string name="hint">x</string>' } },
      expect: /android_duplicate_key locale=zh-CN key=hint/
    },
    {
      name: 'malformed-placeholder',
      mutate: { docs: (d) => { d['zh-CN'].messages.hint = '100% 提示'; } },
      expect: /malformed_placeholder locale=zh-CN key=hint/
    },
    {
      name: 'mixed-positional',
      mutate: { docs: (d) => { d['zh-CN'].messages.hint = '%1$s %s'; } },
      expect: /mixed_positional_placeholders locale=zh-CN key=hint/
    }
  ];
  let pass = 0;
  const failures = [];
  for (const testCase of cases) {
    const root = mkdtempSync(join(tmpdir(), 'xd-i18n-lint-selftest-'));
    try {
      const paths = writeI18nFixture(root, testCase.mutate);
      const result = runLint(paths);
      const matched = testCase.expectOk
        ? result.ok
        : !result.ok && result.errors.some((e) => testCase.expect.test(e));
      if (matched) pass += 1;
      else failures.push(`${testCase.name}: ${result.errors.join('; ') || 'ok=true'}`);
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  }
  for (const f of failures) console.error(`[F] ${f}`);
  console.log(`I18N-LINT-SELFTEST ${failures.length === 0 ? 'PASS' : 'FAIL'} checks=${pass} failures=${failures.length} total=${cases.length}`);
  return failures.length === 0;
}

function emitResult(result, opts) {
  if (opts.jsonOut) {
    mkdirSync(dirname(opts.jsonOut), { recursive: true });
    const report = {
      gate: 'i18n-lint',
      ok: result.ok,
      designDir: displayPath(opts.designDir),
      resDir: displayPath(opts.resDir),
      locales: result.locales,
      keys: result.keys,
      values: result.values,
      placeholderKeys: result.placeholderKeys,
      labelKeys: result.labelKeys,
      maxLength: result.maxLength,
      androidParity: result.androidParity,
      errors: result.errors
    };
    writeFileSync(opts.jsonOut, `${JSON.stringify(report, null, 2)}\n`);
  }
  if (!result.ok) {
    for (const e of result.errors) console.log(`I18N-LINT-ERROR ${e}`);
    console.log(`I18N-LINT FAIL errors=${result.errors.length}`);
    return 1;
  }
  console.log(`I18N-LINT PASS locales=${result.locales} keys=${result.keys} placeholderKeys=${result.placeholderKeys} labelKeys=${result.labelKeys} androidParity=${result.androidParity}(4/4) maxLength=${result.maxLength}`);
  return 0;
}

function main() {
  let opts;
  try {
    opts = parseArgs(process.argv.slice(2));
  } catch (error) {
    console.error(`I18N-LINT FAIL ${error.message}`);
    process.exit(2);
  }
  if (opts.help) {
    console.log('usage: node mobile/tools/i18n-lint.mjs [--design-dir <dir>] [--res-dir <dir>] [--json-out <file>] [--export-from-android] [--self-test]');
    process.exit(0);
  }
  if (opts.selfTest) process.exit(runSelfTest() ? 0 : 1);
  if (opts.exportFromAndroid) {
    if (!exportFromAndroid(opts)) process.exit(1);
    const result = runLint(opts);
    process.exit(emitResult(result, opts));
  }
  const result = runLint(opts);
  process.exit(emitResult(result, opts));
}

main();

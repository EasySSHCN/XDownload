#!/usr/bin/env node
// XDownload Mobile P2 design-token gate (zero dependencies).
// Source: mobile/design/tokens.json. Derived landing under parity check: Android Compose XdTheme.kt + colors.xml.
// Usage: node mobile/tools/design-tokens-check.mjs [--tokens <file>] [--theme <file>] [--res-dir <dir>] [--json-out <file>]
//        node mobile/tools/design-tokens-check.mjs --self-test
// Exit codes: 0 = OK, 1 = mismatch/invalid, 2 = bad arguments.

import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import { readJsonFileStrict, readUtf8File } from './lib/strict-json.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const mobileDir = resolve(here, '..');
const DEFAULTS = {
  tokens: join(mobileDir, 'design', 'tokens.json'),
  theme: join(mobileDir, 'android', 'app', 'src', 'main', 'java', 'cn', 'xdownload', 'mobile', 'core', 'design', 'XdTheme.kt'),
  resDir: join(mobileDir, 'android', 'app', 'src', 'main', 'res')
};

function displayPath(path) {
  const rel = relative(process.cwd(), path).split(sep).join('/');
  return rel || '.';
}

function parseArgs(argv) {
  const opts = { ...DEFAULTS, selfTest: false, jsonOut: null, help: false };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--self-test') opts.selfTest = true;
    else if (arg === '--help' || arg === '-h') opts.help = true;
    else if (arg === '--tokens' || arg === '--theme' || arg === '--res-dir' || arg === '--json-out') {
      const value = argv[i + 1];
      if (!value || value.startsWith('--')) throw new Error(`${arg} requires a value`);
      if (arg === '--tokens') opts.tokens = resolve(process.cwd(), value);
      if (arg === '--theme') opts.theme = resolve(process.cwd(), value);
      if (arg === '--res-dir') opts.resDir = resolve(process.cwd(), value);
      if (arg === '--json-out') opts.jsonOut = resolve(process.cwd(), value);
      i += 1;
    } else {
      throw new Error(`unknown argument: ${arg}`);
    }
  }
  return opts;
}

function normColor(value) {
  if (typeof value !== 'string' || !/^#[0-9A-Fa-f]{8}$/.test(value)) return null;
  return value.toUpperCase();
}

function colorMap(section, errors) {
  const map = new Map();
  if (!section || typeof section !== 'object' || Array.isArray(section)) {
    errors.push('tokens_color_section_invalid');
    return map;
  }
  for (const [key, raw] of Object.entries(section)) {
    const color = normColor(raw);
    if (!color) {
      errors.push(`bad_color_format key=${key} value=${JSON.stringify(raw)}`);
      continue;
    }
    map.set(key, color);
  }
  return map;
}

function numberMap(section, label, errors) {
  const map = new Map();
  if (!section || typeof section !== 'object' || Array.isArray(section)) {
    errors.push(`tokens_${label}_section_invalid`);
    return map;
  }
  for (const [key, value] of Object.entries(section)) {
    if (key === 'unit') continue;
    if (typeof value !== 'number' || !Number.isFinite(value)) {
      errors.push(`bad_number key=${label}.${key} value=${JSON.stringify(value)}`);
      continue;
    }
    map.set(key, value);
  }
  return map;
}

function compareMap(label, tokenMap, themeMap, errors) {
  for (const [key, value] of tokenMap) {
    if (!themeMap.has(key)) errors.push(`${label}_missing_in_theme key=${key}`);
    else if (themeMap.get(key) !== value) errors.push(`${label}_mismatch key=${key} tokens=${value} theme=${themeMap.get(key)}`);
  }
  for (const key of themeMap.keys()) {
    if (!tokenMap.has(key)) errors.push(`${label}_extra_in_theme key=${key} theme=${themeMap.get(key)}`);
  }
}

function parseTheme(themeText, errors) {
  const palette = new Map();
  for (const m of themeText.matchAll(/val\s+([A-Za-z][A-Za-z0-9_]*)\s*=\s*Color\(\s*0x([0-9A-Fa-f]{8})\s*\)/g)) {
    if (palette.has(m[1])) errors.push(`theme_duplicate_palette key=${m[1]}`);
    palette.set(m[1], `#${m[2].toUpperCase()}`);
  }
  if (palette.size === 0) errors.push('theme_block_missing XdPalette');

  const semantic = (blockName) => {
    const map = new Map();
    const m = new RegExp(`val\\s+${blockName}\\s*=\\s*XdColors\\(([\\s\\S]*?)\\n\\)`).exec(themeText);
    if (!m) {
      errors.push(`theme_block_missing ${blockName}`);
      return map;
    }
    for (const line of m[1].matchAll(/([A-Za-z][A-Za-z0-9_]*)\s*=\s*XdPalette\.([A-Za-z][A-Za-z0-9_]*)/g)) {
      const ref = palette.get(line[2]);
      map.set(line[1], ref || `MISSING_REF:${line[2]}`);
    }
    return map;
  };
  const light = semantic('LightXdColors');
  const dark = semantic('DarkXdColors');

  const spacing = new Map();
  const spacingBlock = /object\s+XdSpacing\s*\{([\s\S]*?)\n\}/.exec(themeText);
  if (!spacingBlock) errors.push('theme_block_missing XdSpacing');
  else for (const m of spacingBlock[1].matchAll(/val\s+([A-Za-z][A-Za-z0-9_]*)\s*=\s*(\d+)\.dp/g)) spacing.set(m[1], Number(m[2]));

  const radius = new Map();
  const radiusBlock = /object\s+XdRadius\s*\{([\s\S]*?)\n\}/.exec(themeText);
  if (!radiusBlock) errors.push('theme_block_missing XdRadius');
  else for (const m of radiusBlock[1].matchAll(/val\s+([A-Za-z][A-Za-z0-9_]*)\s*=\s*(\d+)(?:\.dp)?/g)) radius.set(m[1], Number(m[2]));

  const shapes = new Map();
  const shapesBlock = /private\s+val\s+XdShapes\s*=\s*Shapes\(([\s\S]*?)\n\)/.exec(themeText);
  if (!shapesBlock) errors.push('theme_block_missing XdShapes');
  else for (const m of shapesBlock[1].matchAll(/([A-Za-z][A-Za-z0-9_]*)\s*=\s*RoundedCornerShape\(\s*(\d+)\.dp\s*\)/g)) shapes.set(m[1], Number(m[2]));

  const touchMatch = /val\s+XdMinTouchTarget\s*=\s*(\d+)\.dp/.exec(themeText);
  const touchTarget = touchMatch ? Number(touchMatch[1]) : null;
  if (touchTarget === null) errors.push('theme_block_missing XdMinTouchTarget');

  const typography = new Map();
  const typographyBlock = /private\s+val\s+XdTypography\s*=\s*Typography\(([\s\S]*?)\n\)/.exec(themeText);
  if (!typographyBlock) errors.push('theme_block_missing XdTypography');
  else {
    for (const m of typographyBlock[1].matchAll(/([A-Za-z][A-Za-z0-9_]*)\s*=\s*TextStyle\(fontWeight\s*=\s*FontWeight\.(\w+)\s*,\s*fontSize\s*=\s*(\d+)\.sp\s*,\s*lineHeight\s*=\s*(\d+)\.sp\s*\)/g)) {
      typography.set(m[1], `${m[2]}/${m[3]}/${m[4]}`);
    }
  }

  const numericMatch = /val\s+XdNumericTextStyle\s*=\s*TextStyle\(\s*fontFeatureSettings\s*=\s*"([^"]+)"\s*\)/.exec(themeText);
  const numericFeature = numericMatch ? numericMatch[1] : null;
  if (numericFeature === null) errors.push('theme_block_missing XdNumericTextStyle');

  return { palette, light, dark, spacing, radius, shapes, touchTarget, typography, numericFeature };
}

function readWindowBackground(resDir, folder) {
  const path = join(resDir, folder, 'colors.xml');
  if (!existsSync(path)) return null;
  const text = readFileSync(path, 'utf8');
  const m = /<color\s+name="xd_window_background"\s*>\s*#([0-9A-Fa-f]{6,8})\s*<\/color>/.exec(text);
  if (!m) return null;
  const hex = m[1].length === 6 ? `FF${m[1]}` : m[1];
  return `#${hex.toUpperCase()}`;
}

export function runCheck(options) {
  const errors = [];
  let tokens;
  try {
    const file = readJsonFileStrict(options.tokens);
    tokens = file.value;
    if (file.hadBom) errors.push('tokens_bom_present');
    for (const key of file.duplicates) errors.push(`duplicate_key key=${key}`);
  } catch (error) {
    errors.push(`tokens_parse_error detail=${String(error.message).replace(/\s+/g, '_')}`);
    return { ok: false, errors };
  }
  if (!tokens || typeof tokens !== 'object' || tokens.schemaVersion !== 1) errors.push('tokens_schema_version_invalid');

  let themeText;
  try {
    const file = readUtf8File(options.theme);
    themeText = file.text;
  } catch (error) {
    errors.push(`theme_read_error detail=${String(error.message).replace(/\s+/g, '_')}`);
    return { ok: false, errors };
  }
  const theme = parseTheme(themeText, errors);

  const color = tokens.color || {};
  const tokenPalette = colorMap(color.palette, errors);
  const tokenLight = colorMap(color.light, errors);
  const tokenDark = colorMap(color.dark, errors);
  compareMap('color_palette', tokenPalette, theme.palette, errors);
  compareMap('color_semantic_light', tokenLight, theme.light, errors);
  compareMap('color_semantic_dark', tokenDark, theme.dark, errors);

  const tokenSpacing = numberMap(tokens.spacing, 'spacing', errors);
  const tokenRadius = numberMap(tokens.radius, 'radius', errors);
  const tokenShapes = numberMap(tokens.shapes, 'shapes', errors);
  compareMap('spacing', tokenSpacing, theme.spacing, errors);
  compareMap('radius', tokenRadius, theme.radius, errors);
  compareMap('shapes', tokenShapes, theme.shapes, errors);

  const tokenTouch = tokens.touchTarget && typeof tokens.touchTarget === 'object' ? tokens.touchTarget.minDp : undefined;
  if (typeof tokenTouch !== 'number') errors.push('tokens_touch_target_invalid');
  else if (theme.touchTarget !== null && theme.touchTarget !== tokenTouch) errors.push(`touch_target_mismatch tokens=${tokenTouch} theme=${theme.touchTarget}`);

  const typography = tokens.typography || {};
  const tokenStyles = new Map();
  if (!typography.styles || typeof typography.styles !== 'object') {
    errors.push('tokens_typography_styles_invalid');
  } else {
    for (const [name, style] of Object.entries(typography.styles)) {
      if (!style || typeof style !== 'object') {
        errors.push(`bad_typography_style name=${name}`);
        continue;
      }
      tokenStyles.set(name, `${style.fontWeight}/${style.fontSize}/${style.lineHeight}`);
    }
  }
  compareMap('typography', tokenStyles, theme.typography, errors);
  const themeMinFont = theme.typography.size > 0
    ? Math.min(...[...theme.typography.values()].map((v) => Number(v.split('/')[1])))
    : null;
  if (themeMinFont !== null && typography.minFontSizeSp !== themeMinFont) {
    errors.push(`typography_min_font_mismatch tokens=${typography.minFontSizeSp} theme=${themeMinFont}`);
  }
  if (theme.numericFeature !== null && typography.numericFeature !== theme.numericFeature) {
    errors.push(`typography_numeric_feature_mismatch tokens=${typography.numericFeature} theme=${theme.numericFeature}`);
  }

  const lightWindow = readWindowBackground(options.resDir, 'values');
  const darkWindow = readWindowBackground(options.resDir, 'values-night');
  const expectedLight = tokenLight.get('background');
  const expectedDark = tokenDark.get('background');
  if (lightWindow === null) errors.push('window_background_missing values/colors.xml');
  else if (expectedLight && lightWindow !== expectedLight) errors.push(`window_background_mismatch theme=light res=${lightWindow} tokens=${expectedLight}`);
  if (darkWindow === null) errors.push('window_background_missing values-night/colors.xml');
  else if (expectedDark && darkWindow !== expectedDark) errors.push(`window_background_mismatch theme=dark res=${darkWindow} tokens=${expectedDark}`);

  return {
    ok: errors.length === 0,
    errors,
    counts: {
      palette: tokenPalette.size,
      light: tokenLight.size,
      dark: tokenDark.size,
      spacing: tokenSpacing.size,
      radius: tokenRadius.size,
      shapes: tokenShapes.size,
      typography: tokenStyles.size
    }
  };
}

const FIXTURE_THEME = `package fixture

object XdPalette {
    val Primary = Color(0xFF8B5CF6)
    val OnPrimary = Color(0xFFFFFFFF)
    val BackgroundLight = Color(0xFFF6F7F9)
    val BackgroundDark = Color(0xFF0F1115)
}

val LightXdColors = XdColors(
    primary = XdPalette.Primary,
    onPrimary = XdPalette.OnPrimary,
    background = XdPalette.BackgroundLight,
    isDark = false,
)

val DarkXdColors = XdColors(
    primary = XdPalette.Primary,
    onPrimary = XdPalette.OnPrimary,
    background = XdPalette.BackgroundDark,
    isDark = true,
)

object XdSpacing {
    val xs = 4.dp
}

object XdRadius {
    val sm = 8.dp
    val pill = 50
}

val XdMinTouchTarget = 48.dp

private val XdShapes = Shapes(
    extraSmall = RoundedCornerShape(8.dp),
)

private val XdTypography = Typography(
    bodySmall = TextStyle(fontWeight = FontWeight.Normal, fontSize = 12.sp, lineHeight = 16.sp),
)

val XdNumericTextStyle = TextStyle(fontFeatureSettings = "tnum")
`;

function fixtureTokens() {
  return {
    schemaVersion: 1,
    color: {
      palette: {
        Primary: '#FF8B5CF6',
        OnPrimary: '#FFFFFFFF',
        BackgroundLight: '#FFF6F7F9',
        BackgroundDark: '#FF0F1115'
      },
      light: {
        primary: '#FF8B5CF6',
        onPrimary: '#FFFFFFFF',
        background: '#FFF6F7F9'
      },
      dark: {
        primary: '#FF8B5CF6',
        onPrimary: '#FFFFFFFF',
        background: '#FF0F1115'
      }
    },
    spacing: { unit: 'dp', xs: 4 },
    radius: { unit: 'dp', sm: 8, pill: 50 },
    shapes: { unit: 'dp', extraSmall: 8 },
    touchTarget: { unit: 'dp', minDp: 48 },
    typography: {
      minFontSizeSp: 12,
      numericFeature: 'tnum',
      styles: { bodySmall: { fontWeight: 'Normal', fontSize: 12, lineHeight: 16 } }
    }
  };
}

function writeFixture(root, mutate = {}) {
  mkdirSync(join(root, 'design'), { recursive: true });
  mkdirSync(join(root, 'theme'), { recursive: true });
  mkdirSync(join(root, 'res', 'values'), { recursive: true });
  mkdirSync(join(root, 'res', 'values-night'), { recursive: true });
  const tokens = fixtureTokens();
  if (mutate.tokens) mutate.tokens(tokens);
  let tokensText = `${JSON.stringify(tokens, null, 2)}\n`;
  if (mutate.tokensText) tokensText = mutate.tokensText(tokensText);
  const themeText = mutate.themeText ? mutate.themeText(FIXTURE_THEME) : FIXTURE_THEME;
  const lightXml = mutate.lightXml || '<?xml version="1.0" encoding="utf-8"?>\n<resources>\n    <color name="xd_window_background">#F6F7F9</color>\n</resources>\n';
  const darkXml = '<?xml version="1.0" encoding="utf-8"?>\n<resources>\n    <color name="xd_window_background">#0F1115</color>\n</resources>\n';
  writeFileSync(join(root, 'design', 'tokens.json'), tokensText);
  writeFileSync(join(root, 'theme', 'XdTheme.kt'), themeText);
  writeFileSync(join(root, 'res', 'values', 'colors.xml'), lightXml);
  writeFileSync(join(root, 'res', 'values-night', 'colors.xml'), darkXml);
  return {
    tokens: join(root, 'design', 'tokens.json'),
    theme: join(root, 'theme', 'XdTheme.kt'),
    resDir: join(root, 'res')
  };
}

function runSelfTest() {
  const cases = [
    { name: 'valid', mutate: {}, expectOk: true },
    { name: 'palette-mismatch', mutate: { themeText: (t) => t.replace('Color(0xFF8B5CF6)', 'Color(0xFF8B5CF7)') }, expect: /color_palette_mismatch/ },
    { name: 'semantic-mismatch', mutate: { tokens: (t) => { t.color.light.primary = '#FF000000'; } }, expect: /color_semantic_light_mismatch/ },
    { name: 'spacing-mismatch', mutate: { tokens: (t) => { t.spacing.xs = 5; } }, expect: /spacing_mismatch/ },
    { name: 'radius-mismatch', mutate: { tokens: (t) => { t.radius.sm = 9; } }, expect: /radius_mismatch/ },
    { name: 'shapes-mismatch', mutate: { tokens: (t) => { t.shapes.extraSmall = 9; } }, expect: /shapes_mismatch/ },
    { name: 'typography-mismatch', mutate: { tokens: (t) => { t.typography.styles.bodySmall.fontSize = 13; } }, expect: /typography_mismatch/ },
    { name: 'touch-target-mismatch', mutate: { tokens: (t) => { t.touchTarget.minDp = 47; } }, expect: /touch_target_mismatch/ },
    { name: 'window-background-mismatch', mutate: { lightXml: '<?xml version="1.0" encoding="utf-8"?>\n<resources>\n    <color name="xd_window_background">#FFFFFF</color>\n</resources>\n' }, expect: /window_background_mismatch/ },
    { name: 'duplicate-key', mutate: { tokensText: (t) => t.replace('"palette": {', '"palette": {\n      "Primary": "#FF8B5CF6",') }, expect: /duplicate_key/ },
    { name: 'missing-token-in-theme', mutate: { tokens: (t) => { t.color.palette.Extra = '#FF112233'; } }, expect: /color_palette_missing_in_theme/ }
  ];
  let pass = 0;
  const failures = [];
  for (const testCase of cases) {
    const root = mkdtempSync(join(tmpdir(), 'xd-tokens-selftest-'));
    try {
      const paths = writeFixture(root, testCase.mutate);
      const result = runCheck(paths);
      const matched = testCase.expectOk ? result.ok : !result.ok && result.errors.some((e) => testCase.expect.test(e));
      if (matched) pass += 1;
      else failures.push(`${testCase.name}: ${result.errors.join('; ') || 'ok=true'}`);
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  }
  for (const f of failures) console.error(`[F] ${f}`);
  console.log(`TOKENS-SELFTEST ${failures.length === 0 ? 'PASS' : 'FAIL'} checks=${pass} failures=${failures.length} total=${cases.length}`);
  return failures.length === 0;
}

function main() {
  let opts;
  try {
    opts = parseArgs(process.argv.slice(2));
  } catch (error) {
    console.error(`TOKENS-CHECK FAIL ${error.message}`);
    process.exit(2);
  }
  if (opts.help) {
    console.log('usage: node mobile/tools/design-tokens-check.mjs [--tokens <file>] [--theme <file>] [--res-dir <dir>] [--json-out <file>] [--self-test]');
    process.exit(0);
  }
  if (opts.selfTest) process.exit(runSelfTest() ? 0 : 1);

  const result = runCheck(opts);
  if (opts.jsonOut) {
    mkdirSync(dirname(opts.jsonOut), { recursive: true });
    const report = {
      gate: 'tokens-check',
      ok: result.ok,
      tokens: displayPath(opts.tokens),
      theme: displayPath(opts.theme),
      resDir: displayPath(opts.resDir),
      counts: result.counts || null,
      errors: result.errors
    };
    writeFileSync(opts.jsonOut, `${JSON.stringify(report, null, 2)}\n`);
  }
  if (!result.ok) {
    for (const e of result.errors) console.log(`TOKENS-CHECK-ERROR ${e}`);
    console.log(`TOKENS-CHECK FAIL errors=${result.errors.length}`);
    process.exit(1);
  }
  const c = result.counts;
  console.log(`TOKENS-CHECK PASS palette=${c.palette} light=${c.light} dark=${c.dark} spacing=${c.spacing} radius=${c.radius} shapes=${c.shapes} typography=${c.typography} windowBackground=OK`);
  process.exit(0);
}

main();

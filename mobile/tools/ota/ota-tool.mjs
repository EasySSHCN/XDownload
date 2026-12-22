#!/usr/bin/env node
// XDownload Mobile OTA tool (W-15 increment 3: stable/android release pin + channel cert pins + canonical xdownload.cn URLs).
// TEST-ONLY synthetic fixtures are used by selftest; production private keys and keystore passwords are never read automatically.
// Manifest schema v1: Ed25519 signature over the exact manifest.json bytes, base64 in <manifest>.sig.
// No keyId field; sigVersion=1 + certSha256 are part of the signed manifest.
// verify/readback load ota/mobile/trust.json by default (--trust FILE or XD_OTA_TRUST overrides) and
// block pending/mismatched channel certificate pins. stable/android is pinned to the project's own
// Android release certificate DER SHA-256; stable/harmony and beta/harmony remain pending and blocked.
// check-trust validates the trust store and requires stable/android pinned+release+debugOnly=false.
// Public key defaults to ota/mobile/pubkey.ed25519 with pinned fingerprint SHA-256(raw 32B).

import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { inspectHapSigningCerts, firstHapCertSha256, HapCertError } from './hap-cert.mjs';
import {
  createHash,
  createPrivateKey,
  createPublicKey,
  sign as cryptoSign,
  verify as cryptoVerify,
} from 'node:crypto';

export const EXIT = Object.freeze({
  OK: 0,
  USAGE: 2,
  IO: 3,
  JSON_INVALID: 4,
  SCHEMA: 5,
  DUPLICATE_KEY: 6,
  SIGNATURE: 7,
  CERT: 8,
  PLATFORM: 9,
  DOWNGRADE: 10,
  MIN_VERSION: 11,
  ROLLOUT: 12,
  URL: 13,
  PACKAGE: 14,
  READBACK: 15,
  TRUST: 16,
  PUBKEY: 17,
});

export const CODE = Object.freeze({
  OK: 'OK',
  USAGE: 'USAGE',
  IO: 'IO',
  JSON_INVALID: 'JSON_INVALID',
  SCHEMA: 'SCHEMA',
  DUPLICATE_KEY: 'DUPLICATE_KEY',
  SIGNATURE: 'SIGNATURE',
  CERT: 'CERT',
  PLATFORM: 'PLATFORM',
  DOWNGRADE: 'DOWNGRADE',
  MIN_VERSION: 'MIN_VERSION',
  ROLLOUT: 'ROLLOUT',
  URL: 'URL',
  PACKAGE: 'PACKAGE',
  READBACK: 'READBACK',
  TRUST: 'TRUST',
  PUBKEY: 'PUBKEY',
});

export const REQUIRED_FIELDS = Object.freeze([
  'platform', 'abi', 'version', 'versionCode', 'url', 'sha256', 'size',
  'channel', 'minVersion', 'notes', 'rolloutPercent', 'sigVersion', 'certSha256',
]);
const CHANNELS = new Set(['stable', 'beta', 'internal']);
const PLATFORMS = new Set(['android', 'harmony']);
const MAX_MANIFEST_BYTES = 1024 * 1024;
const FETCH_TIMEOUT_MS = 10000;
const ED25519_SPKI_PREFIX = Buffer.from('302a300506032b6570032100', 'hex');
const ED25519_PKCS8_PREFIX = Buffer.from('302e020100300506032b657004220420', 'hex');
const LOOPBACK_HOSTS = new Set(['localhost', '127.0.0.1', '::1']);
const TOOL_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(TOOL_DIR, '../../..');

// Canonical production origin/paths (strict host: no www, no subdomains, no other ports).
export const CANONICAL_HOST = 'xdownload.cn';
export const CANONICAL_ORIGIN = `https://${CANONICAL_HOST}`;
export const MANIFEST_URL_PATH = '/ota/mobile/manifest.json';
export const SIG_URL_PATH = '/ota/mobile/manifest.json.sig';
export const PUBKEY_URL_PATH = '/ota/mobile/pubkey.ed25519';
export const MANIFEST_URL = `${CANONICAL_ORIGIN}${MANIFEST_URL_PATH}`;
export const SIG_URL = `${CANONICAL_ORIGIN}${SIG_URL_PATH}`;
export const PUBKEY_URL = `${CANONICAL_ORIGIN}${PUBKEY_URL_PATH}`;
export const PINNED_PUBKEY_FINGERPRINT = 'fe0efab688667c32aec5b3a511e20ad97ac8d04678661d31cbd14b7b6e6ec340';
export const DEFAULT_PUBKEY_PATH = path.join(REPO_ROOT, 'ota', 'mobile', 'pubkey.ed25519');
export const DEFAULT_TRUST_PATH = path.join(REPO_ROOT, 'ota', 'mobile', 'trust.json');
const PACKAGE_FILENAME_RE = /^[A-Za-z0-9][A-Za-z0-9._+-]{0,199}$/;

export class OtaError extends Error {
  constructor(code, message, exitCode) {
    super(message);
    this.name = 'OtaError';
    this.code = code;
    this.exitCode = exitCode;
  }
}

function fail(code, message, exitCode) {
  throw new OtaError(code, message, exitCode);
}

function isPlainObject(v) {
  return v !== null && typeof v === 'object' && !Array.isArray(v);
}

function sha256Hex(buf) {
  return createHash('sha256').update(buf).digest('hex');
}

function readBytes(filePath, label) {
  if (typeof filePath !== 'string' || filePath.length === 0) {
    fail(CODE.USAGE, `${label} path is required`, EXIT.USAGE);
  }
  try {
    const st = fs.statSync(filePath);
    if (!st.isFile()) fail(CODE.IO, `${label} is not a regular file`, EXIT.IO);
    return fs.readFileSync(filePath);
  } catch (e) {
    if (e instanceof OtaError) throw e;
    fail(CODE.IO, `cannot read ${label} (${e.code || 'error'})`, EXIT.IO);
  }
}

function decodeUtf8Strict(bytes, label) {
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes);
  } catch {
    fail(CODE.JSON_INVALID, `${label} is not valid UTF-8`, EXIT.JSON_INVALID);
  }
}

// ---------- strict JSON duplicate-key detection (JSON.parse already accepted the text) ----------
export function assertNoDuplicateKeys(text) {
  let i = 0;
  const n = text.length;
  const syntax = (msg) => fail(CODE.DUPLICATE_KEY, `JSON scan failed: ${msg}`, EXIT.DUPLICATE_KEY);
  const ws = () => { while (i < n && ' \t\r\n'.includes(text[i])) i += 1; };
  const parseString = () => {
    const start = i;
    if (text[i] !== '"') syntax('expected string');
    i += 1;
    while (i < n) {
      const c = text[i];
      if (c === '\\') { i += 2; continue; }
      if (c === '"') {
        i += 1;
        try { return JSON.parse(text.slice(start, i)); } catch { syntax('bad string'); }
      }
      i += 1;
    }
    syntax('unterminated string');
  };
  const parseValue = (jsonPath) => {
    ws();
    const c = text[i];
    if (c === '{') {
      i += 1; ws();
      if (text[i] === '}') { i += 1; return; }
      const seen = new Set();
      for (;;) {
        ws();
        const key = parseString();
        if (seen.has(key)) {
          fail(CODE.DUPLICATE_KEY, `duplicate JSON key at ${jsonPath}.${key}`, EXIT.DUPLICATE_KEY);
        }
        seen.add(key);
        ws();
        if (text[i] !== ':') syntax('expected colon');
        i += 1;
        parseValue(`${jsonPath}.${key}`);
        ws();
        if (text[i] === ',') { i += 1; continue; }
        if (text[i] === '}') { i += 1; return; }
        syntax('expected comma or closing brace');
      }
    }
    if (c === '[') {
      i += 1; ws();
      if (text[i] === ']') { i += 1; return; }
      for (;;) {
        parseValue(`${jsonPath}[]`);
        ws();
        if (text[i] === ',') { i += 1; continue; }
        if (text[i] === ']') { i += 1; return; }
        syntax('expected comma or closing bracket');
      }
    }
    if (c === '"') { parseString(); return; }
    const start = i;
    while (i < n && !' \t\r\n,]}'.includes(text[i])) i += 1;
    if (i === start) syntax('expected value');
  };
  parseValue('$');
  ws();
  if (i !== n) syntax('trailing data');
}

// ---------- semver + rollout ----------
export function parseSemver(input, label = 'version') {
  if (typeof input !== 'string' || input.length > 128) {
    fail(CODE.SCHEMA, `${label} must be a semver string`, EXIT.SCHEMA);
  }
  const m = /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$/.exec(input);
  if (!m) fail(CODE.SCHEMA, `${label} is not semver`, EXIT.SCHEMA);
  const pre = m[4] ? m[4].split('.') : [];
  if (pre.some((p) => /^\d+$/.test(p) && p.length > 1 && p.startsWith('0'))) {
    fail(CODE.SCHEMA, `${label} has a non-canonical prerelease`, EXIT.SCHEMA);
  }
  return { major: Number(m[1]), minor: Number(m[2]), patch: Number(m[3]), pre };
}

export function compareSemver(a, b) {
  const x = typeof a === 'string' ? parseSemver(a) : a;
  const y = typeof b === 'string' ? parseSemver(b) : b;
  for (const k of ['major', 'minor', 'patch']) {
    if (x[k] !== y[k]) return x[k] < y[k] ? -1 : 1;
  }
  if (x.pre.length === 0 && y.pre.length === 0) return 0;
  if (x.pre.length === 0) return 1;
  if (y.pre.length === 0) return -1;
  const len = Math.max(x.pre.length, y.pre.length);
  for (let i = 0; i < len; i += 1) {
    if (x.pre[i] === undefined) return -1;
    if (y.pre[i] === undefined) return 1;
    const xi = /^\d+$/.test(x.pre[i]);
    const yi = /^\d+$/.test(y.pre[i]);
    if (xi && yi) {
      const xv = BigInt(x.pre[i]); const yv = BigInt(y.pre[i]);
      if (xv !== yv) return xv < yv ? -1 : 1;
    } else if (xi !== yi) {
      return xi ? -1 : 1;
    } else if (x.pre[i] !== y.pre[i]) {
      return x.pre[i] < y.pre[i] ? -1 : 1;
    }
  }
  return 0;
}

// Stable rollout bucket: platform+channel+installId, independent of app version.
export function rolloutBucket(manifest, installId) {
  const digest = createHash('sha256')
    .update(`xdownload-ota-v1:${manifest.platform}:${manifest.channel}:${installId}`, 'utf8')
    .digest();
  return digest.readUInt32BE(0) % 100;
}

// ---------- manifest schema ----------
function validatePackageUrl(value, platform, label) {
  if (typeof value !== 'string' || value.length === 0 || value.length > 4096 || /\s/.test(value)) {
    fail(CODE.URL, `${label} must be an https URL`, EXIT.URL);
  }
  let u;
  try { u = new URL(value); } catch { fail(CODE.URL, `${label} is not a URL`, EXIT.URL); }
  if (u.protocol !== 'https:' || !u.hostname || u.username || u.password || u.search || u.hash) {
    fail(CODE.URL, `${label} must be https without credentials, query or fragment`, EXIT.URL);
  }
  if (u.hostname.toLowerCase() !== CANONICAL_HOST || (u.port && u.port !== '443')) {
    fail(CODE.URL, `${label} must use ${CANONICAL_ORIGIN} on the default HTTPS port`, EXIT.URL);
  }
  const m = /^\/ota\/mobile\/files\/(android|harmony)\/([^/]+)$/.exec(u.pathname);
  if (!m) fail(CODE.URL, `${label} path must be /ota/mobile/files/android|harmony/<file>`, EXIT.URL);
  if (m[1] !== platform) {
    fail(CODE.URL, `${label} platform segment ${m[1]} does not match manifest platform ${platform}`, EXIT.URL);
  }
  if (!PACKAGE_FILENAME_RE.test(m[2])) fail(CODE.URL, `${label} filename is invalid`, EXIT.URL);
}

function isLowerHex64(value) {
  return typeof value === 'string' && /^[0-9a-f]{64}$/.test(value);
}

export function validateManifestShape(m) {
  if (!isPlainObject(m)) fail(CODE.SCHEMA, 'manifest must be a JSON object', EXIT.SCHEMA);
  const missing = REQUIRED_FIELDS.filter((k) => !Object.prototype.hasOwnProperty.call(m, k));
  if (missing.length > 0) fail(CODE.SCHEMA, `missing field(s): ${missing.join(',')}`, EXIT.SCHEMA);
  const unknown = Object.keys(m).filter((k) => !REQUIRED_FIELDS.includes(k));
  if (unknown.length > 0) fail(CODE.SCHEMA, `unknown field(s) in schema v1: ${unknown.join(',')}`, EXIT.SCHEMA);

  if (!PLATFORMS.has(m.platform)) fail(CODE.SCHEMA, 'platform must be android|harmony', EXIT.SCHEMA);
  if (typeof m.abi !== 'string' || !/^[A-Za-z0-9][A-Za-z0-9_-]{1,63}$/.test(m.abi)) {
    fail(CODE.SCHEMA, 'abi is invalid', EXIT.SCHEMA);
  }
  parseSemver(m.version, 'version');
  if (!Number.isSafeInteger(m.versionCode) || m.versionCode <= 0) {
    fail(CODE.SCHEMA, 'versionCode must be a positive safe integer', EXIT.SCHEMA);
  }
  validatePackageUrl(m.url, m.platform, 'url');
  if (!isLowerHex64(m.sha256)) fail(CODE.SCHEMA, 'sha256 must be lowercase 64-hex', EXIT.SCHEMA);
  if (!Number.isSafeInteger(m.size) || m.size <= 0) {
    fail(CODE.SCHEMA, 'size must be a positive safe integer', EXIT.SCHEMA);
  }
  if (!CHANNELS.has(m.channel)) fail(CODE.SCHEMA, 'channel must be stable|beta|internal', EXIT.SCHEMA);
  parseSemver(m.minVersion, 'minVersion');
  if (!(typeof m.notes === 'string' || isPlainObject(m.notes))) {
    fail(CODE.SCHEMA, 'notes must be a string or object', EXIT.SCHEMA);
  }
  if (!Number.isSafeInteger(m.rolloutPercent) || m.rolloutPercent < 0 || m.rolloutPercent > 100) {
    fail(CODE.SCHEMA, 'rolloutPercent must be an integer 0..100', EXIT.SCHEMA);
  }
  if (m.sigVersion !== 1) fail(CODE.SCHEMA, 'sigVersion must be 1 (Ed25519)', EXIT.SCHEMA);
  if (!isLowerHex64(m.certSha256)) {
    fail(CODE.CERT, 'certSha256 must be lowercase 64-hex', EXIT.CERT);
  }
  return m;
}

// ---------- channel certificate trust store (DER SHA-256 pins) ----------
const TRUST_CHANNELS = Object.freeze(['stable', 'beta']);
const TRUST_PLATFORMS = Object.freeze(['android', 'harmony']);
const TRUST_ENTRY_FIELDS = Object.freeze(['status', 'certSha256', 'certType', 'debugOnly', 'source']);
const TRUST_STATUS_BY_CHANNEL = Object.freeze({
  stable: new Set(['pinned', 'pending-release-cert']),
  beta: new Set(['pinned', 'pending-development-cert']),
});
const TRUST_CERT_TYPES_BY_CHANNEL = Object.freeze({
  stable: new Set(['release']),
  beta: new Set(['debug', 'development']),
});

export function validateTrustStore(store) {
  if (!isPlainObject(store)) fail(CODE.TRUST, 'trust store must be a JSON object', EXIT.TRUST);
  const unknownTop = Object.keys(store).filter((k) => !['schemaVersion', 'channels'].includes(k));
  if (unknownTop.length > 0) fail(CODE.TRUST, `unknown trust store field(s): ${unknownTop.join(',')}`, EXIT.TRUST);
  if (store.schemaVersion !== 1) fail(CODE.TRUST, 'trust schemaVersion must be 1', EXIT.TRUST);
  if (!isPlainObject(store.channels)) fail(CODE.TRUST, 'trust channels must be an object', EXIT.TRUST);
  const expectedChannels = [...TRUST_CHANNELS].sort();
  const channelKeys = Object.keys(store.channels).sort();
  if (channelKeys.length !== expectedChannels.length || channelKeys.some((k, i) => k !== expectedChannels[i])) {
    fail(CODE.TRUST, 'trust channels must contain exactly stable and beta', EXIT.TRUST);
  }
  for (const channel of TRUST_CHANNELS) {
    const ch = store.channels[channel];
    if (!isPlainObject(ch)) fail(CODE.TRUST, `trust ${channel} must be an object`, EXIT.TRUST);
    const expectedPlatforms = [...TRUST_PLATFORMS].sort();
    const platformKeys = Object.keys(ch).sort();
    if (platformKeys.length !== expectedPlatforms.length || platformKeys.some((k, i) => k !== expectedPlatforms[i])) {
      fail(CODE.TRUST, `trust ${channel} must contain exactly android and harmony`, EXIT.TRUST);
    }
    for (const platform of TRUST_PLATFORMS) {
      const label = `${channel}/${platform}`;
      const entry = ch[platform];
      if (!isPlainObject(entry)) fail(CODE.TRUST, `trust ${label} must be an object`, EXIT.TRUST);
      const unknown = Object.keys(entry).filter((k) => !TRUST_ENTRY_FIELDS.includes(k));
      if (unknown.length > 0) fail(CODE.TRUST, `trust ${label} has unknown field(s): ${unknown.join(',')}`, EXIT.TRUST);
      const missing = TRUST_ENTRY_FIELDS.filter((k) => !Object.prototype.hasOwnProperty.call(entry, k));
      if (missing.length > 0) fail(CODE.TRUST, `trust ${label} missing field(s): ${missing.join(',')}`, EXIT.TRUST);
      if (!TRUST_STATUS_BY_CHANNEL[channel].has(entry.status)) {
        fail(CODE.TRUST, `trust ${label} status is invalid for ${channel}`, EXIT.TRUST);
      }
      if (!TRUST_CERT_TYPES_BY_CHANNEL[channel].has(entry.certType)) {
        fail(CODE.TRUST, `trust ${label} certType must be ${[...TRUST_CERT_TYPES_BY_CHANNEL[channel]].join('|')} for ${channel}`, EXIT.TRUST);
      }
      if (typeof entry.debugOnly !== 'boolean') fail(CODE.TRUST, `trust ${label} debugOnly must be boolean`, EXIT.TRUST);
      if (channel === 'stable' && (entry.certType !== 'release' || entry.debugOnly !== false)) {
        fail(CODE.TRUST, `trust ${label} stable pin must be a release certificate that is not debug-only`, EXIT.TRUST);
      }
      if (channel === 'beta' && entry.debugOnly !== true) {
        fail(CODE.TRUST, `trust ${label} beta debug/development pin must set debugOnly=true`, EXIT.TRUST);
      }
      if (entry.status === 'pinned') {
        if (!isLowerHex64(entry.certSha256)) {
          fail(CODE.TRUST, `trust ${label} pinned certSha256 must be lowercase 64-hex DER certificate SHA-256`, EXIT.TRUST);
        }
      } else if (entry.certSha256 !== null) {
        fail(CODE.TRUST, `trust ${label} pending pin must set certSha256=null`, EXIT.TRUST);
      }
      if (typeof entry.source !== 'string' || entry.source.trim().length === 0 || entry.source.length > 2048) {
        fail(CODE.TRUST, `trust ${label} source must be a non-empty string`, EXIT.TRUST);
      }
    }
  }
  const betaPins = new Set();
  for (const platform of TRUST_PLATFORMS) {
    const e = store.channels.beta[platform];
    if (e.status === 'pinned') betaPins.add(e.certSha256);
  }
  for (const platform of TRUST_PLATFORMS) {
    const e = store.channels.stable[platform];
    if (e.status === 'pinned' && betaPins.has(e.certSha256)) {
      fail(CODE.TRUST, `trust stable/${platform} pin matches a beta debug/development certificate; stable release blocked`, EXIT.TRUST);
    }
  }
  return store;
}

export function loadTrustStore(filePath = DEFAULT_TRUST_PATH) {
  const bytes = readBytes(filePath, 'trust store');
  if (bytes.length > 256 * 1024) fail(CODE.TRUST, 'trust store exceeds size limit', EXIT.TRUST);
  const text = decodeUtf8Strict(bytes, 'trust store');
  if (text.charCodeAt(0) === 0xfeff) fail(CODE.TRUST, 'trust store must not carry a UTF-8 BOM', EXIT.TRUST);
  let store;
  try { store = JSON.parse(text); } catch { fail(CODE.TRUST, 'trust store is not valid JSON', EXIT.TRUST); }
  assertNoDuplicateKeys(text);
  return validateTrustStore(store);
}

export function checkTrustPin(trustStore, manifest) {
  const channelEntry = trustStore.channels[manifest.channel];
  if (!channelEntry) fail(CODE.TRUST, `trust store has no pin for channel ${manifest.channel}`, EXIT.TRUST);
  const entry = channelEntry[manifest.platform];
  if (!entry) fail(CODE.TRUST, `trust store has no pin for ${manifest.channel}/${manifest.platform}`, EXIT.TRUST);
  if (entry.status !== 'pinned' || entry.certSha256 === null) {
    fail(CODE.TRUST, `channel pin pending (${entry.status}) for ${manifest.channel}/${manifest.platform}; verification blocked`, EXIT.TRUST);
  }
  if (manifest.channel === 'stable' && (entry.certType !== 'release' || entry.debugOnly !== false)) {
    fail(CODE.TRUST, 'stable pin must be a release certificate, not debug/development', EXIT.TRUST);
  }
  if (manifest.certSha256 !== entry.certSha256) {
    fail(CODE.TRUST, `certSha256 does not match ${manifest.channel}/${manifest.platform} channel pin`, EXIT.TRUST);
  }
  return {
    channel: manifest.channel,
    platform: manifest.platform,
    certSha256: entry.certSha256,
    certType: entry.certType,
    debugOnly: entry.debugOnly,
    status: entry.status,
  };
}

// ---------- channel cert pin backfill (推进令④ 2026-12-22: harmony 证书 DER 到位后 pending → pinned) ----------
// 口径与 apksigner verify --print-certs 一致：certSha256 必须是证书 DER SHA-256（小写 64-hex），
// 不是 PEM 文件哈希。回填只允许 pending-* → pinned；已 pinned 且指纹不同 → 拒绝覆盖（fail-closed）。
export function pinCert(store, { channel, platform, certSha256, certDerBytes, source }) {
  validateTrustStore(store);
  if (!TRUST_CHANNELS.includes(channel)) fail(CODE.USAGE, '--channel must be stable|beta', EXIT.USAGE);
  if (!TRUST_PLATFORMS.includes(platform)) fail(CODE.USAGE, '--platform must be android|harmony', EXIT.USAGE);
  if (typeof certSha256 !== 'string') {
    fail(CODE.CERT, 'certSha256 must be a lowercase 64-hex DER certificate SHA-256', EXIT.CERT);
  }
  if (!isLowerHex64(certSha256)) {
    if (/^[0-9a-fA-F]{64}$/.test(certSha256)) {
      fail(CODE.CERT, 'certSha256 must be lowercase 64-hex (uppercase rejected; apksigner --print-certs prints lowercase)', EXIT.CERT);
    }
    fail(CODE.CERT, 'certSha256 must be lowercase 64-hex DER certificate SHA-256', EXIT.CERT);
  }
  if (typeof source !== 'string' || source.trim().length === 0 || source.length > 2048) {
    fail(CODE.USAGE, '--source must be a non-empty derivation statement (<=2048 chars)', EXIT.USAGE);
  }
  // 来源断言：source 必须写明 DER 口径（apksigner verify --print-certs / DER certificate SHA-256），
  // 防止拿 PEM 文件哈希或口述值冒充 pin。
  if (!/(apksigner|hap-sign-tool|DER)/i.test(source)) {
    fail(CODE.TRUST, '--source must state the DER derivation (apksigner verify --print-certs / hap-sign-tool verify-app / DER certificate SHA-256)', EXIT.TRUST);
  }
  if (certDerBytes !== undefined) {
    const actual = sha256Hex(certDerBytes);
    if (actual !== certSha256) {
      fail(CODE.CERT, `--cert-der DER SHA-256 ${actual} does not match --cert-sha256 ${certSha256}`, EXIT.CERT);
    }
  }
  const entry = store.channels[channel][platform];
  if (entry.status === 'pinned') {
    if (entry.certSha256 === certSha256) {
      return { store, changed: false, entry };
    }
    fail(CODE.TRUST, `${channel}/${platform} already pinned to a different certificate; overwrite refused`, EXIT.TRUST);
  }
  const next = JSON.parse(JSON.stringify(store));
  const e = next.channels[channel][platform];
  e.status = 'pinned';
  e.certSha256 = certSha256;
  e.source = source;
  validateTrustStore(next);
  return { store: next, changed: true, entry: e };
}

// CI/release gate: stable/android must be pinned to a release certificate and must never reuse a
// beta debug/development pin. stable/harmony and beta/harmony may legitimately remain pending.
export function assertStableAndroidReleasePin(store) {
  validateTrustStore(store);
  const entry = store.channels.stable.android;
  if (entry.status !== 'pinned' || entry.certSha256 === null) {
    fail(CODE.TRUST, 'stable/android trust pin must be pinned before release verification can pass', EXIT.TRUST);
  }
  if (entry.certType !== 'release' || entry.debugOnly !== false) {
    fail(CODE.TRUST, 'stable/android trust pin must be a release certificate with debugOnly=false', EXIT.TRUST);
  }
  for (const platform of TRUST_PLATFORMS) {
    const beta = store.channels.beta[platform];
    if (beta.status === 'pinned' && beta.certSha256 === entry.certSha256) {
      fail(CODE.TRUST, `stable/android pin matches beta/${platform} debug/development certificate; release blocked`, EXIT.TRUST);
    }
  }
  return {
    status: entry.status,
    certSha256: entry.certSha256,
    certType: entry.certType,
    debugOnly: entry.debugOnly,
  };
}

export function parseStrictManifest(rawBytes) {
  if (!Buffer.isBuffer(rawBytes)) rawBytes = Buffer.from(rawBytes);
  if (rawBytes.length > MAX_MANIFEST_BYTES) fail(CODE.JSON_INVALID, 'manifest too large', EXIT.JSON_INVALID);
  const text = decodeUtf8Strict(rawBytes, 'manifest');
  if (text.charCodeAt(0) === 0xfeff) fail(CODE.JSON_INVALID, 'UTF-8 BOM is not accepted', EXIT.JSON_INVALID);
  let manifest;
  try {
    manifest = JSON.parse(text);
  } catch {
    fail(CODE.JSON_INVALID, 'manifest is not valid JSON', EXIT.JSON_INVALID);
  }
  assertNoDuplicateKeys(text);
  validateManifestShape(manifest);
  return manifest;
}

// ---------- Ed25519 keys + signatures ----------
export function loadPublicKey(input) {
  const bytes = readBytes(input, 'public key');
  const text = decodeUtf8Strict(bytes, 'public key').trim();
  let raw;
  if (/^[0-9a-fA-F]{64}$/.test(text)) {
    raw = Buffer.from(text, 'hex');
  } else if (bytes.length === 32) {
    raw = Buffer.from(bytes);
  } else if (text.startsWith('-----BEGIN')) {
    try {
      const key = createPublicKey(text);
      if (key.asymmetricKeyType !== 'ed25519') throw new Error('not ed25519');
      const der = key.export({ type: 'spki', format: 'der' });
      if (der.length !== 44 || !der.subarray(0, 12).equals(ED25519_SPKI_PREFIX)) throw new Error('bad spki');
      raw = Buffer.from(der.subarray(12));
    } catch {
      fail(CODE.SCHEMA, 'public key is not a valid Ed25519 key', EXIT.SCHEMA);
    }
  } else {
    fail(CODE.SCHEMA, 'public key must be 32-byte hex, 32 raw bytes, or Ed25519 SPKI PEM', EXIT.SCHEMA);
  }
  if (!raw || raw.length !== 32) fail(CODE.SCHEMA, 'public key length is invalid', EXIT.SCHEMA);
  const keyObject = createPublicKey({
    key: Buffer.concat([ED25519_SPKI_PREFIX, raw]),
    format: 'der',
    type: 'spki',
  });
  return { keyObject, raw, fingerprint: sha256Hex(raw) };
}

export function loadPrivateKey(input) {
  const bytes = readBytes(input, 'private key');
  const text = decodeUtf8Strict(bytes, 'private key').trim();
  let seed;
  let expectedPub = null;
  if (/^[0-9a-fA-F]{128}$/.test(text)) {
    const raw = Buffer.from(text, 'hex');
    seed = raw.subarray(0, 32);
    expectedPub = raw.subarray(32);
  } else if (bytes.length === 64) {
    seed = bytes.subarray(0, 32);
    expectedPub = bytes.subarray(32);
  } else if (text.startsWith('-----BEGIN')) {
    let key;
    try {
      key = createPrivateKey(text);
      if (key.asymmetricKeyType !== 'ed25519') throw new Error('not ed25519');
      const der = key.export({ type: 'pkcs8', format: 'der' });
      if (der.length !== 48 || !der.subarray(0, 16).equals(ED25519_PKCS8_PREFIX)) throw new Error('bad pkcs8');
      seed = Buffer.from(der.subarray(16));
    } catch {
      fail(CODE.SCHEMA, 'private key is not a valid Ed25519 key', EXIT.SCHEMA);
    }
  } else {
    fail(CODE.SCHEMA, 'private key must be 64-byte hex, 64 raw bytes, or Ed25519 PKCS8 PEM', EXIT.SCHEMA);
  }
  if (!seed || seed.length !== 32) fail(CODE.SCHEMA, 'private key length is invalid', EXIT.SCHEMA);
  let keyObject;
  try {
    keyObject = createPrivateKey({
      key: Buffer.concat([ED25519_PKCS8_PREFIX, seed]),
      format: 'der',
      type: 'pkcs8',
    });
  } catch {
    fail(CODE.SCHEMA, 'private key could not be loaded', EXIT.SCHEMA);
  }
  const pubDer = createPublicKey(keyObject).export({ type: 'spki', format: 'der' });
  const pubRaw = Buffer.from(pubDer.subarray(12));
  if (expectedPub && !pubRaw.equals(expectedPub)) {
    fail(CODE.SCHEMA, 'private key public half does not match', EXIT.SCHEMA);
  }
  return { keyObject, publicRaw: pubRaw, fingerprint: sha256Hex(pubRaw) };
}

export function decodeSignature(sigText) {
  if (typeof sigText !== 'string') fail(CODE.SIGNATURE, 'signature must be base64 text', EXIT.SIGNATURE);
  const s = sigText.trim();
  if (s.length === 0 || s.length > 128 || !/^[A-Za-z0-9+/]+={0,2}$/.test(s)) {
    fail(CODE.SIGNATURE, 'signature is not standard base64', EXIT.SIGNATURE);
  }
  const body = s.replace(/=+$/, '');
  if (body.length % 4 === 1) fail(CODE.SIGNATURE, 'signature base64 length is invalid', EXIT.SIGNATURE);
  const sig = Buffer.from(s, 'base64');
  if (sig.length !== 64) fail(CODE.SIGNATURE, 'signature must decode to 64 bytes', EXIT.SIGNATURE);
  return sig;
}

export function signManifestBytes(manifestBytes, privateKey) {
  return cryptoSign(null, manifestBytes, privateKey.keyObject);
}

// ---------- verify ----------
function requireInt(value, label, { min = 0, max = Number.MAX_SAFE_INTEGER } = {}) {
  if (!Number.isSafeInteger(value) || value < min || value > max) {
    fail(CODE.USAGE, `${label} must be an integer ${min}..${max}`, EXIT.USAGE);
  }
  return value;
}

export function verifyManifestBytes(opts) {
  const manifestBytes = opts.manifestBytes;
  const manifest = parseStrictManifest(manifestBytes);
  const manifestSha256 = sha256Hex(manifestBytes);
  const sigBytes = decodeSignature(opts.sigText);
  const pub = loadPublicKey(opts.pubkey);
  if (opts.expectPubkeyFingerprint !== undefined) {
    if (!isLowerHex64(opts.expectPubkeyFingerprint)) {
      fail(CODE.USAGE, 'expected public key fingerprint must be lowercase 64-hex', EXIT.USAGE);
    }
    if (pub.fingerprint !== opts.expectPubkeyFingerprint) {
      fail(CODE.PUBKEY, `public key fingerprint mismatch: actual=${pub.fingerprint}`, EXIT.PUBKEY);
    }
  }
  if (!cryptoVerify(null, manifestBytes, pub.keyObject, sigBytes)) {
    fail(CODE.SIGNATURE, 'Ed25519 signature does not match manifest bytes or public key', EXIT.SIGNATURE);
  }
  if (!opts.platform || !opts.abi) fail(CODE.USAGE, 'expected platform and abi are required', EXIT.USAGE);
  if (manifest.platform !== opts.platform) {
    fail(CODE.PLATFORM, `platform mismatch: manifest=${manifest.platform} expected=${opts.platform}`, EXIT.PLATFORM);
  }
  if (manifest.abi !== opts.abi) {
    fail(CODE.PLATFORM, `abi mismatch: manifest=${manifest.abi} expected=${opts.abi}`, EXIT.PLATFORM);
  }
  const trustStore = opts.trustStore !== undefined
    ? validateTrustStore(opts.trustStore)
    : loadTrustStore(opts.trustPath || DEFAULT_TRUST_PATH);
  const trustPin = checkTrustPin(trustStore, manifest);
  if (opts.expectCertSha256 !== undefined) {
    const expectedCert = String(opts.expectCertSha256).toLowerCase();
    if (!/^[0-9a-f]{64}$/.test(expectedCert)) fail(CODE.USAGE, 'expected certSha256 is invalid', EXIT.USAGE);
    if (manifest.certSha256 !== expectedCert) {
      fail(CODE.CERT, 'certSha256 does not match the expected channel certificate', EXIT.CERT);
    }
  }
  if (opts.packagePath !== undefined) {
    const pkg = readBytes(opts.packagePath, 'package');
    if (pkg.length !== manifest.size) {
      fail(CODE.PACKAGE, `package size mismatch: file=${pkg.length} manifest=${manifest.size}`, EXIT.PACKAGE);
    }
    if (sha256Hex(pkg) !== manifest.sha256) {
      fail(CODE.PACKAGE, 'package sha256 mismatch', EXIT.PACKAGE);
    }
  }
  const currentVersionCode = requireInt(opts.currentVersionCode, 'current versionCode');
  let highest = 0;
  if (opts.highestVersionCode !== undefined) highest = requireInt(opts.highestVersionCode, 'highest versionCode');
  if (manifest.versionCode <= Math.max(currentVersionCode, highest)) {
    fail(CODE.DOWNGRADE, `downgrade blocked: manifest=${manifest.versionCode} installedMax=${Math.max(currentVersionCode, highest)}`, EXIT.DOWNGRADE);
  }
  const current = parseSemver(opts.currentVersion, 'current version');
  const min = parseSemver(manifest.minVersion, 'minVersion');
  if (compareSemver(current, min) < 0) {
    fail(CODE.MIN_VERSION, `current version ${opts.currentVersion} is below minVersion ${manifest.minVersion}`, EXIT.MIN_VERSION);
  }
  let bucket = null;
  let rolloutHit = true;
  if (manifest.rolloutPercent === 0) {
    rolloutHit = false;
    fail(CODE.ROLLOUT, 'rolloutPercent=0: update is not offered', EXIT.ROLLOUT);
  } else if (manifest.rolloutPercent < 100) {
    if (typeof opts.installId !== 'string' || opts.installId.trim().length === 0) {
      rolloutHit = false;
      fail(CODE.ROLLOUT, 'installId is required for partial rollout', EXIT.ROLLOUT);
    }
    bucket = rolloutBucket(manifest, opts.installId);
    rolloutHit = bucket < manifest.rolloutPercent;
    if (!rolloutHit) {
      fail(CODE.ROLLOUT, `rollout bucket ${bucket} is outside ${manifest.rolloutPercent}%`, EXIT.ROLLOUT);
    }
  }
  return {
    ok: true,
    code: CODE.OK,
    manifestSha256,
    sigSha256: sha256Hex(sigBytes),
    pubkeyFingerprint: pub.fingerprint,
    trustPin,
    platform: manifest.platform,
    abi: manifest.abi,
    version: manifest.version,
    versionCode: manifest.versionCode,
    minVersion: manifest.minVersion,
    channel: manifest.channel,
    certSha256: manifest.certSha256,
    rolloutPercent: manifest.rolloutPercent,
    rolloutBucket: bucket,
    rolloutHit,
  };
}

// ---------- readback (local or canonical https://xdownload.cn) ----------
// Production default is strict: https, host exactly xdownload.cn, no query/fragment,
// manifest path /ota/mobile/manifest.json and sig path /ota/mobile/manifest.json.sig.
// --fixture-loopback is TEST-ONLY and exists solely for selftest loopback servers.
export function validateReadbackUrl(input, opts = {}) {
  const allowHosts = Array.isArray(opts.allowHosts) ? opts.allowHosts.map((h) => String(h).toLowerCase()) : [];
  for (const h of allowHosts) {
    if (h !== CANONICAL_HOST) fail(CODE.URL, `--allow-host only permits ${CANONICAL_HOST}`, EXIT.URL);
  }
  const kind = opts.kind === 'sig' ? 'sig' : 'manifest';
  let u;
  try { u = new URL(input); } catch { fail(CODE.URL, 'readback URL is invalid', EXIT.URL); }
  if (!['http:', 'https:'].includes(u.protocol) || u.username || u.password) {
    fail(CODE.URL, 'readback URL must be http(s) without credentials', EXIT.URL);
  }
  const host = u.hostname.replace(/^\[|\]$/g, '').toLowerCase();
  if (opts.fixtureLoopback === true && LOOPBACK_HOSTS.has(host)) return u;
  if (host !== CANONICAL_HOST) {
    fail(CODE.URL, `readback host is not permitted: ${host} (only ${CANONICAL_HOST})`, EXIT.URL);
  }
  if (u.protocol !== 'https:') fail(CODE.URL, 'readback requires https', EXIT.URL);
  if (u.port && u.port !== '443') fail(CODE.URL, 'readback port must be the default HTTPS port', EXIT.URL);
  if (u.search || u.hash) fail(CODE.URL, 'readback URL must not carry query or fragment', EXIT.URL);
  const wantPath = kind === 'sig' ? SIG_URL_PATH : MANIFEST_URL_PATH;
  if (u.pathname !== wantPath) {
    fail(CODE.URL, `readback ${kind} path must be ${wantPath}`, EXIT.URL);
  }
  return u;
}

function defaultSigUrl(manifestUrl) {
  const u = new URL(manifestUrl);
  u.pathname = `${u.pathname}.sig`;
  return u.toString();
}

async function fetchBytes(u, timeoutMs, label) {
  let res;
  try {
    res = await fetch(u, {
      redirect: 'manual',
      signal: AbortSignal.timeout(timeoutMs),
      headers: { accept: '*/*' },
    });
  } catch (e) {
    fail(CODE.READBACK, `fetch ${label} failed (${e.name || 'network'})`, EXIT.READBACK);
  }
  if (res.status >= 300 && res.status < 400) {
    if (res.body) await res.body.cancel().catch(() => {});
    fail(CODE.READBACK, `redirect blocked while fetching ${label} (HTTP ${res.status})`, EXIT.READBACK);
  }
  if (res.status !== 200) {
    if (res.body) await res.body.cancel().catch(() => {});
    fail(CODE.READBACK, `fetch ${label} returned HTTP ${res.status}`, EXIT.READBACK);
  }
  const clen = Number(res.headers.get('content-length') || '0');
  if (clen > MAX_MANIFEST_BYTES) {
    if (res.body) await res.body.cancel().catch(() => {});
    fail(CODE.READBACK, `${label} exceeds size limit`, EXIT.READBACK);
  }
  let buf;
  try { buf = Buffer.from(await res.arrayBuffer()); } catch { fail(CODE.READBACK, `reading ${label} failed`, EXIT.READBACK); }
  if (buf.length > MAX_MANIFEST_BYTES) fail(CODE.READBACK, `${label} exceeds size limit`, EXIT.READBACK);
  return buf;
}

function normalizeExpectedSha(value) {
  const s = String(value).toLowerCase();
  if (!/^[0-9a-f]{64}$/.test(s)) fail(CODE.USAGE, 'expected manifest sha256 is invalid', EXIT.USAGE);
  return s;
}

export async function readback(opts) {
  const timeoutMs = opts.timeoutMs === undefined ? FETCH_TIMEOUT_MS : requireInt(opts.timeoutMs, 'timeout ms', { min: 1, max: 120000 });
  const fixtureLoopback = opts.fixtureLoopback === true;
  let manifestBytes;
  let sigText;
  let source;
  let localMatched = null;

  if (opts.url) {
    const manifestUrl = opts.url;
    const sigUrl = opts.sigUrl || defaultSigUrl(manifestUrl);
    const manifestU = validateReadbackUrl(manifestUrl, { allowHosts: opts.allowHosts, kind: 'manifest', fixtureLoopback });
    const sigU = validateReadbackUrl(sigUrl, { allowHosts: opts.allowHosts, kind: 'sig', fixtureLoopback });
    manifestBytes = await fetchBytes(manifestU, timeoutMs, 'manifest');
    const sigBytes = await fetchBytes(sigU, timeoutMs, 'signature');
    sigText = decodeUtf8Strict(sigBytes, 'signature');
    source = { type: 'url', manifest: manifestUrl, sig: sigUrl };
    if (opts.localManifest !== undefined) {
      const localBytes = readBytes(opts.localManifest, 'local manifest');
      localMatched = localBytes.equals(manifestBytes);
      if (!localMatched) {
        fail(CODE.READBACK, `readback manifest differs from local file (local=${sha256Hex(localBytes)} remote=${sha256Hex(manifestBytes)})`, EXIT.READBACK);
      }
    }
  } else {
    const manifestPath = opts.manifestPath;
    const sigPath = opts.sigPath || `${manifestPath}.sig`;
    manifestBytes = readBytes(manifestPath, 'manifest');
    const sigBytes = readBytes(sigPath, 'signature');
    sigText = decodeUtf8Strict(sigBytes, 'signature');
    source = { type: 'local', manifest: manifestPath, sig: sigPath };
  }

  if (opts.expectSha256 !== undefined) {
    const expected = normalizeExpectedSha(opts.expectSha256);
    const actual = sha256Hex(manifestBytes);
    if (actual !== expected) {
      fail(CODE.READBACK, `readback manifest sha256 mismatch: actual=${actual} expected=${expected}`, EXIT.READBACK);
    }
  }

  const verified = verifyManifestBytes({
    manifestBytes,
    sigText,
    pubkey: opts.pubkey,
    currentVersion: opts.currentVersion,
    currentVersionCode: opts.currentVersionCode,
    highestVersionCode: opts.highestVersionCode,
    platform: opts.platform,
    abi: opts.abi,
    expectCertSha256: opts.expectCertSha256,
    expectPubkeyFingerprint: opts.expectPubkeyFingerprint,
    trustPath: opts.trustPath,
    trustStore: opts.trustStore,
    installId: opts.installId,
    packagePath: opts.packagePath,
  });
  return {
    ...verified,
    action: 'readback',
    source,
    localMatched,
  };
}

// ---------- CLI ----------
function parseCli(argv) {
  const o = { _: [] };
  for (let i = 0; i < argv.length; i += 1) {
    const a = argv[i];
    if (!a.startsWith('--')) { o._.push(a); continue; }
    if (a === '--') { o._.push(...argv.slice(i + 1)); break; }
    const eq = a.indexOf('=');
    let key;
    let val;
    if (eq > 0) {
      key = a.slice(2, eq);
      val = a.slice(eq + 1);
    } else {
      key = a.slice(2);
      const next = argv[i + 1];
      if (next === undefined || next.startsWith('--')) val = true;
      else { val = next; i += 1; }
    }
    const name = key.replace(/-([a-z])/g, (_, c) => c.toUpperCase());
    if (name === 'allowHost') {
      if (typeof val !== 'string') fail(CODE.USAGE, '--allow-host needs a host', EXIT.USAGE);
      if (!o.allowHost) o.allowHost = [];
      o.allowHost.push(val);
    } else {
      if (Object.prototype.hasOwnProperty.call(o, name)) fail(CODE.USAGE, `duplicate option --${key}`, EXIT.USAGE);
      o[name] = val;
    }
  }
  return o;
}

function assertKnownOptions(o, allowed) {
  for (const key of Object.keys(o)) {
    if (key === '_' || key === 'help') continue;
    if (!allowed.includes(key)) fail(CODE.USAGE, `unknown option --${key}`, EXIT.USAGE);
  }
}

function reqString(o, key, label) {
  if (typeof o[key] !== 'string' || o[key].length === 0) fail(CODE.USAGE, `${label} is required`, EXIT.USAGE);
  return o[key];
}

function optString(o, key) {
  if (o[key] === undefined) return undefined;
  if (typeof o[key] !== 'string' || o[key].length === 0) fail(CODE.USAGE, `--${key} needs a value`, EXIT.USAGE);
  return o[key];
}

function intOpt(o, key, label, opts) {
  if (o[key] === undefined) return undefined;
  const s = String(o[key]);
  if (!/^\d+$/.test(s)) fail(CODE.USAGE, `--${key} must be an integer`, EXIT.USAGE);
  return requireInt(Number(s), label, opts);
}

const COMMON_VERIFY_OPTIONS = [
  'manifest', 'sig', 'pubkey', 'currentVersion', 'currentVersionCode',
  'highestVersionCode', 'platform', 'abi', 'expectCertSha256', 'installId', 'package',
  'trust', 'expectPubkeyFingerprint',
];

function verifyCommon(o) {
  const platform = reqString(o, 'platform', '--platform');
  const abi = reqString(o, 'abi', '--abi');
  const currentVersion = reqString(o, 'currentVersion', '--current-version');
  const currentVersionCode = intOpt(o, 'currentVersionCode', 'current versionCode');
  if (currentVersionCode === undefined) fail(CODE.USAGE, '--current-version-code is required', EXIT.USAGE);
  return {
    platform,
    abi,
    currentVersion,
    currentVersionCode,
    highestVersionCode: intOpt(o, 'highestVersionCode', 'highest versionCode'),
    expectCertSha256: optString(o, 'expectCertSha256'),
    installId: optString(o, 'installId'),
    packagePath: optString(o, 'package'),
    trustPath: optString(o, 'trust') || process.env.XD_OTA_TRUST || DEFAULT_TRUST_PATH,
  };
}

function isDefaultPubkeyPath(p) {
  const a = path.resolve(p);
  const b = path.resolve(DEFAULT_PUBKEY_PATH);
  return process.platform === 'win32' ? a.toLowerCase() === b.toLowerCase() : a === b;
}

function resolvePubkeyOptions(o) {
  const pubkey = optString(o, 'pubkey') || process.env.XD_OTA_PUBKEY || DEFAULT_PUBKEY_PATH;
  let expectPubkeyFingerprint = optString(o, 'expectPubkeyFingerprint');
  if (expectPubkeyFingerprint === undefined && isDefaultPubkeyPath(pubkey)) {
    expectPubkeyFingerprint = PINNED_PUBKEY_FINGERPRINT;
  }
  return { pubkey, expectPubkeyFingerprint };
}

const HELP = `XDownload mobile OTA tool (W-15 inc2, schema v1; Ed25519 over raw manifest bytes)

Canonical production URLs (strict host xdownload.cn; no www/subdomains/other hosts):
  manifest ${MANIFEST_URL}
  sig      ${SIG_URL}
  pubkey   ${PUBKEY_URL}
  package  ${CANONICAL_ORIGIN}/ota/mobile/files/android|harmony/<file>

Commands:
  sign     --manifest FILE --key FILE [--out FILE] [--force]
  verify   --manifest FILE --sig FILE [--pubkey FILE] --platform android|harmony --abi ABI
           --current-version VER --current-version-code N [--highest-version-code N]
           [--trust FILE] [--expect-cert-sha256 HEX] [--expect-pubkey-fingerprint HEX]
           [--install-id ID] [--package FILE]
  readback (--url URL [--sig-url URL] [--local-manifest FILE] [--allow-host xdownload.cn]
           [--expect-sha256 HEX] [--timeout-ms N] | --manifest FILE --sig FILE) <verify options>
  check-trust [--trust FILE]
  hap-cert --hap FILE [--expect-sha256 HEX]
  pin --trust FILE --channel stable|beta --platform android|harmony
      --cert-sha256 HEX [--cert-der FILE] --source TEXT [--out FILE]
  selftest [--log FILE]

Default pubkey: ota/mobile/pubkey.ed25519; fingerprint pin ${PINNED_PUBKEY_FINGERPRINT}
is enforced automatically when that default path is used.
Default trust store: ota/mobile/trust.json (--trust FILE or XD_OTA_TRUST overrides).
hap-cert extracts the signing-certificate DER SHA-256 from a local HAP (zip META-INF/*.RSA|.DSA|.EC,
PKCS#7 SignedData; pure static parsing, stored blocks only). --expect-sha256 asserts the first
block's certSha256 (exit 8 CERT on mismatch). Pin backfill for harmony: hap-cert → pin
--platform harmony --cert-sha256 <extracted> --source "hap-sign-tool verify-app / DER ... from <hap>".
verify/readback load it and block pending/mismatched channel cert pins (exit 16).
check-trust loads the store and requires stable/android pinned+release+debugOnly=false;
missing trust file is exit 3 (IO), invalid/pending/mismatched stable pin is exit 16 (TRUST).
pin backfills a pending-* channel entry to pinned: --cert-sha256 must be the DER certificate
SHA-256 (lowercase 64-hex, apksigner --print-certs口径); --cert-der (recommended) recomputes the
hash from the DER bytes and requires an exact match; --source must state the DER derivation.
Already-pinned entries: same cert = idempotent no-op; different cert = refused (exit 16).
--allow-host accepts only xdownload.cn. Non-https, non-canonical hosts, wrong paths and redirects are blocked.
--fixture-loopback is TEST-ONLY for selftest loopback fixtures; production readback uses https only.
Keys are provided via --key/--pubkey or XD_OTA_SIGNING_KEY / XD_OTA_PUBKEY. Key contents are never printed.
Exit codes: 0 OK, 2 usage, 3 I/O, 4 JSON, 5 schema, 6 duplicate key, 7 signature, 8 cert,
            9 platform/abi, 10 downgrade, 11 minVersion, 12 rollout miss, 13 URL, 14 package, 15 readback,
            16 trust pin/store, 17 public key pin.`;

function emit(obj) {
  process.stdout.write(`${JSON.stringify(obj)}\n`);
}

async function runCli(argv) {
  const o = parseCli(argv);
  const cmd = o._[0];
  if (!cmd || o.help) { process.stdout.write(`${HELP}\n`); return EXIT.OK; }
  if (cmd === 'sign') {
    assertKnownOptions(o, ['manifest', 'key', 'out', 'force']);
    if (o._.length !== 1) fail(CODE.USAGE, 'sign takes no positional arguments', EXIT.USAGE);
    const manifestPath = reqString(o, 'manifest', '--manifest');
    const keyPath = optString(o, 'key') || process.env.XD_OTA_SIGNING_KEY;
    if (!keyPath) fail(CODE.USAGE, '--key or XD_OTA_SIGNING_KEY is required', EXIT.USAGE);
    const raw = readBytes(manifestPath, 'manifest');
    parseStrictManifest(raw);
    const key = loadPrivateKey(keyPath);
    const sig = signManifestBytes(raw, key);
    const outPath = optString(o, 'out') || `${manifestPath}.sig`;
    const force = o.force === true;
    try {
      fs.writeFileSync(outPath, `${sig.toString('base64')}\n`, { encoding: 'utf8', flag: force ? 'w' : 'wx' });
    } catch (e) {
      fail(CODE.IO, `cannot write signature (${e.code || 'error'})`, EXIT.IO);
    }
    const written = fs.readFileSync(outPath, 'utf8');
    if (decodeSignature(written).length !== 64) fail(CODE.IO, 'written signature failed readback', EXIT.IO);
    emit({
      ok: true, code: CODE.OK, action: 'sign', manifestSha256: sha256Hex(raw),
      sigSha256: sha256Hex(sig), sigBase64Length: sig.toString('base64').length,
      pubkeyFingerprint: key.fingerprint, outPath,
    });
    return EXIT.OK;
  }
  if (cmd === 'verify') {
    assertKnownOptions(o, COMMON_VERIFY_OPTIONS);
    if (o._.length !== 1) fail(CODE.USAGE, 'verify takes no positional arguments', EXIT.USAGE);
    const manifestPath = reqString(o, 'manifest', '--manifest');
    const sigPath = optString(o, 'sig') || `${manifestPath}.sig`;
    const keyOpts = resolvePubkeyOptions(o);
    const common = verifyCommon(o);
    const result = verifyManifestBytes({
      manifestBytes: readBytes(manifestPath, 'manifest'),
      sigText: decodeUtf8Strict(readBytes(sigPath, 'signature'), 'signature'),
      ...common,
      ...keyOpts,
    });
    emit({ ...result, action: 'verify' });
    return EXIT.OK;
  }
  if (cmd === 'readback') {
    assertKnownOptions(o, [
      'url', 'sigUrl', 'manifest', 'sig', 'pubkey', 'currentVersion', 'currentVersionCode',
      'highestVersionCode', 'platform', 'abi', 'expectCertSha256', 'installId', 'package',
      'localManifest', 'expectSha256', 'allowHost', 'timeoutMs', 'trust', 'expectPubkeyFingerprint',
      'fixtureLoopback',
    ]);
    if (o._.length !== 1) fail(CODE.USAGE, 'readback takes no positional arguments', EXIT.USAGE);
    const url = optString(o, 'url');
    const manifestPath = optString(o, 'manifest');
    if (url && manifestPath) fail(CODE.USAGE, 'use --local-manifest with --url, not --manifest', EXIT.USAGE);
    if (!url && !manifestPath) fail(CODE.USAGE, '--url or --manifest is required', EXIT.USAGE);
    if (!url && o.sigUrl !== undefined) fail(CODE.USAGE, '--sig-url requires --url', EXIT.USAGE);
    if (!url && o.localManifest !== undefined) fail(CODE.USAGE, '--local-manifest requires --url', EXIT.USAGE);
    if (!url && o.allowHost !== undefined) fail(CODE.USAGE, '--allow-host requires --url', EXIT.USAGE);
    if (!url && o.fixtureLoopback !== undefined) fail(CODE.USAGE, '--fixture-loopback requires --url', EXIT.USAGE);
    if (o.fixtureLoopback !== undefined && o.fixtureLoopback !== true) {
      fail(CODE.USAGE, '--fixture-loopback takes no value', EXIT.USAGE);
    }
    const keyOpts = resolvePubkeyOptions(o);
    const result = await readback({
      url,
      sigUrl: optString(o, 'sigUrl'),
      manifestPath,
      sigPath: optString(o, 'sig'),
      localManifest: optString(o, 'localManifest'),
      expectSha256: optString(o, 'expectSha256'),
      allowHosts: o.allowHost || [],
      fixtureLoopback: o.fixtureLoopback === true,
      timeoutMs: intOpt(o, 'timeoutMs', 'timeout ms', { min: 1, max: 120000 }),
      ...verifyCommon(o),
      ...keyOpts,
    });
    emit(result);
    return EXIT.OK;
  }
  if (cmd === 'check-trust') {
    assertKnownOptions(o, ['trust']);
    if (o._.length !== 1) fail(CODE.USAGE, 'check-trust takes no positional arguments', EXIT.USAGE);
    const trustPath = optString(o, 'trust') || process.env.XD_OTA_TRUST || DEFAULT_TRUST_PATH;
    const store = loadTrustStore(trustPath);
    const stableAndroid = assertStableAndroidReleasePin(store);
    const summary = (e) => ({ status: e.status, certSha256: e.certSha256, certType: e.certType, debugOnly: e.debugOnly });
    emit({
      ok: true,
      code: CODE.OK,
      action: 'check-trust',
      trustPath,
      stableAndroid,
      stableHarmony: summary(store.channels.stable.harmony),
      betaAndroid: summary(store.channels.beta.android),
      betaHarmony: summary(store.channels.beta.harmony),
    });
    return EXIT.OK;
  }
  if (cmd === 'pin') {
    assertKnownOptions(o, ['trust', 'channel', 'platform', 'certSha256', 'certDer', 'source', 'out']);
    if (o._.length !== 1) fail(CODE.USAGE, 'pin takes no positional arguments', EXIT.USAGE);
    const trustPath = optString(o, 'trust') || process.env.XD_OTA_TRUST || DEFAULT_TRUST_PATH;
    const channel = reqString(o, 'channel', '--channel');
    const platform = reqString(o, 'platform', '--platform');
    const certSha256 = reqString(o, 'certSha256', '--cert-sha256');
    const source = optString(o, 'source');
    if (source === undefined) fail(CODE.USAGE, '--source is required (DER derivation statement)', EXIT.USAGE);
    let certDerBytes;
    if (o.certDer !== undefined) certDerBytes = readBytes(reqString(o, 'certDer', '--cert-der'), 'certificate DER');
    const store = loadTrustStore(trustPath);
    const { store: next, changed, entry } = pinCert(store, { channel, platform, certSha256, certDerBytes, source });
    const outPath = optString(o, 'out') || trustPath;
    if (changed) {
      // 原子落盘：先写 .tmp 再 rename，避免中断留下半写 trust.json。
      const tmpPath = `${outPath}.tmp`;
      try {
        fs.writeFileSync(tmpPath, `${JSON.stringify(next, null, 2)}\n`, { encoding: 'utf8' });
        fs.renameSync(tmpPath, outPath);
      } catch (e) {
        fail(CODE.IO, `cannot write trust store (${e.code || 'error'})`, EXIT.IO);
      }
    }
    emit({
      ok: true, code: CODE.OK, action: 'pin', channel, platform, status: entry.status,
      certSha256: entry.certSha256, certType: entry.certType, debugOnly: entry.debugOnly,
      changed, outPath,
    });
    return EXIT.OK;
  }
  if (cmd === 'hap-cert') {
    assertKnownOptions(o, ['hap', 'expectSha256']);
    if (o._.length !== 1) fail(CODE.USAGE, 'hap-cert takes no positional arguments', EXIT.USAGE);
    const hapPath = reqString(o, 'hap', '--hap');
    let result;
    try {
      result = inspectHapSigningCerts(hapPath);
    } catch (e) {
      if (e instanceof HapCertError) {
        const exitMap = { USAGE: EXIT.USAGE, IO: EXIT.IO, CERT: EXIT.CERT };
        fail(e.code, e.message, exitMap[e.code] || EXIT.IO);
      }
      throw e;
    }
    const certSha256 = firstHapCertSha256(result);
    const expect = optString(o, 'expectSha256');
    if (expect !== undefined) {
      if (!/^[0-9a-f]{64}$/.test(expect.toLowerCase())) fail(CODE.USAGE, '--expect-sha256 must be 64-hex', EXIT.USAGE);
      if (certSha256 !== expect.toLowerCase()) {
        fail(CODE.CERT, `HAP signing cert SHA-256 mismatch: actual=${certSha256} expected=${expect.toLowerCase()}`, EXIT.CERT);
      }
    }
    emit({ ok: true, code: CODE.OK, action: 'hap-cert', hapPath, ...result, certSha256 });
    return EXIT.OK;
  }
  if (cmd === 'selftest') {
    assertKnownOptions(o, ['log']);
    if (o._.length !== 1) fail(CODE.USAGE, 'selftest takes no positional arguments', EXIT.USAGE);
    const { runSelftest } = await import('./selftest.mjs');
    const result = await runSelftest({ logPath: optString(o, 'log') });
    process.stdout.write(`${result.lines.join('\n')}\n`);
    process.exitCode = result.ok ? EXIT.OK : 1;
    return result.ok ? EXIT.OK : 1;
  }
  fail(CODE.USAGE, `unknown command: ${cmd}`, EXIT.USAGE);
}

const invokedDirectly = process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href;
if (invokedDirectly) {
  runCli(process.argv.slice(2)).then((code) => {
    if (typeof process.exitCode !== 'number') process.exitCode = code;
  }).catch((e) => {
    if (e instanceof OtaError) {
      emit({ ok: false, code: e.code, message: e.message, exitCode: e.exitCode });
      process.exitCode = e.exitCode;
    } else {
      emit({ ok: false, code: 'INTERNAL', message: 'internal error', exitCode: 1 });
      process.exitCode = 1;
    }
  });
}

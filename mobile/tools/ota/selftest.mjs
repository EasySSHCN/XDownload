// W-15 OTA tool selftest (increment 3: stable/android release pin + channel pins + canonical domain).
// Uses ephemeral TEST-ONLY Ed25519 keys in an OS temp dir. Production private keys/keystore passwords are never read.
// Reads only public artifacts ota/mobile/pubkey.ed25519 and ota/mobile/trust.json for pin checks.
// Pending-state negative cases use TEST-ONLY trust fixtures; the repo trust store is checked for
// stable/android pinned (release, not debug) + stable/harmony and beta/harmony pending blocking.
// Temp files are removed after the run.

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import http from 'node:http';
import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { createHash, generateKeyPairSync } from 'node:crypto';
import {
  rolloutBucket,
  loadPublicKey,
  loadTrustStore,
  validateReadbackUrl,
  PINNED_PUBKEY_FINGERPRINT,
  DEFAULT_PUBKEY_PATH,
  DEFAULT_TRUST_PATH,
  MANIFEST_URL,
  SIG_URL,
  PUBKEY_URL,
} from './ota-tool.mjs';

const TOOL_DIR = path.dirname(fileURLToPath(import.meta.url));
const TOOL = path.join(TOOL_DIR, 'ota-tool.mjs');
const REPO_ROOT = path.resolve(TOOL_DIR, '../../..');
const REPO_TRUST = path.join(REPO_ROOT, 'ota', 'mobile', 'trust.json');
const REPO_PUBKEY = path.join(REPO_ROOT, 'ota', 'mobile', 'pubkey.ed25519');
const DEBUG_CERT = '77948686fcedac944d9a76e50ede0b8e6a8d54aa9d0771ae9fe269f79792a8d0';
const CERT_A = 'ab'.repeat(32);
const CERT_B = 'cd'.repeat(32);
const CERT_C = '11'.repeat(32);

function runCli(args) {
  return new Promise((resolve) => {
    const child = spawn(process.execPath, [TOOL, ...args], {
      stdio: ['ignore', 'pipe', 'pipe'],
      windowsHide: true,
    });
    let stdout = '';
    let stderr = '';
    child.stdout.setEncoding('utf8');
    child.stderr.setEncoding('utf8');
    child.stdout.on('data', (d) => { stdout += d; });
    child.stderr.on('data', (d) => { stderr += d; });
    child.on('error', (e) => resolve({ status: -1, stdout, stderr, json: null, error: e }));
    child.on('close', (code) => {
      let json = null;
      const last = stdout.trim().split(/\r?\n/).filter(Boolean).pop();
      if (last) { try { json = JSON.parse(last); } catch { /* not JSON */ } }
      resolve({ status: code, stdout, stderr, json });
    });
  });
}

function failAssert(message) {
  throw new Error(message);
}

async function expectCli(id, args, expectedExit, expectedCode) {
  const r = await runCli(args);
  const gotCode = r.json && typeof r.json.code === 'string' ? r.json.code : 'NO_JSON';
  const summary = `exit=${r.status} code=${gotCode}`;
  if (r.status !== expectedExit || gotCode !== expectedCode) {
    const out = (r.stdout || '').trim().slice(-360);
    const err = (r.stderr || '').trim().slice(-200);
    failAssert(`${summary} expected(exit=${expectedExit},code=${expectedCode}) stdout=${out} stderr=${err}`);
  }
  if (expectedExit === 0) {
    if (!r.json || r.json.ok !== true) failAssert(`${summary} expected ok=true`);
  } else if (!r.json || r.json.ok !== false || r.json.exitCode !== expectedExit) {
    failAssert(`${summary} expected ok=false exitCode=${expectedExit}`);
  }
  return { r, summary };
}

function expectUrlError(fn, label) {
  try {
    fn();
  } catch (e) {
    if (e && e.code === 'URL' && e.exitCode === 13) return;
    throw new Error(`${label}: unexpected error ${e && e.code}/${e && e.exitCode}`);
  }
  throw new Error(`${label}: expected URL/exit 13 rejection`);
}

function makeEphemeralKeys(dir, prefix) {
  const kp = generateKeyPairSync('ed25519');
  const pkcs8 = kp.privateKey.export({ type: 'pkcs8', format: 'der' });
  const spki = kp.publicKey.export({ type: 'spki', format: 'der' });
  const seed = pkcs8.subarray(16);
  const pub = spki.subarray(12);
  const files = {
    privHex: path.join(dir, `${prefix}-TEST-ONLY.private.hex`),
    pubHex: path.join(dir, `${prefix}-TEST-ONLY.public.hex`),
    privPem: path.join(dir, `${prefix}-TEST-ONLY.private.pem`),
    pubPem: path.join(dir, `${prefix}-TEST-ONLY.public.pem`),
    pubFingerprint: createHash('sha256').update(pub).digest('hex'),
  };
  fs.writeFileSync(files.privHex, `${Buffer.concat([seed, pub]).toString('hex')}\n`, { mode: 0o600 });
  fs.writeFileSync(files.pubHex, `${pub.toString('hex')}\n`, { mode: 0o644 });
  fs.writeFileSync(files.privPem, kp.privateKey.export({ type: 'pkcs8', format: 'pem' }), { mode: 0o600 });
  fs.writeFileSync(files.pubPem, kp.publicKey.export({ type: 'spki', format: 'pem' }), { mode: 0o644 });
  return files;
}

function clone(v) {
  return JSON.parse(JSON.stringify(v));
}

function writeJson(dir, name, value) {
  const p = path.join(dir, name);
  fs.writeFileSync(p, typeof value === 'string' ? value : `${JSON.stringify(value, null, 2)}\n`, 'utf8');
  return p;
}

function readSig(pathname) {
  return fs.readFileSync(pathname, 'utf8').trim();
}

function trustEntry(status, certSha256, certType, debugOnly) {
  return { status, certSha256, certType, debugOnly, source: 'TEST-ONLY selftest trust fixture' };
}

function makeTrustStore({ stableAndroid, stableHarmony, betaAndroid, betaHarmony } = {}) {
  return {
    schemaVersion: 1,
    channels: {
      stable: {
        android: stableAndroid || trustEntry('pending-release-cert', null, 'release', false),
        harmony: stableHarmony || trustEntry('pending-release-cert', null, 'release', false),
      },
      beta: {
        android: betaAndroid || trustEntry('pinned', CERT_A, 'debug', true),
        harmony: betaHarmony || trustEntry('pending-development-cert', null, 'development', true),
      },
    },
  };
}

export async function runSelftest({ logPath } = {}) {
  const lines = [];
  let passed = 0;
  let failed = 0;
  let server = null;
  let dir = null;
  const cases = [];
  const add = (id, name, fn) => cases.push({ id, name, fn });

  try {
    dir = fs.mkdtempSync(path.join(os.tmpdir(), 'xd-ota-selftest-'));
    const keys = makeEphemeralKeys(dir, 'key-a');
    const wrongKeys = makeEphemeralKeys(dir, 'key-b');
    const packageBytes = Buffer.from('TEST-ONLY synthetic package bytes for W-15 selftest\n', 'utf8');
    const packagePath = path.join(dir, 'TEST-ONLY-package.apk');
    fs.writeFileSync(packagePath, packageBytes);
    const badPackagePath = path.join(dir, 'TEST-ONLY-bad.apk');
    fs.writeFileSync(badPackagePath, Buffer.concat([packageBytes, Buffer.from('tampered')]));
    const cert = CERT_A;

    const base = {
      platform: 'android',
      abi: 'arm64-v8a',
      version: '2.0.0',
      versionCode: 2000000,
      url: 'https://xdownload.cn/ota/mobile/files/android/TEST-ONLY-2.0.0.apk',
      sha256: createHash('sha256').update(packageBytes).digest('hex'),
      size: packageBytes.length,
      channel: 'beta',
      minVersion: '1.4.19',
      notes: { 'zh-CN': 'TEST-ONLY OTA selftest', en: 'TEST-ONLY OTA selftest' },
      rolloutPercent: 100,
      sigVersion: 1,
      certSha256: cert,
    };
    const basePath = writeJson(dir, 'TEST-ONLY-manifest.json', base);
    const baseBytes = fs.readFileSync(basePath);
    const baseSigPath = `${basePath}.sig`;

    // TEST-ONLY trust fixtures. The repository trust store is only read for pin/state checks.
    const testTrustPath = writeJson(dir, 'TEST-ONLY-trust.json', makeTrustStore());
    const debugTrustPath = writeJson(dir, 'TEST-ONLY-trust-debug.json', makeTrustStore({
      betaAndroid: trustEntry('pinned', DEBUG_CERT, 'debug', true),
    }));
    const trustStableDebug = makeTrustStore({
      stableAndroid: trustEntry('pinned', DEBUG_CERT, 'debug', true),
    });
    const trustStableDebugPath = writeJson(dir, 'TEST-ONLY-trust-stable-debug.json', trustStableDebug);
    const trustStableReuseDebug = makeTrustStore({
      stableAndroid: trustEntry('pinned', CERT_B, 'release', false),
      betaAndroid: trustEntry('pinned', CERT_B, 'debug', true),
    });
    const trustStableReuseDebugPath = writeJson(dir, 'TEST-ONLY-trust-stable-reuse-debug.json', trustStableReuseDebug);
    const trustBetaNotDebugOnly = makeTrustStore({
      betaAndroid: trustEntry('pinned', CERT_A, 'debug', false),
    });
    const trustBetaNotDebugOnlyPath = writeJson(dir, 'TEST-ONLY-trust-beta-not-debug-only.json', trustBetaNotDebugOnly);
    const trustUnknownField = makeTrustStore();
    trustUnknownField.extra = true;
    const trustUnknownFieldPath = writeJson(dir, 'TEST-ONLY-trust-unknown-field.json', trustUnknownField);
    const missingTrustPath = path.join(dir, 'TEST-ONLY-missing-trust.json');

    const baseArgs = (extra = []) => [
      'verify', '--manifest', basePath, '--sig', baseSigPath, '--pubkey', keys.pubHex,
      '--trust', testTrustPath,
      '--current-version', '1.4.19', '--current-version-code', '1041900',
      '--platform', 'android', '--abi', 'arm64-v8a', ...extra,
    ];
    const readbackBaseArgs = (extra = []) => [
      'readback', '--manifest', basePath, '--sig', baseSigPath, '--pubkey', keys.pubHex,
      '--trust', testTrustPath,
      '--current-version', '1.4.19', '--current-version-code', '1041900',
      '--platform', 'android', '--abi', 'arm64-v8a', ...extra,
    ];
    // Create the canonical TEST-ONLY signature used by the cases below.
    const setupSign = await runCli(['sign', '--manifest', basePath, '--key', keys.privHex, '--out', baseSigPath]);
    if (setupSign.status !== 0 || !setupSign.json || setupSign.json.ok !== true) {
      failAssert(`setup sign base failed: ${(setupSign.stdout || '').trim().slice(-240)}`);
    }

    // Signed variants needed by anti-downgrade/rollout/trust cases.
    const signVariant = async (name, obj) => {
      const p = writeJson(dir, name, obj);
      const sig = `${p}.sig`;
      const r = await runCli(['sign', '--manifest', p, '--key', keys.privHex, '--out', sig]);
      if (r.status !== 0 || !r.json || r.json.ok !== true) failAssert(`setup sign ${name} failed: ${r.stdout}`);
      return { p, sig };
    };
    const rollout0 = await signVariant('TEST-ONLY-rollout0.json', { ...base, rolloutPercent: 0 });
    const rollout50 = await signVariant('TEST-ONLY-rollout50.json', { ...base, rolloutPercent: 50 });
    const rollout50Obj = { ...base, rolloutPercent: 50 };
    let hitId = null;
    let missId = null;
    for (let i = 0; i < 2000 && (hitId === null || missId === null); i += 1) {
      const id = `TEST-ONLY-install-${i}`;
      const b = rolloutBucket(rollout50Obj, id);
      if (hitId === null && b < 50) hitId = id;
      if (missId === null && b >= 50) missId = id;
    }
    if (!hitId || !missId) failAssert('setup could not find rollout hit/miss install ids');

    const betaRealCert = await signVariant('TEST-ONLY-beta-real-cert.json', {
      ...base, channel: 'beta', certSha256: DEBUG_CERT,
      url: 'https://xdownload.cn/ota/mobile/files/android/XDownload-TEST-ONLY-beta.apk',
    });
    const stableAndroid = await signVariant('TEST-ONLY-stable-android.json', {
      ...base, channel: 'stable', certSha256: CERT_C,
      url: 'https://xdownload.cn/ota/mobile/files/android/XDownload-TEST-ONLY-stable.apk',
    });
    const repoTrustForPin = loadTrustStore(REPO_TRUST);
    const stablePin = repoTrustForPin.channels.stable.android.certSha256;
    if (typeof stablePin !== 'string' || !/^[0-9a-f]{64}$/.test(stablePin)) {
      failAssert('repo trust stable/android release pin is missing or invalid');
    }
    const stablePinnedAndroid = await signVariant('TEST-ONLY-stable-pinned-android.json', {
      ...base, channel: 'stable', certSha256: stablePin,
      url: 'https://xdownload.cn/ota/mobile/files/android/XDownload-TEST-ONLY-stable-pinned.apk',
    });
    const stableHarmonyPending = await signVariant('TEST-ONLY-stable-harmony-pending.json', {
      ...base, platform: 'harmony', abi: 'arm64-v8a', channel: 'stable', certSha256: CERT_C,
      url: 'https://xdownload.cn/ota/mobile/files/harmony/XDownload-TEST-ONLY-stable.hap',
    });
    const stableDebugAndroid = await signVariant('TEST-ONLY-stable-debug-android.json', {
      ...base, channel: 'stable', certSha256: DEBUG_CERT,
      url: 'https://xdownload.cn/ota/mobile/files/android/XDownload-TEST-ONLY-stable-debug.apk',
    });
    const harmonyBeta = await signVariant('TEST-ONLY-beta-harmony.json', {
      ...base, platform: 'harmony', abi: 'arm64-v8a', channel: 'beta', certSha256: DEBUG_CERT,
      url: 'https://xdownload.cn/ota/mobile/files/harmony/XDownload-TEST-ONLY-beta.hap',
    });
    const internalManifest = await signVariant('TEST-ONLY-internal.json', { ...base, channel: 'internal' });

    const missingObj = clone(base);
    delete missingObj.certSha256;
    const missingPath = writeJson(dir, 'TEST-ONLY-missing-cert.json', missingObj);
    const unknownObj = { ...clone(base), keyId: 'TEST-ONLY-not-in-v1' };
    const unknownPath = writeJson(dir, 'TEST-ONLY-unknown-keyid.json', unknownObj);
    const sigV2Obj = { ...clone(base), sigVersion: 2 };
    const sigV2Path = writeJson(dir, 'TEST-ONLY-sigv2.json', sigV2Obj);
    const upperCertObj = { ...clone(base), certSha256: cert.toUpperCase() };
    const upperCertPath = writeJson(dir, 'TEST-ONLY-uppercase-cert.json', upperCertObj);
    const badUrlObj = { ...clone(base), url: 'http://example.invalid/ota/TEST-ONLY.apk' };
    const badUrlPath = writeJson(dir, 'TEST-ONLY-http-url.json', badUrlObj);
    const badPkgWwwPath = writeJson(dir, 'TEST-ONLY-pkg-www.json', {
      ...clone(base), url: 'https://www.xdownload.cn/ota/mobile/files/android/TEST-ONLY.apk',
    });
    const badPkgSubPath = writeJson(dir, 'TEST-ONLY-pkg-subdomain.json', {
      ...clone(base), url: 'https://cdn.xdownload.cn/ota/mobile/files/android/TEST-ONLY.apk',
    });
    const badPkgWrongPath = writeJson(dir, 'TEST-ONLY-pkg-wrong-path.json', {
      ...clone(base), url: 'https://xdownload.cn/downloads/android/TEST-ONLY.apk',
    });
    const badPkgPlatformPath = writeJson(dir, 'TEST-ONLY-pkg-platform-mismatch.json', {
      ...clone(base), url: 'https://xdownload.cn/ota/mobile/files/harmony/TEST-ONLY.apk',
    });
    const badPkgQueryPath = writeJson(dir, 'TEST-ONLY-pkg-query.json', {
      ...clone(base), url: 'https://xdownload.cn/ota/mobile/files/android/TEST-ONLY.apk?x=1',
    });

    const baseText = baseBytes.toString('utf8');
    const dupText = baseText.replace('"version": "2.0.0",', '"version": "2.0.0",\n  "version": "2.0.0",');
    const dupPath = writeJson(dir, 'TEST-ONLY-duplicate-key.json', dupText);
    const tamperedPath = writeJson(dir, 'TEST-ONLY-tampered.json', baseText.replace('"version": "2.0.0",', '"version": "2.0.1",'));
    const tamperedBytes = fs.readFileSync(tamperedPath);
    const tamperedSigPath = path.join(dir, 'TEST-ONLY-tampered.sig');
    const baseSig = Buffer.from(readSig(baseSigPath), 'base64');
    const flippedSig = Buffer.from(baseSig);
    flippedSig[0] ^= 0x01;
    fs.writeFileSync(tamperedSigPath, `${flippedSig.toString('base64')}\n`);
    const malformedSigPath = path.join(dir, 'TEST-ONLY-malformed.sig');
    fs.writeFileSync(malformedSigPath, 'not-base64!!\n');

    // Local HTTP fixture server (loopback only; reached only via TEST-ONLY --fixture-loopback).
    server = http.createServer((req, res) => {
      const u = new URL(req.url, 'http://127.0.0.1');
      if (u.pathname === '/redirect.json') {
        res.writeHead(302, { Location: '/manifest.json' });
        res.end();
        return;
      }
      if (u.pathname === '/redirect-cross.json') {
        res.writeHead(302, { Location: 'https://evil.example/ota/mobile/manifest.json' });
        res.end();
        return;
      }
      if (u.pathname === '/redirect-www.json') {
        res.writeHead(302, { Location: 'https://www.xdownload.cn/ota/mobile/manifest.json' });
        res.end();
        return;
      }
      const routes = {
        '/manifest.json': baseBytes,
        '/manifest.json.sig': fs.readFileSync(baseSigPath),
        '/tampered.json': tamperedBytes,
        '/tampered.json.sig': fs.readFileSync(baseSigPath),
      };
      if (!Object.prototype.hasOwnProperty.call(routes, u.pathname)) {
        res.writeHead(404, { 'content-type': 'text/plain' });
        res.end('not found');
        return;
      }
      res.writeHead(200, { 'content-type': 'application/octet-stream', 'content-length': routes[u.pathname].length });
      res.end(routes[u.pathname]);
    });
    await new Promise((resolve, reject) => {
      server.once('error', reject);
      server.listen(0, '127.0.0.1', resolve);
    });
    const port = server.address().port;
    const httpBase = `http://127.0.0.1:${port}`;

    add('01', 'sign_with_existing_hex_key_format', async () => {
      const out = path.join(dir, 'TEST-ONLY-case01.sig');
      const { r, summary } = await expectCli('01', ['sign', '--manifest', basePath, '--key', keys.privHex, '--out', out], 0, 'OK');
      if (readSig(out).length !== 88) failAssert('signature base64 length is not 88');
      if (readSig(out) !== readSig(baseSigPath)) failAssert('Ed25519 signatures differ for identical input/key');
      if (!r.json.sigSha256 || r.json.sigBase64Length !== 88) failAssert('sign result missing sig metadata');
      return summary;
    });
    add('02', 'verify_ok', async () => (await expectCli('02', baseArgs(), 0, 'OK')).summary);
    add('03', 'verify_with_package_ok', async () => (await expectCli('03', baseArgs(['--package', packagePath]), 0, 'OK')).summary);
    add('04', 'verify_with_pem_public_key_ok', async () => {
      const args = baseArgs();
      args[args.indexOf('--pubkey') + 1] = keys.pubPem;
      return (await expectCli('04', args, 0, 'OK')).summary;
    });
    add('05', 'sign_with_pem_key_and_verify_ok', async () => {
      const sig = path.join(dir, 'TEST-ONLY-pem.sig');
      const sign = await expectCli('05', ['sign', '--manifest', basePath, '--key', keys.privPem, '--out', sig], 0, 'OK');
      const args = baseArgs();
      args[args.indexOf('--sig') + 1] = sig;
      const verify = await expectCli('05', args, 0, 'OK');
      return `${sign.summary}; ${verify.summary}`;
    });
    add('06', 'sign_blocks_existing_sig_without_force', async () => (await expectCli('06', ['sign', '--manifest', basePath, '--key', keys.privHex, '--out', baseSigPath], 3, 'IO')).summary);
    add('07', 'sign_rejects_missing_field', async () => {
      const out = `${missingPath}.sig`;
      const { summary } = await expectCli('07', ['sign', '--manifest', missingPath, '--key', keys.privHex, '--out', out], 5, 'SCHEMA');
      if (fs.existsSync(out)) failAssert('sign wrote .sig for invalid manifest');
      return summary;
    });
    add('08', 'tampered_manifest_signature_mismatch', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = tamperedPath;
      return (await expectCli('08', args, 7, 'SIGNATURE')).summary;
    });
    add('09', 'tampered_signature_bytes', async () => {
      const args = baseArgs();
      args[args.indexOf('--sig') + 1] = tamperedSigPath;
      return (await expectCli('09', args, 7, 'SIGNATURE')).summary;
    });
    add('10', 'malformed_base64_signature', async () => {
      const args = baseArgs();
      args[args.indexOf('--sig') + 1] = malformedSigPath;
      return (await expectCli('10', args, 7, 'SIGNATURE')).summary;
    });
    add('11', 'wrong_public_key_signature_mismatch', async () => {
      const args = baseArgs();
      args[args.indexOf('--pubkey') + 1] = wrongKeys.pubHex;
      return (await expectCli('11', args, 7, 'SIGNATURE')).summary;
    });
    add('12', 'duplicate_json_key_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = dupPath;
      return (await expectCli('12', args, 6, 'DUPLICATE_KEY')).summary;
    });
    add('13', 'missing_field_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = missingPath;
      return (await expectCli('13', args, 5, 'SCHEMA')).summary;
    });
    add('14', 'unknown_keyid_field_rejected_in_v1', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = unknownPath;
      return (await expectCli('14', args, 5, 'SCHEMA')).summary;
    });
    add('15', 'sigversion_2_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = sigV2Path;
      return (await expectCli('15', args, 5, 'SCHEMA')).summary;
    });
    add('16', 'uppercase_certsha256_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = upperCertPath;
      return (await expectCli('16', args, 8, 'CERT')).summary;
    });
    add('17', 'expected_cert_mismatch_rejected', async () => (await expectCli('17', baseArgs(['--expect-cert-sha256', CERT_B]), 8, 'CERT')).summary);
    add('18', 'platform_mismatch_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--platform') + 1] = 'harmony';
      return (await expectCli('18', args, 9, 'PLATFORM')).summary;
    });
    add('19', 'abi_mismatch_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--abi') + 1] = 'x86_64';
      return (await expectCli('19', args, 9, 'PLATFORM')).summary;
    });
    add('20', 'downgrade_equal_versioncode_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--current-version-code') + 1] = '2000000';
      return (await expectCli('20', args, 10, 'DOWNGRADE')).summary;
    });
    add('21', 'downgrade_lower_versioncode_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--current-version') + 1] = '2.0.1';
      args[args.indexOf('--current-version-code') + 1] = '2000001';
      return (await expectCli('21', args, 10, 'DOWNGRADE')).summary;
    });
    add('22', 'highest_installed_versioncode_blocks_downgrade', async () => (await expectCli('22', baseArgs(['--highest-version-code', '2000001']), 10, 'DOWNGRADE')).summary);
    add('23', 'minversion_not_met_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--current-version') + 1] = '1.3.0';
      return (await expectCli('23', args, 11, 'MIN_VERSION')).summary;
    });
    add('24', 'package_tamper_rejected', async () => (await expectCli('24', baseArgs(['--package', badPackagePath]), 14, 'PACKAGE')).summary);
    add('25', 'non_https_package_url_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = badUrlPath;
      return (await expectCli('25', args, 13, 'URL')).summary;
    });
    add('26', 'rollout_zero_not_offered', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = rollout0.p;
      args[args.indexOf('--sig') + 1] = rollout0.sig;
      return (await expectCli('26', args, 12, 'ROLLOUT')).summary;
    });
    add('27', 'rollout_half_hit', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = rollout50.p;
      args[args.indexOf('--sig') + 1] = rollout50.sig;
      args.push('--install-id', hitId);
      return (await expectCli('27', args, 0, 'OK')).summary;
    });
    add('28', 'rollout_half_miss', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = rollout50.p;
      args[args.indexOf('--sig') + 1] = rollout50.sig;
      args.push('--install-id', missId);
      return (await expectCli('28', args, 12, 'ROLLOUT')).summary;
    });
    add('29', 'rollout_half_missing_install_id', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = rollout50.p;
      args[args.indexOf('--sig') + 1] = rollout50.sig;
      return (await expectCli('29', args, 12, 'ROLLOUT')).summary;
    });
    add('30', 'readback_local_ok_with_sha', async () => {
      const sha = createHash('sha256').update(baseBytes).digest('hex');
      return (await expectCli('30', readbackBaseArgs(['--expect-sha256', sha]), 0, 'OK')).summary;
    });
    add('31', 'readback_local_sha_mismatch', async () => (await expectCli('31', readbackBaseArgs(['--expect-sha256', '00'.repeat(32)]), 15, 'READBACK')).summary);
    const readbackUrlArgs = (urlPath, extra = []) => [
      'readback', '--url', `${httpBase}${urlPath}`, '--pubkey', keys.pubHex,
      '--trust', testTrustPath, '--fixture-loopback',
      '--current-version', '1.4.19', '--current-version-code', '1041900',
      '--platform', 'android', '--abi', 'arm64-v8a', ...extra,
    ];
    add('32', 'readback_http_loopback_ok', async () => (await expectCli('32', readbackUrlArgs('/manifest.json'), 0, 'OK')).summary);
    add('33', 'readback_http_tampered_manifest_rejected', async () => (await expectCli('33', readbackUrlArgs('/tampered.json'), 7, 'SIGNATURE')).summary);
    add('34', 'readback_http_local_copy_mismatch', async () => (await expectCli('34', readbackUrlArgs('/manifest.json', ['--local-manifest', rollout0.p]), 15, 'READBACK')).summary);
    add('35', 'readback_non_loopback_host_not_allowlisted', async () => (await expectCli('35', ['readback', '--url', 'https://example.com/ota/mobile/manifest.json', '--pubkey', keys.pubHex, '--trust', testTrustPath, '--current-version', '1.4.19', '--current-version-code', '1041900', '--platform', 'android', '--abi', 'arm64-v8a'], 13, 'URL')).summary);
    add('36', 'readback_redirect_blocked', async () => (await expectCli('36', readbackUrlArgs('/redirect.json'), 15, 'READBACK')).summary);

    // ---- increment 2: pubkey pin, trust store channel pins, canonical domain/path checks ----
    const verifyVariant = (variant, extra = []) => {
      const args = baseArgs(extra);
      args[args.indexOf('--manifest') + 1] = variant.p;
      args[args.indexOf('--sig') + 1] = variant.sig;
      return args;
    };

    add('37', 'repo_pubkey_fingerprint_matches_pin', async () => {
      const pub = loadPublicKey(REPO_PUBKEY);
      if (pub.raw.length !== 32) failAssert(`raw public key length ${pub.raw.length}`);
      if (pub.fingerprint !== PINNED_PUBKEY_FINGERPRINT) failAssert(`fingerprint mismatch: ${pub.fingerprint}`);
      if (path.resolve(DEFAULT_PUBKEY_PATH).toLowerCase() !== path.resolve(REPO_PUBKEY).toLowerCase()) {
        failAssert('DEFAULT_PUBKEY_PATH is not ota/mobile/pubkey.ed25519');
      }
      return `fingerprint=${pub.fingerprint}`;
    });
    add('38', 'public_key_fingerprint_explicit_match_ok', async () => (await expectCli('38', baseArgs(['--expect-pubkey-fingerprint', keys.pubFingerprint]), 0, 'OK')).summary);
    add('39', 'public_key_fingerprint_mismatch_rejected', async () => (await expectCli('39', baseArgs(['--expect-pubkey-fingerprint', '00'.repeat(32)]), 17, 'PUBKEY')).summary);
    add('40', 'default_pubkey_path_loaded_and_pinned', async () => {
      const args = baseArgs();
      args.splice(args.indexOf('--pubkey'), 2);
      return (await expectCli('40', args, 7, 'SIGNATURE')).summary;
    });
    add('41', 'repo_trust_store_pinned_and_pending_state', async () => {
      const t = loadTrustStore(REPO_TRUST);
      const sa = t.channels.stable.android;
      if (sa.status !== 'pinned' || typeof sa.certSha256 !== 'string' || !/^[0-9a-f]{64}$/.test(sa.certSha256)) {
        failAssert('stable/android must be pinned to a lowercase 64-hex DER certificate SHA-256');
      }
      if (sa.certType !== 'release' || sa.debugOnly !== false) {
        failAssert('stable/android must be certType=release and debugOnly=false');
      }
      if (sa.certSha256 === DEBUG_CERT) failAssert('stable/android pin must not equal beta debug pin');
      if (t.channels.stable.harmony.status !== 'pending-release-cert' || t.channels.stable.harmony.certSha256 !== null) {
        failAssert('stable/harmony must stay pending-release-cert with certSha256=null');
      }
      const ba = t.channels.beta.android;
      if (ba.status !== 'pinned' || ba.certSha256 !== DEBUG_CERT || ba.certType !== 'debug' || ba.debugOnly !== true) {
        failAssert('beta/android pin mismatch with expected debug DER SHA-256');
      }
      if (sa.certSha256 === ba.certSha256) failAssert('stable/android pin must differ from beta/android debug pin');
      const bh = t.channels.beta.harmony;
      if (bh.status !== 'pending-development-cert' || bh.certSha256 !== null || bh.certType !== 'development' || bh.debugOnly !== true) {
        failAssert('beta/harmony must stay pending-development-cert');
      }
      return `stable/android=${sa.certSha256.slice(0, 8)}... release; beta/android=${ba.certSha256.slice(0, 8)}... debug; harmony=pending`;
    });
    add('42', 'trust_beta_android_debug_pin_ok', async () => {
      const args = verifyVariant(betaRealCert);
      args[args.indexOf('--trust') + 1] = debugTrustPath;
      const { r, summary } = await expectCli('42', args, 0, 'OK');
      if (!r.json.trustPin || r.json.trustPin.certType !== 'debug' || r.json.trustPin.debugOnly !== true) {
        failAssert('verify result missing debug-only trustPin summary');
      }
      return summary;
    });
    add('43', 'trust_stable_pending_blocks', async () => {
      const args = verifyVariant(stableAndroid);
      args[args.indexOf('--trust') + 1] = debugTrustPath;
      return (await expectCli('43', args, 16, 'TRUST')).summary;
    });
    add('44', 'trust_beta_cert_mismatch_blocks', async () => (await expectCli('44', verifyVariant(betaRealCert), 16, 'TRUST')).summary);
    add('45', 'trust_beta_harmony_pending_blocks', async () => {
      const args = verifyVariant(harmonyBeta);
      args[args.indexOf('--platform') + 1] = 'harmony';
      args[args.indexOf('--trust') + 1] = debugTrustPath;
      return (await expectCli('45', args, 16, 'TRUST')).summary;
    });
    add('46', 'trust_missing_channel_blocks', async () => (await expectCli('46', verifyVariant(internalManifest), 16, 'TRUST')).summary);
    add('47', 'trust_stable_debug_certtype_rejected', async () => {
      const args = verifyVariant(stableAndroid);
      args[args.indexOf('--trust') + 1] = trustStableDebugPath;
      return (await expectCli('47', args, 16, 'TRUST')).summary;
    });
    add('48', 'trust_stable_reuses_debug_pin_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--trust') + 1] = trustStableReuseDebugPath;
      return (await expectCli('48', args, 16, 'TRUST')).summary;
    });
    add('49', 'trust_beta_debugonly_false_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--trust') + 1] = trustBetaNotDebugOnlyPath;
      return (await expectCli('49', args, 16, 'TRUST')).summary;
    });
    add('50', 'trust_unknown_field_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--trust') + 1] = trustUnknownFieldPath;
      return (await expectCli('50', args, 16, 'TRUST')).summary;
    });
    add('51', 'trust_missing_file_io', async () => {
      const args = baseArgs();
      args[args.indexOf('--trust') + 1] = missingTrustPath;
      return (await expectCli('51', args, 3, 'IO')).summary;
    });
    add('52', 'default_trust_path_beta_android_ok', async () => {
      const args = verifyVariant(betaRealCert);
      args.splice(args.indexOf('--trust'), 2);
      const { r, summary } = await expectCli('52', args, 0, 'OK');
      if (!r.json.trustPin || r.json.trustPin.certSha256 !== DEBUG_CERT) failAssert('default trust path did not pin beta/android debug cert');
      return summary;
    });
    add('53', 'package_url_www_host_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = badPkgWwwPath;
      return (await expectCli('53', args, 13, 'URL')).summary;
    });
    add('54', 'package_url_subdomain_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = badPkgSubPath;
      return (await expectCli('54', args, 13, 'URL')).summary;
    });
    add('55', 'package_url_wrong_path_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = badPkgWrongPath;
      return (await expectCli('55', args, 13, 'URL')).summary;
    });
    add('56', 'package_url_platform_mismatch_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = badPkgPlatformPath;
      return (await expectCli('56', args, 13, 'URL')).summary;
    });
    add('57', 'package_url_query_rejected', async () => {
      const args = baseArgs();
      args[args.indexOf('--manifest') + 1] = badPkgQueryPath;
      return (await expectCli('57', args, 13, 'URL')).summary;
    });
    add('58', 'canonical_url_validation_matrix', async () => {
      if (MANIFEST_URL !== 'https://xdownload.cn/ota/mobile/manifest.json') failAssert('MANIFEST_URL mismatch');
      if (SIG_URL !== 'https://xdownload.cn/ota/mobile/manifest.json.sig') failAssert('SIG_URL mismatch');
      if (PUBKEY_URL !== 'https://xdownload.cn/ota/mobile/pubkey.ed25519') failAssert('PUBKEY_URL mismatch');
      const m = validateReadbackUrl(MANIFEST_URL, { kind: 'manifest', allowHosts: ['xdownload.cn'] });
      if (m.href !== MANIFEST_URL) failAssert('canonical manifest URL not accepted');
      const s = validateReadbackUrl(SIG_URL, { kind: 'sig', allowHosts: ['xdownload.cn'] });
      if (s.href !== SIG_URL) failAssert('canonical sig URL not accepted');
      const bad = [
        ['https://www.xdownload.cn/ota/mobile/manifest.json', 'manifest'],
        ['https://cdn.xdownload.cn/ota/mobile/manifest.json', 'manifest'],
        ['http://xdownload.cn/ota/mobile/manifest.json', 'manifest'],
        ['https://xdownload.cn:8443/ota/mobile/manifest.json', 'manifest'],
        ['https://xdownload.cn/ota/mobile/manifest.json?x=1', 'manifest'],
        ['https://xdownload.cn/ota/mobile/manifest.json#frag', 'manifest'],
        ['https://xdownload.cn/ota/mobile/other.json', 'manifest'],
        [SIG_URL, 'manifest'],
        [MANIFEST_URL, 'sig'],
        ['https://user:pass@xdownload.cn/ota/mobile/manifest.json', 'manifest'],
        ['http://127.0.0.1:1/manifest.json', 'manifest'],
      ];
      for (const [u, kind] of bad) expectUrlError(() => validateReadbackUrl(u, { kind }), `reject ${kind} ${u}`);
      expectUrlError(() => validateReadbackUrl(MANIFEST_URL, { allowHosts: ['evil.example'] }), 'reject --allow-host evil.example');
      expectUrlError(() => validateReadbackUrl(MANIFEST_URL, { allowHosts: ['www.xdownload.cn'] }), 'reject --allow-host www.xdownload.cn');
      const loop = validateReadbackUrl('http://127.0.0.1:1/manifest.json', { fixtureLoopback: true });
      if (loop.hostname !== '127.0.0.1') failAssert('fixture loopback URL not accepted');
      return `valid=${MANIFEST_URL} rejected=${bad.length + 2}`;
    });
    add('59', 'readback_www_host_rejected', async () => (await expectCli('59', ['readback', '--url', 'https://www.xdownload.cn/ota/mobile/manifest.json', '--pubkey', keys.pubHex, '--trust', testTrustPath, '--current-version', '1.4.19', '--current-version-code', '1041900', '--platform', 'android', '--abi', 'arm64-v8a'], 13, 'URL')).summary);
    add('60', 'readback_subdomain_host_rejected', async () => (await expectCli('60', ['readback', '--url', 'https://cdn.xdownload.cn/ota/mobile/manifest.json', '--pubkey', keys.pubHex, '--trust', testTrustPath, '--current-version', '1.4.19', '--current-version-code', '1041900', '--platform', 'android', '--abi', 'arm64-v8a'], 13, 'URL')).summary);
    add('61', 'readback_manifest_path_invalid_rejected', async () => (await expectCli('61', ['readback', '--url', 'https://xdownload.cn/ota/mobile/other.json', '--pubkey', keys.pubHex, '--trust', testTrustPath, '--current-version', '1.4.19', '--current-version-code', '1041900', '--platform', 'android', '--abi', 'arm64-v8a'], 13, 'URL')).summary);
    add('62', 'readback_sig_path_invalid_rejected', async () => (await expectCli('62', ['readback', '--url', MANIFEST_URL, '--sig-url', 'https://xdownload.cn/ota/mobile/manifest.sig', '--pubkey', keys.pubHex, '--trust', testTrustPath, '--current-version', '1.4.19', '--current-version-code', '1041900', '--platform', 'android', '--abi', 'arm64-v8a'], 13, 'URL')).summary);
    add('63', 'readback_allow_host_other_rejected', async () => (await expectCli('63', readbackUrlArgs('/manifest.json', ['--allow-host', 'evil.example']), 13, 'URL')).summary);
    add('64', 'readback_allow_host_www_rejected', async () => (await expectCli('64', readbackUrlArgs('/manifest.json', ['--allow-host', 'www.xdownload.cn']), 13, 'URL')).summary);
    add('65', 'readback_loopback_requires_fixture_flag', async () => {
      const args = readbackUrlArgs('/manifest.json');
      args.splice(args.indexOf('--fixture-loopback'), 1);
      return (await expectCli('65', args, 13, 'URL')).summary;
    });
    add('66', 'readback_cross_site_redirect_blocked', async () => (await expectCli('66', readbackUrlArgs('/redirect-cross.json'), 15, 'READBACK')).summary);
    add('67', 'readback_www_redirect_blocked', async () => (await expectCli('67', readbackUrlArgs('/redirect-www.json'), 15, 'READBACK')).summary);
    add('68', 'default_trust_stable_wrong_cert_blocks', async () => {
      // Pending-state blocking is covered by fixture-trust case 43; with the default trust store now
      // pinned, a stable manifest carrying any other certificate (CERT_C) must be rejected.
      const args = verifyVariant(stableAndroid);
      args.splice(args.indexOf('--trust'), 2);
      return (await expectCli('68', args, 16, 'TRUST')).summary;
    });

    // ---- increment 3: default trust store stable/android release pin + harmony pending blocking ----
    add('69', 'default_trust_stable_android_pin_ok', async () => {
      const args = verifyVariant(stablePinnedAndroid);
      args.splice(args.indexOf('--trust'), 2);
      const { r, summary } = await expectCli('69', args, 0, 'OK');
      const tp = r.json.trustPin;
      if (!tp || tp.certSha256 !== stablePin || tp.certType !== 'release' || tp.debugOnly !== false || tp.status !== 'pinned') {
        failAssert('default trust did not pin stable/android release certificate');
      }
      return `${summary}; pin=${tp.certSha256.slice(0, 8)}... release debugOnly=${tp.debugOnly}`;
    });
    add('70', 'default_trust_stable_harmony_pending_blocks', async () => {
      const args = verifyVariant(stableHarmonyPending);
      args[args.indexOf('--platform') + 1] = 'harmony';
      args.splice(args.indexOf('--trust'), 2);
      return (await expectCli('70', args, 16, 'TRUST')).summary;
    });
    add('71', 'default_trust_beta_harmony_pending_blocks', async () => {
      const args = verifyVariant(harmonyBeta);
      args[args.indexOf('--platform') + 1] = 'harmony';
      args.splice(args.indexOf('--trust'), 2);
      return (await expectCli('71', args, 16, 'TRUST')).summary;
    });
    add('72', 'default_trust_stable_android_debug_cert_blocks', async () => {
      const args = verifyVariant(stableDebugAndroid);
      args.splice(args.indexOf('--trust'), 2);
      return (await expectCli('72', args, 16, 'TRUST')).summary;
    });

    // ---- 推进令④ (2026-12-22): pin backfill pending-* → pinned (harmony DER 证书到位即接) ----
    const pinTrustPath = writeJson(dir, 'TEST-ONLY-trust-pin.json', makeTrustStore({
      stableAndroid: trustEntry('pinned', CERT_B, 'release', false),
    }));
    const harmonyDerBytes = Buffer.from('TEST-ONLY synthetic harmony release certificate DER bytes\n', 'utf8');
    const harmonyDerPath = path.join(dir, 'TEST-ONLY-harmony-release.der');
    fs.writeFileSync(harmonyDerPath, harmonyDerBytes);
    const harmonyDerHash = createHash('sha256').update(harmonyDerBytes).digest('hex');
    const pinArgs = (extra = []) => ['pin', '--trust', pinTrustPath, ...extra];
    const pinStableHarmony = ['--channel', 'stable', '--platform', 'harmony', '--cert-sha256', harmonyDerHash,
      '--cert-der', harmonyDerPath, '--source', 'apksigner verify --print-certs TEST-ONLY harmony release (DER certificate SHA-256)'];
    add('73', 'pin_stable_harmony_backfill_ok', async () => {
      const { r, summary } = await expectCli('73', pinArgs(pinStableHarmony), 0, 'OK');
      if (r.json.changed !== true || r.json.status !== 'pinned' || r.json.certSha256 !== harmonyDerHash) {
        failAssert('pin did not backfill stable/harmony to pinned');
      }
      const ck = await expectCli('73b', ['check-trust', '--trust', pinTrustPath], 0, 'OK');
      const sh = ck.r.json.stableHarmony;
      if (!sh || sh.status !== 'pinned' || sh.certSha256 !== harmonyDerHash || sh.certType !== 'release' || sh.debugOnly !== false) {
        failAssert('check-trust did not report pinned stable/harmony after backfill');
      }
      return `${summary}; check-trust stableHarmony=pinned`;
    });
    add('74', 'pin_beta_harmony_development_ok', async () => {
      const { r, summary } = await expectCli('74', pinArgs([
        '--channel', 'beta', '--platform', 'harmony', '--cert-sha256', CERT_C,
        '--source', 'harmony development certificate DER SHA-256 (TEST-ONLY)',
      ]), 0, 'OK');
      if (r.json.changed !== true || r.json.debugOnly !== true || r.json.certType !== 'development') {
        failAssert('pin beta/harmony must keep certType=development debugOnly=true');
      }
      return summary;
    });
    add('75', 'pin_bad_hex_rejected', async () => (await expectCli('75', pinArgs(pinStableHarmony.slice(0, 4).concat(['--cert-sha256', 'zz'.repeat(32), '--cert-der', harmonyDerPath, '--source', 'apksigner DER'])), 8, 'CERT')).summary);
    add('76', 'pin_uppercase_hex_rejected', async () => (await expectCli('76', pinArgs(pinStableHarmony.slice(0, 4).concat(['--cert-sha256', CERT_C.toUpperCase(), '--cert-der', harmonyDerPath, '--source', 'apksigner DER'])), 8, 'CERT')).summary);
    add('77', 'pin_cert_der_mismatch_rejected', async () => (await expectCli('77', pinArgs([
      '--channel', 'stable', '--platform', 'harmony', '--cert-sha256', CERT_A,
      '--cert-der', harmonyDerPath, '--source', 'apksigner DER mismatch probe',
    ]), 8, 'CERT')).summary);
    add('78', 'pin_source_without_der_statement_rejected', async () => (await expectCli('78', pinArgs([
      '--channel', 'stable', '--platform', 'harmony', '--cert-sha256', harmonyDerHash,
      '--source', 'typed by hand, no provenance stated',
    ]), 16, 'TRUST')).summary);
    add('79', 'pin_overwrite_different_cert_refused', async () => {
      await expectCli('79a', pinArgs(pinStableHarmony), 0, 'OK');
      return (await expectCli('79b', pinArgs([
        '--channel', 'stable', '--platform', 'harmony', '--cert-sha256', CERT_A,
        '--source', 'apksigner DER overwrite probe',
      ]), 16, 'TRUST')).summary;
    });
    add('80', 'pin_idempotent_same_cert_ok', async () => {
      const { r, summary } = await expectCli('80', pinArgs(pinStableHarmony), 0, 'OK');
      if (r.json.changed !== false) failAssert('idempotent pin must report changed=false');
      return `${summary}; changed=false`;
    });

    // ---- harm-eng2 (2026-12-22): HAP 证书提取（Node 侧）+ hap-sign-tool 口径 pin 源 ----
    // 合成 HAP 夹具：手拼 STORED-only zip + 手拼 PKCS#7 SignedData DER，零真实证书、零网络。
    const crcTable = (() => {
      const t = new Uint32Array(256);
      for (let n = 0; n < 256; n += 1) {
        let c = n;
        for (let k = 0; k < 8; k += 1) c = (c & 1) ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1);
        t[n] = c >>> 0;
      }
      return t;
    })();
    const crc32 = (buf) => {
      let c = 0xffffffff;
      for (const b of buf) c = crcTable[(c ^ b) & 0xff] ^ (c >>> 8);
      return (c ^ 0xffffffff) >>> 0;
    };
    const derTagLen = (len) => {
      if (len < 0x80) return Buffer.from([len]);
      const bytes = [];
      for (let v = len; v > 0; v = Math.floor(v / 256)) bytes.unshift(v & 0xff);
      return Buffer.concat([Buffer.from([0x80 | bytes.length]), Buffer.from(bytes)]);
    };
    const der = (tag, content) => Buffer.concat([Buffer.from([tag]), derTagLen(content.length), content]);
    const buildZipStore = (entries) => {
      const local = [];
      const central = [];
      let offset = 0;
      for (const e of entries) {
        const nameBuf = Buffer.from(e.name, 'utf8');
        const crc = crc32(e.data);
        const lfh = Buffer.alloc(30);
        lfh.writeUInt32LE(0x04034b50, 0); lfh.writeUInt16LE(0, 4); lfh.writeUInt16LE(0, 6);
        lfh.writeUInt16LE(0, 8); lfh.writeUInt16LE(0, 10); lfh.writeUInt16LE(0, 12);
        lfh.writeUInt32LE(crc, 14); lfh.writeUInt32LE(e.data.length, 18); lfh.writeUInt32LE(e.data.length, 22);
        lfh.writeUInt16LE(nameBuf.length, 26); lfh.writeUInt16LE(0, 28);
        local.push(lfh, nameBuf, e.data);
        const cdh = Buffer.alloc(46);
        cdh.writeUInt32LE(0x02014b50, 0); cdh.writeUInt16LE(0x14, 4); cdh.writeUInt16LE(0, 6);
        cdh.writeUInt16LE(0, 8); cdh.writeUInt16LE(0, 10); cdh.writeUInt16LE(0, 12);
        cdh.writeUInt32LE(crc, 16); cdh.writeUInt32LE(e.data.length, 20); cdh.writeUInt32LE(e.data.length, 24);
        cdh.writeUInt16LE(nameBuf.length, 28); cdh.writeUInt16LE(0, 30); cdh.writeUInt16LE(0, 32);
        cdh.writeUInt16LE(0, 34); cdh.writeUInt16LE(0, 36); cdh.writeUInt32LE(0, 38); cdh.writeUInt32LE(offset, 42);
        central.push(cdh, nameBuf);
        offset += 30 + nameBuf.length + e.data.length;
      }
      const cdStart = offset;
      const cdBuf = Buffer.concat(central);
      const eocd = Buffer.alloc(22);
      eocd.writeUInt32LE(0x06054b50, 0); eocd.writeUInt16LE(0, 4); eocd.writeUInt16LE(0, 6);
      eocd.writeUInt16LE(entries.length, 8); eocd.writeUInt16LE(entries.length, 10);
      eocd.writeUInt32LE(cdBuf.length, 12); eocd.writeUInt32LE(cdStart, 16); eocd.writeUInt16LE(0, 20);
      return Buffer.concat([...local, cdBuf, eocd]);
    };
    const certDer1 = der(0x30, Buffer.concat([
      der(0x02, Buffer.from('07')),
      Buffer.from('TEST-ONLY synthetic harmony signing certificate #1'),
    ]));
    const certDer2 = der(0x30, Buffer.concat([
      der(0x02, Buffer.from('08')),
      Buffer.from('TEST-ONLY synthetic harmony CA certificate #2'),
    ]));
    const certDer1Hash = createHash('sha256').update(certDer1).digest('hex');
    const certDerPath = path.join(dir, 'TEST-ONLY-harmony-signing.der');
    fs.writeFileSync(certDerPath, certDer1);
    // PKCS#7 SignedData: ContentInfo{ oid, [0]{ SignedData{ ver, digestAlgs, encapContentInfo, [0]certs, signerInfos } } }
    const pkcs7 = der(0x30, Buffer.concat([
      der(0x06, Buffer.from([0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x07, 0x02])),  // signedData OID
      der(0xa0, der(0x30, Buffer.concat([
        der(0x02, Buffer.from([0x01])),
        der(0x31, Buffer.alloc(0)),                       // digestAlgorithms SET
        der(0x30, Buffer.concat([der(0x06, Buffer.from([0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x07, 0x01]))])),  // encapContentInfo
        der(0xa0, Buffer.concat([certDer1, certDer2])),   // [0] certificates (implicit set)
        der(0x31, Buffer.alloc(0)),                       // signerInfos SET
      ]))),
    ]));
    const hapFixturePath = path.join(dir, 'TEST-ONLY-synthetic.hap');
    fs.writeFileSync(hapFixturePath, buildZipStore([
      { name: 'module.json', data: Buffer.from('{"fake":"TEST-ONLY synthetic HAP"}') },
      { name: 'abc/entry.so', data: Buffer.from('TEST-ONLY synthetic entry bytes') },
      { name: 'META-INF/CERT.RSA', data: pkcs7 },
    ]));
    const hapNoBlockPath = path.join(dir, 'TEST-ONLY-unsigned.hap');
    fs.writeFileSync(hapNoBlockPath, buildZipStore([
      { name: 'module.json', data: Buffer.from('{"fake":"TEST-ONLY unsigned HAP"}') },
    ]));
    const hapNotZipPath = path.join(dir, 'TEST-ONLY-not-zip.hap');
    fs.writeFileSync(hapNotZipPath, Buffer.from('this is definitely not a zip container'));
    add('81', 'hap_cert_extract_synthetic_ok', async () => {
      const { r, summary } = await expectCli('81', ['hap-cert', '--hap', hapFixturePath], 0, 'OK');
      if (r.json.certSha256 !== certDer1Hash) failAssert('synthetic HAP cert sha mismatch');
      if (r.json.sigBlocks.length !== 1 || r.json.sigBlocks[0].entry !== 'META-INF/CERT.RSA' || r.json.sigBlocks[0].certCount !== 2) {
        failAssert('synthetic HAP sig block identity mismatch');
      }
      return `${summary}; certSha256=${certDer1Hash.slice(0, 12)} certs=2`;
    });
    add('82', 'hap_cert_expect_sha_mismatch_rejected', async () => (await expectCli('82', ['hap-cert', '--hap', hapFixturePath, '--expect-sha256', '00'.repeat(32)], 8, 'CERT')).summary);
    add('83', 'hap_cert_expect_sha_match_ok', async () => (await expectCli('83', ['hap-cert', '--hap', hapFixturePath, '--expect-sha256', certDer1Hash], 0, 'OK')).summary);
    add('84', 'hap_cert_not_zip_rejected', async () => (await expectCli('84', ['hap-cert', '--hap', hapNotZipPath], 3, 'IO')).summary);
    add('85', 'hap_cert_unsigned_no_sigblock_rejected', async () => (await expectCli('85', ['hap-cert', '--hap', hapNoBlockPath], 8, 'CERT')).summary);
    add('86', 'pin_beta_harmony_from_hap_sign_tool_ok', async () => {
      // 独立夹具：74 号已把共用 pinTrustPath 的 beta/harmony pin 到 CERT_C，此处不复用。
      const pinTrustPath2 = writeJson(dir, 'TEST-ONLY-trust-pin-hap.json', makeTrustStore({
        stableAndroid: trustEntry('pinned', CERT_B, 'release', false),
      }));
      const { r, summary } = await expectCli('86', ['pin', '--trust', pinTrustPath2,
        '--channel', 'beta', '--platform', 'harmony', '--cert-sha256', certDer1Hash,
        '--cert-der', certDerPath,
        '--source', 'hap-sign-tool verify-app: DER certificate SHA-256 extracted from TEST-ONLY synthetic HAP via ota-tool hap-cert',
      ], 0, 'OK');
      if (r.json.changed !== true || r.json.status !== 'pinned' || r.json.certSha256 !== certDer1Hash || r.json.debugOnly !== true) {
        failAssert('pin beta/harmony from hap-sign-tool source must backfill with debugOnly=true');
      }
      return `${summary}; beta/harmony pinned via hap-sign-tool source (DER recompute matched)`;
    });

    lines.push('OTA-SELFTEST start (TEST-ONLY ephemeral Ed25519 keys; production private keys never read)');
    for (const c of cases) {
      try {
        const note = await c.fn();
        passed += 1;
        lines.push(`PASS ${c.id} ${c.name} ${note}`);
      } catch (e) {
        failed += 1;
        lines.push(`FAIL ${c.id} ${c.name} ${e && e.message ? e.message : 'failed'}`);
      }
    }
    lines.push(`OTA-SELFTEST=${failed === 0 ? 'PASS' : 'FAIL'} total=${cases.length} pass=${passed} failed=${failed}`);
  } catch (e) {
    failed += 1;
    lines.push('OTA-SELFTEST start (TEST-ONLY ephemeral Ed25519 keys; production private keys never read)');
    lines.push(`FAIL setup ${e && e.message ? e.message : 'failed'}`);
    lines.push(`OTA-SELFTEST=FAIL total=${cases.length} pass=${passed} failed=${failed}`);
  } finally {
    if (server) await new Promise((resolve) => server.close(resolve));
    if (dir) {
      const real = fs.realpathSync(dir);
      const tmpReal = fs.realpathSync(os.tmpdir());
      if (path.dirname(real) === tmpReal && path.basename(real).startsWith('xd-ota-selftest-')) {
        fs.rmSync(real, { recursive: true, force: true });
      }
    }
  }

  if (logPath) fs.writeFileSync(logPath, `${lines.join('\n')}\n`, 'utf8');
  return { ok: failed === 0, total: cases.length, passed, failed, lines };
}

const isDirect = process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isDirect) {
  runSelftest().then((r) => {
    process.stdout.write(`${r.lines.join('\n')}\n`);
    process.exitCode = r.ok ? 0 : 1;
  }).catch(() => {
    process.stdout.write('OTA-SELFTEST=FAIL setup exception\n');
    process.exitCode = 1;
  });
}

// HAP signing-certificate extraction (Node-only, pure parsing, no execution).
// 口径对齐 Android apksigner verify --print-certs：输出的是“签名证书 DER 的 SHA-256”
// （小写 64-hex），不是 PEM 文件哈希、不是整包哈希。
// HAP 容器 = ZIP；签名块位于 META-INF/<name>.RSA/.DSA/.EC（PKCS#7 SignedData，STORED 存储）。
// 本模块只读文件字节：找 EOCD → 中央目录 → 定位签名块 → 解析 PKCS#7 → 逐张证书 DER SHA-256。
// 约束：仅支持 STORED（zip method 0）签名块（HarmonyOS 签名工具输出即如此）；deflate 条目
// 一律跳过并计数为 skippedCompressed。仅本地静态解析，零网络、零执行。
// 合成 HAP 夹具（selftest.mjs 内手拼 zip+DER）覆盖正向/反向用例；真实 HAP 的 pin 回填
// 仍走 ota-tool.mjs `pin`（--cert-der 复算校验），本模块只负责“从 HAP 里把 DER 提出来”。

import fs from 'node:fs';
import { createHash } from 'node:crypto';

const EOCD_SIG = 0x06054b50;
const CD_SIG = 0x02014b50;
const LFH_SIG = 0x04034b50;
const SIG_BLOCK_RE = /^META-INF\/[^/]+\.(RSA|DSA|EC)$/i;

export class HapCertError extends Error {
  constructor(code, message) {
    super(message);
    this.name = 'HapCertError';
    this.code = code;
  }
}

function fail(code, message) {
  throw new HapCertError(code, message);
}

// ---------- minimal ZIP central-directory reader (stored entries only) ----------
function findEocd(buf) {
  // Scan backwards for EOCD; take the LAST plausible record (comment must fit in file).
  for (let i = buf.length - 22; i >= 0; i -= 1) {
    if (buf.readUInt32LE(i) !== EOCD_SIG) continue;
    const commentLen = buf.readUInt16LE(i + 20);
    if (i + 22 + commentLen === buf.length) return i;
  }
  fail('IO', 'not a ZIP container (EOCD not found); HAP must be a zip archive');
  return -1;
}

export function readZipEntries(buf) {
  const eocd = findEocd(buf);
  const count = buf.readUInt16LE(eocd + 10);
  let off = buf.readUInt32LE(eocd + 16);
  const entries = [];
  for (let n = 0; n < count; n += 1) {
    if (off + 46 > buf.length || buf.readUInt32LE(off) !== CD_SIG) {
      fail('IO', `corrupt central directory at offset ${off}`);
    }
    const method = buf.readUInt16LE(off + 10);
    const compSize = buf.readUInt32LE(off + 20);
    const nameLen = buf.readUInt16LE(off + 28);
    const extraLen = buf.readUInt16LE(off + 30);
    const commentLen = buf.readUInt16LE(off + 32);
    const localOff = buf.readUInt32LE(off + 42);
    const name = buf.subarray(off + 46, off + 46 + nameLen).toString('utf8');
    entries.push({ name, method, compSize, localOff });
    off += 46 + nameLen + extraLen + commentLen;
  }
  return entries;
}

function readStoredEntry(buf, entry) {
  const { localOff, compSize, name } = entry;
  if (localOff + 30 > buf.length || buf.readUInt32LE(localOff) !== LFH_SIG) {
    fail('IO', `corrupt local header for ${name}`);
  }
  const nameLen = buf.readUInt16LE(localOff + 26);
  const extraLen = buf.readUInt16LE(localOff + 28);
  const start = localOff + 30 + nameLen + extraLen;
  if (start + compSize > buf.length) fail('IO', `truncated entry data for ${name}`);
  return buf.subarray(start, start + compSize);
}

// ---------- minimal DER TLV walker (well-formed input assumed; hostile bytes fail closed) ----------
function tlv(buf, off) {
  if (off + 2 > buf.length) fail('IO', 'DER truncated (header)');
  const tag = buf[off];
  let len = buf[off + 1];
  let content = off + 2;
  if (len & 0x80) {
    const n = len & 0x7f;
    if (n === 0 || n > 4 || off + 2 + n > buf.length) fail('IO', 'DER invalid long-form length');
    len = 0;
    for (let i = 0; i < n; i += 1) len = len * 256 + buf[content + i];
    content += n;
  }
  const end = content + len;
  if (end > buf.length) fail('IO', 'DER truncated (content)');
  return { tag, start: off, content, end };
}

function children(buf, node) {
  const list = [];
  let p = node.content;
  while (p < node.end) {
    const c = tlv(buf, p);
    list.push(c);
    p = c.end;
  }
  return list;
}

// PKCS#7 ContentInfo → [0] EXPLICIT SignedData → certificates [0] (implicit CertificateSet)
function extractCertificatesFromPkcs7(block) {
  const ci = tlv(block, 0);
  if (ci.tag !== 0x30) fail('IO', 'PKCS#7: ContentInfo SEQUENCE expected');
  const ciKids = children(block, ci);
  const explicit = ciKids.find((c) => c.tag === 0xa0);
  if (!explicit) fail('IO', 'PKCS#7: [0] SignedData wrapper missing');
  const sd = tlv(block, explicit.content);
  if (sd.tag !== 0x30) fail('IO', 'PKCS#7: SignedData SEQUENCE expected');
  const sdKids = children(block, sd);
  const certsSet = sdKids.find((c) => c.tag === 0xa0);
  if (!certsSet) fail('CERT', 'PKCS#7: certificates [0] absent from SignedData');
  return children(block, certsSet).map((c) => block.subarray(c.start, c.end));
}

// ---------- public API ----------
// Returns { hapSha256, sigBlocks: [{ entry, certCount, certSha256 }], skippedCompressed }
// certSha256 = SHA-256 of the FIRST certificate DER in the block (signing cert in our builds).
export function inspectHapSigningCerts(hapPath) {
  if (typeof hapPath !== 'string' || hapPath.length === 0) fail('USAGE', 'HAP path is required');
  let buf;
  try {
    const st = fs.statSync(hapPath);
    if (!st.isFile()) fail('IO', 'HAP path is not a regular file');
    buf = fs.readFileSync(hapPath);
  } catch (e) {
    if (e instanceof HapCertError) throw e;
    fail('IO', `cannot read HAP (${e.code || 'error'})`);
  }
  if (buf.length < 4 || buf.readUInt32LE(0) !== 0x04034b50) {
    fail('IO', 'not a ZIP container (missing local header signature)');
  }
  const entries = readZipEntries(buf);
  const blocks = [];
  let skippedCompressed = 0;
  for (const e of entries) {
    if (!SIG_BLOCK_RE.test(e.name)) continue;
    if (e.method !== 0) { skippedCompressed += 1; continue; }
    const block = readStoredEntry(buf, e);
    const certs = extractCertificatesFromPkcs7(block);
    if (certs.length === 0) fail('CERT', `signature block ${e.name} carries no certificate`);
    blocks.push({
      entry: e.name,
      certCount: certs.length,
      certSha256: createHash('sha256').update(certs[0]).digest('hex'),
    });
  }
  if (blocks.length === 0) {
    fail('CERT', 'no META-INF/*.RSA|.DSA|.EC signature block found in HAP (unsigned or layout changed)');
  }
  return {
    hapSha256: createHash('sha256').update(buf).digest('hex'),
    sigBlocks: blocks,
    skippedCompressed,
  };
}

export function firstHapCertSha256(inspectResult) {
  return inspectResult.sigBlocks[0].certSha256;
}

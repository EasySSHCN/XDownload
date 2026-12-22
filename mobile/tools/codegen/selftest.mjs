#!/usr/bin/env node
// Selftest for mobile/tools/codegen — v1/v2 emit 能力面与冻结零差异验证。
// 零依赖，仅 Node.js 内置模块；不写仓库 dist，临时目录演练后清理。exit 0=PASS。
import { mkdtempSync, rmSync, readdirSync, readFileSync, existsSync, statSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, dirname, resolve } from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const repo = resolve(here, '../../..');
const gen = join(here, 'generate.mjs');
const tmp = mkdtempSync(join(tmpdir(), 'xd-codegen-selftest-'));
let fail = 0;
const F = (msg) => { fail += 1; console.error(`[F] ${msg}`); };

function runGen(args) {
  execFileSync(process.execPath, [gen, ...args], { cwd: repo, stdio: 'pipe' });
}

function walk(root) {
  const out = [];
  const visit = (dir) => {
    for (const name of readdirSync(dir).sort()) {
      const abs = join(dir, name);
      if (statSync(abs).isDirectory()) visit(abs);
      else out.push(abs);
    }
  };
  visit(root);
  return out;
}

function dirEqual(a, b) {
  const fa = walk(a), fb = walk(b);
  if (fa.length !== fb.length) return false;
  for (let i = 0; i < fa.length; i += 1) {
    if (fa[i].slice(a.length) !== fb[i].slice(b.length)) return false;
    if (!readFileSync(fa[i]).equals(readFileSync(fb[i]))) return false;
  }
  return true;
}

try {
  const v1Out = join(tmp, 'v1');
  const v2Out = join(tmp, 'v2');
  const v2Out2 = join(tmp, 'v2-b');
  runGen(['--contract', 'v1', '--out', v1Out]);
  runGen(['--contract', 'v2', '--out', v2Out]);
  runGen(['--contract', 'v2', '--out', v2Out2]);

  // [1] v1 重生成与仓库冻结归档逐字节零差异
  if (!dirEqual(v1Out, resolve(repo, 'mobile/contracts/generated'))) F('v1 output differs from frozen generated/');
  // [2] v2 GENERATED.md：v2 schema/errors 渲染齐全
  const md = readFileSync(join(v2Out, 'GENERATED.md'), 'utf8');
  if (!md.includes('## v2 错误码（schema/errors 渲染）')) F('v2 error-code section missing');
  if (!md.includes('| `E_CHECKSUM_MISMATCH` | `false` |') && !/\| `E_CHECKSUM_MISMATCH` \| `(true|false)` \|/.test(md)) F('v2 error table lacks E_CHECKSUM_MISMATCH row');
  if (!md.includes('取自 errors.v2.json')) F('v2 ErrorCode note not sourced from errors.v2.json');
  if (md.includes('取自 errors.json）')) F('v2 ErrorCode note still references v1 errors.json');
  if (md.includes('## P4 扩展')) F('v2 md leaked v1/P4 scope section');
  if (!md.includes('task.selectFiles') || !md.includes('url.probe')) F('v2 md missing v2-only methods');
  // [3] v1 GENERATED.md：不含 v2 专属节
  const md1 = readFileSync(join(v1Out, 'GENERATED.md'), 'utf8');
  if (md1.includes('v2 错误码')) F('v1 md leaked v2 error-code section');
  if (!md1.includes('取自 errors.json')) F('v1 ErrorCode note missing errors.json reference');
  // [4] 确定性：v2 两次生成逐目录一致
  if (!dirEqual(v2Out, v2Out2)) F('v2 generation not deterministic');
  // [5] 生成面文件数一致（Kotlin 4 + ArkTS 4 + GENERATED.md）
  if (walk(v1Out).length !== 9 || walk(v2Out).length !== 9) F('generated file count mismatch (expected 9)');
} finally {
  rmSync(tmp, { recursive: true, force: true });
}
console.log(`CODEGEN-SELFTEST result=${fail === 0 ? 'PASS' : 'FAIL'} fail=${fail}`);
process.exit(fail === 0 ? 0 : 1);

#!/usr/bin/env node
/**
 * beta-obs-collect.mjs — Beta 期报障归档采集（Host-only，无真机、无网络）。
 *
 * 输入：分类(O1-O7) + 现象描述 + 设备 API 级 + 截图路径（可选，逗号分隔）。
 * 输出：按 beta-obs 目录结构生成归档条目 md（O1..O7/<日期>-<slug>.md）+ 更新 INDEX.md。
 *
 * 默认归档根：mobile/docs/p2/beta-obs（与 beta-obs-init.ps1 骨架一致）。
 * 用法：
 *   node beta-obs-collect.mjs --cat O5 --desc "队列 pending 丢任务" --api 31 [--device "Mate40 EMUI"] [--shots "a.png,b.png"] [--root <dir>]
 * 自测：
 *   node beta-obs-collect.mjs --selftest   （三条样例断言，exit 0=PASS）
 */
import { mkdirSync, writeFileSync, readFileSync, existsSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const CATS = ['O1', 'O2', 'O3', 'O4', 'O5', 'O6', 'O7'];
const CAT_DIFF = {
  O1: 'dataSync 6h/24h 配额',
  O2: 'dataSync onTimeout 行为',
  O3: '开机自启后 FGS 限制',
  O4: 'POST_NOTIFICATIONS 运行时授权差异',
  O5: 'EMUI provider is_pending 静默丢弃',
  O6: 'SAF 持久授权撤销',
  O7: 'fixture 响应异常（A04-4）',
};

function parseArgs(argv) {
  const a = {};
  for (let i = 0; i < argv.length; i++) {
    const t = argv[i];
    if (t === '--selftest') { a.selftest = true; continue; }
    if (t.startsWith('--')) { a[t.slice(2)] = argv[++i] ?? ''; }
  }
  return a;
}

function slugify(text) {
  return text.replace(/\s+/g, '-').replace(/[^\p{L}\p{N}\-_]/gu, '').slice(0, 40) || 'issue';
}

function collect(a) {
  const errors = [];
  if (!CATS.includes(a.cat)) errors.push(`--cat 必须为 ${CATS.join('/')}，得到 "${a.cat}"`);
  if (!a.desc || !a.desc.trim()) errors.push('--desc（现象）必填');
  if (!a.api) errors.push('--api（设备 API 级）必填');
  if (errors.length) return { ok: false, errors };

  const root = a.root || join(fileURLToPath(new URL('.', import.meta.url)), '..', 'docs', 'p2', 'beta-obs');
  const now = new Date();
  const date = now.toISOString().slice(0, 10);
  const hhmm = now.toTimeString().slice(0, 5).replace(':', '');
  const dir = join(root, a.cat);
  mkdirSync(dir, { recursive: true });
  const file = `${date}-${hhmm}-${slugify(a.desc)}.md`;
  const shots = (a.shots || '').split(',').map(s => s.trim()).filter(Boolean);
  const body = [
    `# Beta 报障条目 ${a.cat} — ${date} ${hhmm}`,
    '',
    `- 分类：${a.cat}（${CAT_DIFF[a.cat]}）`,
    `- 设备/API 级：${a.api}${a.device ? `（${a.device}）` : ''}`,
    `- 现象：${a.desc.trim()}`,
    `- 证据：${shots.length ? shots.map(s => `\`${s}\``).join('、') : '（无截图/日志路径）'}`,
    '- 判定：（待定）',
    '- 处置：（待定）',
    '',
    '> 处置纪律：功能级问题 → 修复+回归后才能进 Release；证据留在本目录，不放设备。',
    '',
  ].join('\n');
  writeFileSync(join(dir, file), body, 'utf8');

  const indexPath = join(root, 'INDEX.md');
  const row = `| ${date} ${hhmm} | ${a.cat} | ${a.api} | ${a.desc.trim()} | ${a.cat}/${file} |`;
  let idx;
  if (existsSync(indexPath)) {
    idx = readFileSync(indexPath, 'utf8');
    if (!idx.includes('## 报障条目')) {
      idx = idx.replace(/\s*$/, '') + '\n\n## 报障条目\n\n| 时间 | 分类 | API 级 | 现象 | 条目 |\n|---|---|---|---|---|\n';
    }
  } else {
    idx = [
      '# Beta 期 API 差异观测归档（O1-O7）',
      '',
      '- 来源：mobile/docs/p2/beta-obs-list-20261222.md（A-04 降级口径）',
      '- 报障输入：分类 O1-O7 + 现象 + 设备 API 级 + 截图路径（由 beta-obs-collect.mjs 归集）。',
      '',
      '## 报障条目',
      '',
      '| 时间 | 分类 | API 级 | 现象 | 条目 |',
      '|---|---|---|---|---|',
    ].join('\n') + '\n';
  }
  idx = idx.replace(/\s*$/, '') + '\n' + row + '\n';
  writeFileSync(indexPath, idx, 'utf8');
  return { ok: true, entry: join(dir, file), index: indexPath, row };
}

// —— SelfTest：三条样例断言，exit 0=PASS ——
if (parseArgs(process.argv.slice(2)).selftest) {
  const { mkdtempSync, rmSync, readdirSync } = await import('node:fs');
  const osMod = await import('node:os');
  const tmp = mkdtempSync(join(osMod.tmpdir(), 'xd-beta-obs-collect-'));
  const root = join(tmp, 'beta-obs');
  let fail = 0;
  const cases = [
    { cat: 'O5', desc: '下载队列 pending 入库后被 provider 丢弃', api: '31', device: 'Mate40 EMUI', shots: 'evidence/O5-1.png, evidence/O5-logcat.txt' },
    { cat: 'O4', desc: '拒绝通知权限后 degraded 横幅未出现', api: '33', device: 'Pixel API33', shots: '' },
    { cat: 'O1', desc: '6h 长任务 quota exceeded 反馈', api: '35', device: '', shots: 'evidence/O1-quota.png' },
  ];
  for (const c of cases) {
    const r = collect({ ...c, root });
    if (!r.ok) { fail++; console.error(`[F] collect failed for ${c.cat}: ${r.errors.join('; ')}`); continue; }
    if (!existsSync(r.entry)) { fail++; console.error(`[F] entry missing: ${r.entry}`); }
    if (!readdirSync(join(root, c.cat)).some(f => f.endsWith('.md') && f !== `${c.cat}-record.md`)) { fail++; console.error(`[F] no entry md in ${c.cat}/`); }
    const idx = readFileSync(join(root, 'INDEX.md'), 'utf8');
    if (!idx.includes(`| ${c.cat} | ${c.api} |`)) { fail++; console.error(`[F] INDEX row missing for ${c.cat}`); }
    if (!idx.includes('## 报障条目')) { fail++; console.error('[F] INDEX section missing'); }
  }
  // 参数校验分支：非法分类必须失败
  const bad = collect({ cat: 'O9', desc: 'x', api: '1', root });
  if (bad.ok) { fail++; console.error('[F] invalid cat accepted'); }
  rmSync(tmp, { recursive: true, force: true });
  console.log(`BETA-OBS-COLLECT-SELFTEST result=${fail === 0 ? 'PASS' : 'FAIL'} fail=${fail}`);
  process.exit(fail === 0 ? 0 : 1);
}

const res = collect(parseArgs(process.argv.slice(2)));
if (!res.ok) {
  console.error('BETA-OBS-COLLECT FAIL: ' + res.errors.join('; '));
  process.exit(1);
}
console.log(`BETA-OBS-COLLECT OK entry=${res.entry}`);

#!/usr/bin/env node
// unknown-event.selftest.mjs — runner 未知事件容忍开关自测（W-08 P2 扩展）
// 用法（XDownload 仓库根）：node mobile/tools/contract-runner/unknown-event.selftest.mjs
// 退出码：0 全部通过；1 有失败项。不依赖 Go / 真机 / 网络。

import { spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, '../../..');
const runner = path.join(here, 'runner.mjs');
const adapter = path.join(here, 'adapter-mock.mjs');
const cases = path.join(root, 'mobile/contracts/cases/p1-chain.cases.json');

let checks = 0;
let failures = 0;
function check(name, cond, detail = '') {
  checks += 1;
  if (cond) console.log(`PASS ${name}${detail ? ' — ' + detail : ''}`);
  else {
    failures += 1;
    console.error(`FAIL ${name}${detail ? ' — ' + detail : ''}`);
  }
}

function runRunner(adapterArg, extraArgs = [], env = {}) {
  const r = spawnSync(
    process.execPath,
    [runner, '--cases', cases, '--adapter', adapterArg, ...extraArgs],
    { cwd: root, encoding: 'utf8', env: { ...process.env, ...env }, timeout: 60000 }
  );
  return { code: r.status, out: `${r.stdout || ''}${r.stderr || ''}` };
}

const tmp = mkdtempSync(path.join(tmpdir(), 'xd-unknown-event-'));
try {
  const subAdapter = `node ${adapter}`;
  let res = runRunner('mock');
  check('mock baseline (no unknown event) exit 0', res.code === 0 && /RUNNER PASS/.test(res.out), `exit=${res.code}`);

  res = runRunner(subAdapter);
  check('subprocess adapter baseline exit 0', res.code === 0 && /RUNNER PASS/.test(res.out), `exit=${res.code}`);

  res = runRunner(subAdapter, [], { XD_ADAPTER_INJECT_UNKNOWN: '1' });
  check(
    'unknown event without flag -> exit 1 (hard fail)',
    res.code === 1 && /not in enum/.test(res.out),
    `exit=${res.code} hasNotInEnum=${/not in enum/.test(res.out)}`
  );

  const jsonOut = path.join(tmp, 'unknown.json');
  res = runRunner(subAdapter, ['--ignore-unknown-events', '--json-out', jsonOut], {
    XD_ADAPTER_INJECT_UNKNOWN: '1'
  });
  let parsed = null;
  try {
    parsed = JSON.parse(readFileSync(jsonOut, 'utf8'));
  } catch {
    parsed = null;
  }
  check(
    '--ignore-unknown-events -> exit 0, count=1, seq 1..10 contiguous',
    res.code === 0 &&
      /RUNNER PASS/.test(res.out) &&
      parsed &&
      parsed.ok === true &&
      parsed.unknownEvents.ignore === true &&
      parsed.unknownEvents.count === 1 &&
      parsed.unknownEvents.events[0].type === 'future.event' &&
      parsed.unknownEvents.events[0].seq === 1 &&
      parsed.seq.values[0] === 1 &&
      parsed.seq.contiguous === true &&
      parsed.seq.values.length === 10,
    `exit=${res.code} count=${parsed ? parsed.unknownEvents.count : 'n/a'} seqLen=${parsed ? parsed.seq.values.length : 'n/a'}`
  );
} finally {
  try {
    rmSync(tmp, { recursive: true, force: true });
  } catch {
    /* ignore */
  }
}

if (failures === 0) {
  console.log(`UNKNOWN-EVENT-SELFTEST PASS checks=${checks} failures=0`);
  process.exit(0);
} else {
  console.error(`UNKNOWN-EVENT-SELFTEST FAIL checks=${checks} failures=${failures}`);
  process.exit(1);
}

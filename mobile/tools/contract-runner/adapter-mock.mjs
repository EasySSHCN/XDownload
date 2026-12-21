#!/usr/bin/env node
// adapter-mock.mjs — 把内置 MOCK 适配器包成 --adapter <cmd> 的 JSONL 子进程协议。
// 仅用于验证 runner 的 <cmd> 适配器通路；不依赖 Go 桥/真实引擎。
//
// 协议（stdin/stdout 每行一个 JSON）：
//   runner -> adapter: {"type":"call","callId":"s02-add","request":{...Request 信封...}}
//   adapter -> runner: {"type":"event","event":{...Event 信封...}}
//                      {"type":"response","callId":"s02-add","response":{...Response 信封...}}
//   runner -> adapter: {"type":"shutdown"}

import readline from 'node:readline';
import { createMockAdapter } from './mock-adapter.mjs';

const adapter = createMockAdapter({});
const write = (obj) => process.stdout.write(JSON.stringify(obj) + '\n');

// 测试开关：XD_ADAPTER_INJECT_UNKNOWN=1 时先发一条契约外的未知事件（seq=1），
// MOCK 自身事件 seq 顺延 1（2..N+1），用于验证 runner 的 --ignore-unknown-events 与 seq 连续性。
const injectUnknown = process.env.XD_ADAPTER_INJECT_UNKNOWN === '1';
if (injectUnknown) {
  write({ type: 'event', event: { v: 1, seq: 1, ts: 1766112345, type: 'future.event', data: { future: true } } });
}

adapter.onEvent((event) => {
  const out = injectUnknown && event && typeof event.seq === 'number' ? { ...event, seq: event.seq + 1 } : event;
  write({ type: 'event', event: out });
});

const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
rl.on('line', async (line) => {
  if (!line.trim()) return;
  let msg;
  try {
    msg = JSON.parse(line);
  } catch (err) {
    write({ type: 'error', message: `bad json: ${err.message}` });
    return;
  }
  if (msg.type === 'shutdown') {
    await adapter.close();
    rl.close();
    process.exit(0);
  }
  if (msg.type !== 'call' || typeof msg.request !== 'object' || msg.request === null) {
    write({ type: 'error', message: 'expected {"type":"call","callId":...,"request":{...}}' });
    return;
  }
  try {
    const response = await adapter.call(msg.request);
    write({ type: 'response', callId: msg.callId, response });
  } catch (err) {
    write({ type: 'error', callId: msg.callId, message: String((err && err.message) || err) });
  }
});
rl.on('close', () => {
  adapter.close();
});

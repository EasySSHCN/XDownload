#!/usr/bin/env node
// runner.mjs — XDownload 手机端契约 runner（P1 起步，零依赖 Node.js 内置模块）
//
// 用法：
//   node mobile/tools/contract-runner/runner.mjs \
//        --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock
//   node mobile/tools/contract-runner/runner.mjs --cases <file> --adapter "node <adapter-cmd>"
//        [--fixture-url URL] [--schema PATH] [--mock-mutate <json>] [--json-out PATH]
//        [--timeout-ms N] [--var key=value] [--verbose]
//
// 退出码：0 = 全部步骤/契约校验/seq 断言通过；1 = 用例失败；2 = 用法/配置错误。
// 契约单一真源：mobile/contracts/engine-api.schema.json（步骤的 schema 钩子用 JSON Pointer 引用）。
// 说明：--adapter mock 是内置内存桩（不代表真实 Go 引擎，不访问网络）；真实引擎 adapter 待下一增量接入。

import { readFileSync, writeFileSync, mkdirSync } from 'node:fs';
import { spawn } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { validateRef } from './schema-lite.mjs';
import { deepEqual, getPath, interpolate } from './util.mjs';
import { createMockAdapter } from './mock-adapter.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const DEFAULT_CASES = path.resolve(here, '../../contracts/cases/p1-chain.cases.json');
const DEFAULT_SCHEMA = path.resolve(here, '../../contracts/engine-api.schema.json');
const DEFAULT_FIXTURE_URL = 'http://127.0.0.1:18080/files/sample.bin?size=65536&seed=7';
const RUNNER_VERSION = 'contract-runner/0.1.0';

function readJsonFile(filePath) {
  // 容忍 Windows 编辑器写入的 UTF-8 BOM
  return JSON.parse(readFileSync(filePath, 'utf8').replace(/^\uFEFF/, ''));
}

function usage() {
  console.log(`Usage: node runner.mjs [options]
  --cases <path>        用例表（默认 ${path.relative(process.cwd(), DEFAULT_CASES)}）
  --adapter <value>     "mock"（默认，内置内存桩）或适配器命令（JSONL 协议，见 README）
  --fixture-url <url>   覆盖 {fixtureUrl} 占位符
  --schema <path>       契约 schema（默认 ${path.relative(process.cwd(), DEFAULT_SCHEMA)}）
  --mock-mutate <path>  仅 --adapter mock：负例注入文件（{"mutations":[...]}）
  --json-out <path>     写出机器可读 JSON 结果
  --timeout-ms <n>      单步默认超时（默认 5000）
  --var key=value       追加/覆盖占位符变量（可重复）
  --ignore-unknown-events 未知事件类型忽略并计数（契约 §10.3；默认硬失败）
  --verbose             打印每步校验细节
  --help`);
}

function parseArgs(argv) {
  const opts = {
    cases: DEFAULT_CASES,
    adapter: 'mock',
    fixtureUrl: null,
    schema: DEFAULT_SCHEMA,
    mockMutate: null,
    jsonOut: null,
    timeoutMs: 5000,
    vars: {},
    ignoreUnknownEvents: false,
    verbose: false
  };
  for (let i = 0; i < argv.length; i += 1) {
    let arg = argv[i];
    let inline = null;
    const eq = arg.indexOf('=');
    if (arg.startsWith('--') && eq > 0) {
      inline = arg.slice(eq + 1);
      arg = arg.slice(0, eq);
    }
    const take = () => {
      if (inline !== null) return inline;
      if (i + 1 >= argv.length) throw new Error(`missing value for ${arg}`);
      i += 1;
      return argv[i];
    };
    switch (arg) {
      case '--help':
      case '-h':
        return { help: true };
      case '--cases':
        opts.cases = path.resolve(take());
        break;
      case '--adapter':
        opts.adapter = take();
        break;
      case '--fixture-url':
        opts.fixtureUrl = take();
        break;
      case '--schema':
        opts.schema = path.resolve(take());
        break;
      case '--mock-mutate':
        opts.mockMutate = path.resolve(take());
        break;
      case '--json-out':
        opts.jsonOut = path.resolve(take());
        break;
      case '--timeout-ms': {
        const raw = take();
        if (!/^\d+$/.test(raw) || Number(raw) < 1 || Number(raw) > 30000) {
          throw new Error('--timeout-ms expects 1..30000');
        }
        opts.timeoutMs = Number(raw);
        break;
      }
      case '--var': {
        const raw = take();
        const idx = raw.indexOf('=');
        if (idx <= 0) throw new Error('--var expects key=value');
        opts.vars[raw.slice(0, idx)] = raw.slice(idx + 1);
        break;
      }
      case '--ignore-unknown-events':
        opts.ignoreUnknownEvents = true;
        break;
      case '--verbose':
        opts.verbose = true;
        break;
      default:
        throw new Error(`unknown argument: ${arg}`);
    }
  }
  if (!opts.adapter || !opts.adapter.trim()) throw new Error('--adapter expects "mock" or a command');
  return opts;
}

function validateCases(cases) {
  if (!cases || typeof cases !== 'object') throw new Error('cases file must be a JSON object');
  if (cases.contractVersion !== undefined && cases.contractVersion !== 1 && cases.contractVersion !== 2) {
    throw new Error(`cases.contractVersion must be 1 or 2 (got ${JSON.stringify(cases.contractVersion)})`);
  }
  if (!Array.isArray(cases.steps) || cases.steps.length === 0) throw new Error('cases.steps must be a non-empty array');
  const ids = new Set();
  for (const step of cases.steps) {
    if (!step || typeof step !== 'object') throw new Error('each step must be an object');
    if (typeof step.id !== 'string' || step.id.length === 0) throw new Error('each step needs a non-empty string id');
    if (ids.has(step.id)) throw new Error(`duplicate step id: ${step.id}`);
    ids.add(step.id);
    if (step.kind !== 'call' && step.kind !== 'expectEvent') {
      throw new Error(`step ${step.id}: kind must be "call" or "expectEvent"`);
    }
    if (step.kind === 'call' && (typeof step.method !== 'string' || !step.method)) {
      throw new Error(`step ${step.id}: call step needs method`);
    }
    if (step.kind === 'expectEvent' && (typeof step.event !== 'string' || !step.event)) {
      throw new Error(`step ${step.id}: expectEvent step needs event`);
    }
  }
  if (cases.seq !== undefined && (typeof cases.seq !== 'object' || cases.seq === null)) {
    throw new Error('cases.seq must be an object when present');
  }
}

// ---------- 适配器：--adapter <cmd> 的 JSONL 子进程桥 ----------
// runner -> adapter: {"type":"call","callId":"<stepId>","request":{...Request...}}
// adapter -> runner: {"type":"event","event":{...Event...}}
//                    {"type":"response","callId":"<stepId>","response":{...Response...}}
//                    {"type":"error","callId":"<stepId>","message":"..."}
// runner -> adapter: {"type":"shutdown"}

function createCmdAdapter(cmd) {
  const child = spawn(cmd, { shell: true, stdio: ['pipe', 'pipe', 'inherit'], windowsHide: true });
  const pending = new Map();
  const listeners = [];
  const protocolErrors = [];
  let buffer = '';
  let exited = false;

  const failPending = (message) => {
    for (const p of pending.values()) p.reject(new Error(message));
    pending.clear();
  };

  child.stdout.setEncoding('utf8');
  child.stdout.on('data', (chunk) => {
    buffer += chunk;
    let idx;
    while ((idx = buffer.indexOf('\n')) >= 0) {
      const line = buffer.slice(0, idx).trim();
      buffer = buffer.slice(idx + 1);
      if (!line) continue;
      let msg;
      try {
        msg = JSON.parse(line);
      } catch {
        protocolErrors.push(`adapter stdout non-JSON line: ${line.slice(0, 160)}`);
        continue;
      }
      if (msg.type === 'event') {
        if (msg.event && typeof msg.event === 'object') {
          for (const cb of listeners) cb(msg.event);
        } else {
          protocolErrors.push('adapter event message missing "event"');
        }
      } else if (msg.type === 'response') {
        const p = pending.get(msg.callId);
        if (!p) {
          protocolErrors.push(`unexpected response for callId=${String(msg.callId)}`);
          continue;
        }
        pending.delete(msg.callId);
        p.resolve(msg.response);
      } else if (msg.type === 'error') {
        const p = msg.callId !== undefined ? pending.get(msg.callId) : null;
        if (p) {
          pending.delete(msg.callId);
          p.reject(new Error(`adapter error: ${String(msg.message)}`));
        } else {
          protocolErrors.push(`adapter error: ${String(msg.message)}`);
        }
      } else {
        protocolErrors.push(`unknown adapter message type=${String(msg.type)}`);
      }
    }
  });
  child.on('error', (err) => {
    exited = true;
    failPending(`adapter spawn error: ${err.message}`);
  });
  child.on('exit', (code, signal) => {
    exited = true;
    if (pending.size > 0) failPending(`adapter exited before response (code=${code}, signal=${signal})`);
  });

  return {
    name: cmd,
    adapterErrors() {
      return protocolErrors.slice();
    },
    onEvent(cb) {
      listeners.push(cb);
      return () => {
        const i = listeners.indexOf(cb);
        if (i >= 0) listeners.splice(i, 1);
      };
    },
    call(request) {
      return new Promise((resolve, reject) => {
        if (exited) {
          reject(new Error('adapter process already exited'));
          return;
        }
        const callId = request.id || `call-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
        pending.set(callId, { resolve, reject });
        try {
          child.stdin.write(`${JSON.stringify({ type: 'call', callId, request })}\n`);
        } catch (err) {
          pending.delete(callId);
          reject(err);
        }
      });
    },
    async close() {
      if (exited) return;
      try {
        child.stdin.write(`${JSON.stringify({ type: 'shutdown' })}\n`);
      } catch {
        /* ignore */
      }
      await new Promise((resolve) => {
        let settled = false;
        const finish = () => {
          if (settled) return;
          settled = true;
          clearTimeout(timer);
          resolve();
        };
        const timer = setTimeout(() => {
          try {
            child.kill();
          } catch {
            /* ignore */
          }
          finish();
        }, 2000);
        child.once('exit', finish);
      });
    }
  };
}

// ---------- 期望表达式求值 ----------

const OP_KEYS = ['eq', 'in', 'matches', 'exists', 'gte', 'lte', 'includes', 'not'];

function isOpObject(v) {
  return (
    v !== null &&
    typeof v === 'object' &&
    !Array.isArray(v) &&
    Object.keys(v).some((k) => OP_KEYS.includes(k))
  );
}

function checkExpectValue(actual, spec) {
  if (isOpObject(spec)) {
    if ('eq' in spec && !deepEqual(actual, spec.eq)) return false;
    if ('in' in spec && !(Array.isArray(spec.in) && spec.in.some((x) => deepEqual(actual, x)))) return false;
    if ('includes' in spec) {
      if (!Array.isArray(actual) || !actual.some((x) => deepEqual(x, spec.includes))) return false;
    }
    if ('matches' in spec) {
      if (typeof actual !== 'string') return false;
      let re;
      try {
        re = new RegExp(spec.matches);
      } catch {
        return false;
      }
      if (!re.test(actual)) return false;
    }
    if ('exists' in spec) {
      const exists = actual !== undefined;
      if (Boolean(spec.exists) !== exists) return false;
    }
    if ('gte' in spec && !(typeof actual === 'number' && actual >= spec.gte)) return false;
    if ('lte' in spec && !(typeof actual === 'number' && actual <= spec.lte)) return false;
    if ('not' in spec && deepEqual(actual, spec.not)) return false;
    return true;
  }
  return deepEqual(actual, spec);
}

function evalExpect(spec, root) {
  const problems = [];
  for (const [expr, expected] of Object.entries(spec || {})) {
    const actual = getPath(root, expr);
    if (!checkExpectValue(actual, expected)) {
      problems.push(`${expr}: expected ${JSON.stringify(expected)} got ${JSON.stringify(actual)}`);
    }
  }
  return { ok: problems.length === 0, problems };
}

function applySave(step, root, vars, where) {
  if (!step.save) return;
  for (const [name, expr] of Object.entries(step.save)) {
    const value = getPath(root, expr);
    if (value === undefined) throw new Error(`${where}: save ${name} path "${expr}" is undefined`);
    vars[name] = value;
  }
}

// ---------- 用例执行器 ----------

class CaseRunner {
  constructor({ cases, schema, adapter, vars, defaultTimeoutMs, adapterLabel, schemaLabel, ignoreUnknownEvents = false }) {
    this.cases = cases;
    this.schema = schema;
    this.defs = schema.$defs || {};
    this.adapter = adapter;
    this.vars = vars;
    this.defaultTimeoutMs = defaultTimeoutMs;
    this.adapterLabel = adapterLabel;
    this.schemaLabel = schemaLabel;
    this.ignoreUnknownEvents = ignoreUnknownEvents === true;

    this.events = [];
    this.seqs = [];
    this.eventBuffer = [];
    this.waitResolvers = new Set();
    this.lastSeq = null;
    this.seqViolations = [];
    this.unknownEventCount = 0;
    this.unknownEvents = [];
    const sp = cases.seq || {};
    this.seqPolicy = {
      first: sp.first !== undefined ? sp.first : 1,
      monotonic: sp.monotonic !== undefined ? sp.monotonic : true,
      contiguous: sp.contiguous !== undefined ? sp.contiguous : true
    };
    this.backgroundErrors = [];
    this.validationChecks = [];
    this.validationCounts = { passed: 0, failed: 0 };
    this.calls = [];
    this.stepRecords = [];
    this.failures = [];

    adapter.onEvent((env) => this.onEvent(env));
  }

  rawCheck(scope, stepId, hook, ref, value, valuePath) {
    let errors;
    try {
      errors = validateRef(value, ref, this.schema, valuePath);
    } catch (err) {
      errors = [`${valuePath}: ${err.message}`];
    }
    const ok = errors.length === 0;
    if (ok) this.validationCounts.passed += 1;
    else this.validationCounts.failed += 1;
    const rec = { scope, stepId, hook, ref, ok, errors: errors.slice(0, 8) };
    this.validationChecks.push(rec);
    return { ok, errors, rec };
  }

  checkStep(stepRec, hook, ref, value, valuePath) {
    const res = this.rawCheck('step', stepRec.id, hook, ref, value, valuePath);
    stepRec.validations.push(res.rec);
    if (this.verbose) {
      const detail = res.ok ? 'PASS' : `FAIL ${res.errors.join('; ')}`;
      console.log(`  [${stepRec.id}] schema ${hook} ${ref} -> ${detail}`);
    }
    return res;
  }

  wake() {
    for (const fn of [...this.waitResolvers]) fn();
  }

  waitSignal(ms) {
    return new Promise((resolve) => {
      let done = false;
      const finish = () => {
        if (done) return;
        done = true;
        clearTimeout(timer);
        this.waitResolvers.delete(finish);
        resolve();
      };
      const timer = setTimeout(finish, Math.max(1, ms));
      this.waitResolvers.add(finish);
    });
  }

  trackSeq(seq, type) {
    if (this.lastSeq === null) {
      if (this.seqPolicy.first !== null && seq !== this.seqPolicy.first) {
        this.seqViolations.push(`first event seq=${seq}, expected ${this.seqPolicy.first}`);
      }
    } else {
      if (this.seqPolicy.monotonic && seq <= this.lastSeq) {
        this.seqViolations.push(`seq not strictly increasing: ${seq} after ${this.lastSeq} (event ${type})`);
      }
      if (this.seqPolicy.contiguous && seq !== this.lastSeq + 1) {
        this.seqViolations.push(`seq not contiguous: ${seq} after ${this.lastSeq} (gap ${seq - this.lastSeq - 1})`);
      }
    }
    this.lastSeq = seq;
    this.seqs.push(seq);
  }

  onEvent(env) {
    if (!env || typeof env !== 'object') {
      this.backgroundErrors.push('adapter emitted a non-object event');
      this.wake();
      return;
    }
    const rawType = typeof env.type === 'string' ? env.type : '';
    const knownType = !!(this.defs.eventData && Object.prototype.hasOwnProperty.call(this.defs.eventData, rawType));
    if (this.ignoreUnknownEvents && rawType !== '' && !knownType) {
      // 契约 §10.3：未知事件类型由客户端忽略并计数；seq 仍纳入连续性统计。
      this.unknownEventCount += 1;
      const seqKnown = Number.isInteger(env.seq);
      this.unknownEvents.push({ type: rawType, seq: seqKnown ? env.seq : null });
      if (seqKnown) this.trackSeq(env.seq, rawType);
      this.wake();
      return;
    }
    const envCheck = this.rawCheck('arrival', null, 'event-envelope', '#/$defs/Event', env, '$');
    let dataCheck = { ok: false, errors: ['event not validated (envelope failed)'] };
    const type = typeof env.type === 'string' ? env.type : '';
    if (envCheck.ok) {
      const hasDef = this.defs.eventData && Object.prototype.hasOwnProperty.call(this.defs.eventData, type);
      if (hasDef) {
        dataCheck = this.rawCheck('arrival', null, 'event-data', `#/$defs/eventData/${type}`, env.data, '$.data');
      } else {
        this.validationCounts.failed += 1;
        const rec = {
          scope: 'arrival',
          stepId: null,
          hook: 'event-data',
          ref: `#/$defs/eventData/${type}`,
          ok: false,
          errors: [`unknown event type ${JSON.stringify(type)} (not in $defs.eventData)`]
        };
        this.validationChecks.push(rec);
        dataCheck = { ok: false, errors: rec.errors };
      }
    }
    if (!envCheck.ok || !dataCheck.ok) {
      const reasons = [...envCheck.errors, ...dataCheck.errors].slice(0, 3).join('; ');
      this.backgroundErrors.push(`event arrival rejected: ${reasons}`);
      this.wake();
      if (this.verbose) console.error(`  [arrival] rejected event: ${reasons}`);
      return;
    }

    this.trackSeq(env.seq, env.type);
    this.events.push(env);
    this.eventBuffer.push(env);
    this.wake();
  }

  withTimeout(promise, ms, label) {
    return new Promise((resolve, reject) => {
      let settled = false;
      const timer = setTimeout(() => {
        if (settled) return;
        settled = true;
        reject(new Error(`${label} timed out after ${ms}ms`));
      }, ms);
      promise.then(
        (value) => {
          if (settled) return;
          settled = true;
          clearTimeout(timer);
          resolve(value);
        },
        (err) => {
          if (settled) return;
          settled = true;
          clearTimeout(timer);
          reject(err);
        }
      );
    });
  }

  async runCallStep(step, stepRec) {
    const method = step.method;
    const params = interpolate(step.params ?? {}, this.vars);
    // v2 用例（cases.contractVersion=2）构造 CallEnvelope（v=2 硬切）；v1 保持既有 v=1 两参信封。
    const request = { v: this.cases.contractVersion ?? 1, id: step.id, method, params };
    if (step.requestTimeoutMs !== undefined) request.timeoutMs = step.requestTimeoutMs;

    const reqRef = (step.schema && step.schema.request) || '#/$defs/Request';
    const reqCheck = this.checkStep(stepRec, 'request', reqRef, request, '$');
    if (!reqCheck.ok) throw new Error(`request schema failed: ${reqCheck.errors.join('; ')}`);

    const timeout = step.timeoutMs ?? this.defaultTimeoutMs;
    const response = await this.withTimeout(
      this.adapter.call(request),
      timeout,
      `call ${method} (${step.id})`
    );
    this.calls.push({ stepId: step.id, method, request, response });

    const respRef = (step.schema && step.schema.response) || '#/$defs/Response';
    const respCheck = this.checkStep(stepRec, 'response', respRef, response, '$');
    if (!respCheck.ok) throw new Error(`response schema failed: ${respCheck.errors.join('; ')}`);

    if (response && response.ok === true) {
      const resultRef = (step.schema && step.schema.result) || `#/$defs/methods/${method}/result`;
      const resultCheck = this.checkStep(stepRec, 'result', resultRef, response.result, '$.result');
      if (!resultCheck.ok) throw new Error(`result schema failed: ${resultCheck.errors.join('; ')}`);
    } else if (!step.allowError) {
      throw new Error(`response ok=false: ${JSON.stringify(response && response.error)}`);
    }

    if (step.expect) {
      const expected = interpolate(step.expect, this.vars);
      const exp = evalExpect(expected, response);
      if (!exp.ok) throw new Error(`expectation failed: ${exp.problems.join('; ')}`);
    }
    if (step.save) applySave(step, response, this.vars, `step ${step.id}`);
  }

  async runEventStep(step, stepRec) {
    const timeout = step.timeoutMs ?? this.defaultTimeoutMs;
    const matchSpec = step.match ? interpolate(step.match, this.vars) : {};
    const deadline = Date.now() + timeout;
    let ev = null;

    while (true) {
      if (this.backgroundErrors.length > 0) {
        throw new Error(`event stream rejected: ${this.backgroundErrors[0]}`);
      }
      const idx = this.eventBuffer.findIndex(
        (e) => e.type === step.event && evalExpect(matchSpec, e).ok
      );
      if (idx >= 0) {
        ev = this.eventBuffer[idx];
        // first-match：丢弃此前的无关/已过期缓冲事件，消费匹配事件
        this.eventBuffer.splice(0, idx + 1);
        break;
      }
      const remain = deadline - Date.now();
      if (remain <= 0) {
        const summary =
          this.eventBuffer
            .map((e) => `${e.type}#${e.seq}${e.data && e.data.task ? `(${e.data.task.state})` : ''}`)
            .join(',') || '<empty>';
        throw new Error(
          `timeout after ${timeout}ms waiting for event=${step.event} match=${JSON.stringify(matchSpec)}; buffered=[${summary}]`
        );
      }
      await this.waitSignal(remain);
    }

    const eventRef = (step.schema && step.schema.event) || '#/$defs/Event';
    const dataRef = (step.schema && step.schema.data) || `#/$defs/eventData/${step.event}`;
    const evCheck = this.checkStep(stepRec, 'event', eventRef, ev, '$');
    const dataCheck = this.checkStep(stepRec, 'data', dataRef, ev.data, '$.data');
    if (!evCheck.ok || !dataCheck.ok) {
      throw new Error(`event schema hooks failed: ${[...evCheck.errors, ...dataCheck.errors].slice(0, 3).join('; ')}`);
    }
    const exp = evalExpect(matchSpec, ev);
    if (!exp.ok) throw new Error(`match failed: ${exp.problems.join('; ')}`);

    stepRec.matchedEvent = { type: ev.type, seq: ev.seq, state: ev.data && ev.data.task ? ev.data.task.state : undefined };
    if (step.save) applySave(step, ev, this.vars, `step ${step.id}`);
  }

  async run() {
    const startedAt = new Date().toISOString();
    const t0 = Date.now();
    const steps = this.cases.steps;

    for (const step of steps) {
      const stepRec = {
        id: step.id,
        kind: step.kind,
        method: step.method ?? null,
        event: step.event ?? null,
        ok: false,
        durationMs: 0,
        validations: [],
        error: null
      };
      this.stepRecords.push(stepRec);
      const st0 = Date.now();
      if (this.verbose) console.log(`STEP ${step.id} (${step.kind}${step.method ? ` ${step.method}` : ''}${step.event ? ` ${step.event}` : ''})`);
      try {
        if (step.kind === 'call') await this.runCallStep(step, stepRec);
        else if (step.kind === 'expectEvent') await this.runEventStep(step, stepRec);
        else throw new Error(`unknown step kind ${step.kind}`);
        stepRec.ok = true;
      } catch (err) {
        stepRec.ok = false;
        stepRec.error = err && err.message ? err.message : String(err);
        this.failures.push({ stepId: step.id, kind: step.kind, message: stepRec.error });
        stepRec.durationMs = Date.now() - st0;
        break;
      }
      stepRec.durationMs = Date.now() - st0;
    }

    if (typeof this.adapter.adapterErrors === 'function') {
      for (const msg of this.adapter.adapterErrors()) {
        this.failures.push({ stepId: '_adapter', kind: 'protocol', message: msg });
      }
    }
    if (this.seqViolations.length > 0) {
      this.failures.push({ stepId: '_seq', kind: 'assertSeq', message: this.seqViolations.join('; ') });
    }

    const allStepsRan = this.stepRecords.length === steps.length;
    const ok = this.failures.length === 0 && allStepsRan && this.stepRecords.every((s) => s.ok);
    const finishedAt = new Date().toISOString();
    const firstOk = !this.seqViolations.some((v) => v.startsWith('first event'));
    const monotonicOk = !this.seqViolations.some((v) => v.startsWith('seq not strictly'));
    const contiguousOk = !this.seqViolations.some((v) => v.startsWith('seq not contiguous'));

    const result = {
      runner: RUNNER_VERSION,
      case: this.cases.name || '(unnamed)',
      description: this.cases.description || null,
      contractVersion: this.cases.contractVersion ?? 1,
      adapter: this.adapterLabel,
      schema: this.schemaLabel,
      fixtureUrl: this.vars.fixtureUrl ?? null,
      startedAt,
      finishedAt,
      durationMs: Date.now() - t0,
      ok,
      exitCode: ok ? 0 : 1,
      stepsTotal: steps.length,
      stepsPassed: this.stepRecords.filter((s) => s.ok).length,
      steps: this.stepRecords,
      calls: this.calls,
      events: this.events,
      seq: {
        policy: this.seqPolicy,
        values: this.seqs,
        firstOk,
        monotonic: monotonicOk,
        contiguous: contiguousOk,
        violations: this.seqViolations
      },
      validations: {
        passed: this.validationCounts.passed,
        failed: this.validationCounts.failed,
        checks: this.validationChecks
      },
      unknownEvents: {
        ignore: this.ignoreUnknownEvents,
        count: this.unknownEventCount,
        events: this.unknownEvents
      },
      failures: this.failures
    };
    return { ok, result };
  }
}

function printSummary(result) {
  const seqFirst = result.seq.values.length ? result.seq.values[0] : '-';
  const seqLast = result.seq.values.length ? result.seq.values[result.seq.values.length - 1] : '-';
  if (result.ok) {
    console.log(
      `RUNNER PASS case=${result.case} adapter=${result.adapter} steps=${result.stepsPassed}/${result.stepsTotal} validations=${result.validations.passed} events=${result.events.length} seq=${seqFirst}..${seqLast} monotonic=${result.seq.monotonic} contiguous=${result.seq.contiguous}`
    );
  } else {
    console.error(
      `RUNNER FAIL case=${result.case} adapter=${result.adapter} steps=${result.stepsPassed}/${result.stepsTotal} validations=${result.validations.passed} failed=${result.validations.failed} events=${result.events.length}`
    );
    if (result.failures.length === 0) {
      console.error('FAIL (no failure record; see JSON result)');
    }
    for (const f of result.failures) {
      console.error(`FAIL step=${f.stepId} kind=${f.kind} ${f.message}`);
    }
  }
}

async function main() {
  let opts;
  try {
    opts = parseArgs(process.argv.slice(2));
  } catch (err) {
    console.error(`RUNNER USAGE ERROR ${err.message}`);
    process.exit(2);
  }
  if (opts.help) {
    usage();
    process.exit(0);
  }

  let cases;
  let schema;
  let mutations = [];
  try {
    cases = readJsonFile(opts.cases);
    schema = readJsonFile(opts.schema);
    validateCases(cases);
    if (opts.mockMutate) {
      const raw = readJsonFile(opts.mockMutate);
      const list = Array.isArray(raw) ? raw : raw && raw.mutations;
      if (!Array.isArray(list)) throw new Error('mock-mutate file must be {"mutations":[...]} or an array');
      mutations = list;
    }
  } catch (err) {
    console.error(`RUNNER CONFIG ERROR ${err.message}`);
    process.exit(2);
  }

  let adapter;
  let adapterLabel;
  if (opts.adapter === 'mock') {
    adapter = createMockAdapter({ mutations, version: cases.contractVersion ?? 1 });
    adapterLabel = mutations.length > 0 ? `mock+mutate(${mutations.length})` : 'mock';
  } else {
    if (opts.mockMutate) {
      console.error('RUNNER CONFIG ERROR --mock-mutate is only valid with --adapter mock');
      process.exit(2);
    }
    adapter = createCmdAdapter(opts.adapter);
    adapterLabel = opts.adapter;
  }

  const vars = {
    ...(cases.vars || {}),
    ...(cases.fixtureUrl !== undefined ? { fixtureUrl: cases.fixtureUrl } : {}),
    ...opts.vars
  };
  if (opts.fixtureUrl !== null) vars.fixtureUrl = opts.fixtureUrl;
  if (vars.fixtureUrl === undefined) vars.fixtureUrl = DEFAULT_FIXTURE_URL;

  const schemaLabel = path.relative(process.cwd(), opts.schema).split(path.sep).join('/') || opts.schema;
  const runner = new CaseRunner({
    cases,
    schema,
    adapter,
    vars,
    defaultTimeoutMs: opts.timeoutMs,
    adapterLabel,
    schemaLabel,
    ignoreUnknownEvents: opts.ignoreUnknownEvents
  });
  runner.verbose = opts.verbose;

  let outcome;
  try {
    outcome = await runner.run();
  } catch (err) {
    console.error(`RUNNER ERROR ${err && err.stack ? err.stack : String(err)}`);
    try {
      await adapter.close();
    } catch {
      /* ignore */
    }
    process.exit(2);
  }

  printSummary(outcome.result);

  if (opts.jsonOut) {
    try {
      mkdirSync(path.dirname(opts.jsonOut), { recursive: true });
      writeFileSync(opts.jsonOut, `${JSON.stringify(outcome.result, null, 2)}\n`, 'utf8');
      console.log(`RUNNER JSON ${opts.jsonOut}`);
    } catch (err) {
      console.error(`RUNNER JSON ERROR ${err.message}`);
    }
  }

  try {
    await adapter.close();
  } catch (err) {
    console.error(`RUNNER CLOSE WARN ${err.message}`);
  }
  process.exit(outcome.ok ? 0 : 1);
}

main();

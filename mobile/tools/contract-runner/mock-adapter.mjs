// mock-adapter.mjs — contract-runner 内置内存桩（MOCK）
//
// 仅用于证明 runner/校验链能跑通；它不是引擎实现，也不访问网络/文件系统。
// v1 行为（version=1，默认）保持与 P1 冻结语义一致，逐字段未改动：
//   engine.start → task.add（connecting→downloading）→ pause（paused）→
//   resume（downloading→completed）→ task.notify。
// v2 行为（options.version=2）：信封 v=2 硬切，实现 W-13 schema v2 的
//   engine.info(v2 caps)、task.add（checksum 4 算法 + limitBps + 显式 kind）、
//   task.get（TaskDetail + connectionList）、task.update（三态 patch 门）、
//   task.selectFiles、task.reorder、settings.get/patch（globalLimitBps →
//   effectiveLimitBps=min(task,global)）、url.probe（E_PROBE_FAILED）与
//   E_CHECKSUM_MISMATCH（scripted mismatch）。`--mock-mutate` 两种模式通用。

import { deepEqual, setPath, deletePath } from './util.mjs';

export function applyMutations(envelope, mutations, target, key) {
  for (const m of mutations || []) {
    if (!m || m.target !== target) continue;
    if (target === 'response' && m.method !== key) continue;
    if (target === 'event' && m.event !== key) continue;
    for (const [p, v] of Object.entries(m.set || {})) {
      setPath(envelope, p, typeof v === 'object' && v !== null ? structuredClone(v) : v);
    }
    for (const p of m.delete || []) deletePath(envelope, p);
  }
  return envelope;
}

const nowSec = () => Math.floor(Date.now() / 1000);

const CHECKSUM_LENGTHS = { md5: 32, sha1: 40, sha256: 64, sha512: 128 };

function fakeChecksumHex(size, seed, algo) {
  // 确定性伪摘要（MOCK 不做真实哈希）：由 size/seed 推导固定长度 hex。
  const len = CHECKSUM_LENGTHS[algo] || 64;
  let h = ((size | 0) * 2654435761 + (seed | 0) * 97) >>> 0;
  let out = '';
  for (let i = 0; i < len; i += 1) {
    h = (h * 16777619 + i + 1) >>> 0;
    out += ((h >>> 5) & 0xf).toString(16);
  }
  return out;
}

function validChecksumSpec(spec) {
  if (!spec || typeof spec !== 'object') return false;
  const len = CHECKSUM_LENGTHS[spec.algo];
  if (!len) return false;
  const e = String(spec.expected || '');
  return e.length === len && /^[0-9a-fA-F]+$/.test(e);
}

const V2_CAPS = [
  'hls', 'http', 'bt', 'magnet', 'ftp',
  'task.selectFiles', 'task.update', 'task.reorder',
  'task.action:retry', 'task.get:detail', 'limit:task', 'url.probe'
];

export function createMockAdapter(options = {}) {
  const mutations = options.mutations || [];
  const version = options.version === 2 ? 2 : 1;
  const startDelayMs = options.startDelayMs ?? 5;
  const progressDelayMs = options.progressDelayMs ?? 15;
  const completeDelayMs = options.completeDelayMs ?? 30;

  const listeners = [];
  const tasks = new Map();
  let taskCounter = 0;
  let seq = 0;
  let engineState = 'stopped';
  let sessionSeq = 1;
  // v2 设置面（SettingsValues 最小键集）
  let settingsRev = 1;
  const settings = {
    defaultTargetRef: 'mediastore:downloads',
    defaultRelDir: '',
    conflict: 'rename',
    maxConcurrent: 4,
    connectionsPerTask: 4,
    globalLimitBps: 0
  };

  const errObj = (code, retryable, detail) => ({ code, retryable, detail });

  function isV2() { return version === 2; }

  function snapshot(task) {
    const base = {
      id: task.id,
      rev: task.rev,
      kind: task.kind,
      state: task.state,
      name: task.name,
      totalBytes: task.totalBytes,
      completedBytes: task.completedBytes,
      speedBps: task.speedBps,
      etaSec: task.etaSec,
      connections: task.connections,
      targetRef: task.targetRef,
      relPath: task.relPath,
      error: task.error,
      createdAt: task.createdAt,
      startedAt: task.startedAt,
      completedAt: task.completedAt
    };
    if (!isV2()) return base;
    // v2 追加可选字段（缺席=默认语义；limitBps=0 表示仅受全局）。
    const limit = task.limitBps ?? 0;
    base.limitBps = limit;
    const eff = (() => {
      const gl = settings.globalLimitBps;
      if (limit > 0 && gl > 0) return Math.min(limit, gl);
      if (limit > 0) return limit;
      if (gl > 0) return gl;
      return 0;
    })();
    if (eff > 0) base.effectiveLimitBps = eff;
    if (task.checksumSpec) {
      base.checksum = {
        algo: task.checksumSpec.algo,
        expected: task.checksumSpec.expected,
        actual: task.checksumActual ?? null,
        status: task.checksumStatus ?? 'pending'
      };
    }
    return base;
  }

  function emit(type, data) {
    seq += 1;
    const envelope = applyMutations(
      { v: version, seq, ts: nowSec(), type, data },
      mutations,
      'event',
      type
    );
    for (const cb of listeners) cb(envelope);
  }

  function emitUpsert(task, changed) {
    emit('task.upsert', { task: snapshot(task), changed });
  }

  function updateTask(task, patch) {
    const prev = snapshot(task);
    Object.assign(task, patch);
    task.rev += 1;
    const next = snapshot(task);
    const changed = [];
    for (const k of Object.keys(next)) {
      if (k === 'rev') continue;
      if (!deepEqual(prev[k], next[k])) changed.push(k);
    }
    if (changed.length === 0) changed.push('rev');
    emitUpsert(task, changed);
  }

  function schedule(task, fn, ms) {
    const t = setTimeout(() => {
      task.timers = task.timers.filter((x) => x !== t);
      fn();
    }, ms);
    task.timers.push(t);
    return t;
  }

  function clearTaskTimers(task) {
    for (const t of task.timers) clearTimeout(t);
    task.timers = [];
  }

  function parseTaskMeta(url, opts) {
    let size = 65536;
    let name = '';
    try {
      const u = new URL(url);
      const last = u.pathname.split('/').filter(Boolean).pop();
      if (last) name = decodeURIComponent(last);
      if (u.searchParams.has('size')) {
        const n = Number(u.searchParams.get('size'));
        if (Number.isSafeInteger(n) && n >= 0) size = n;
      }
    } catch {
      /* 非 URL 字符串在 MOCK 中按默认值处理；schema 只要求非空字符串 */
    }
    if (opts && typeof opts.fileName === 'string' && opts.fileName.length > 0) name = opts.fileName;
    if (!name) name = `download-${taskCounter + 1}.bin`;
    return { size, name };
  }

  function checksumSettle(task) {
    // 下载完成后的一次性校验结算（MOCK scripted）：expected 全 0 = 人为错值 → mismatch。
    const cs = task.checksumSpec;
    if (!cs) return;
    task.checksumActual = fakeChecksumHex(task.totalBytes ?? 0, task.seed ?? 7, cs.algo);
    const mismatch = /^[0]+$/.test(cs.expected);
    task.checksumStatus = mismatch ? 'mismatch' : 'verified';
    return mismatch;
  }

  function createTask(params) {
    const entry = params.urls[0];
    const opts = params.options || {};
    const meta = parseTaskMeta(entry.url, opts);
    taskCounter += 1;
    const id = `task-${String(taskCounter).padStart(4, '0')}`;
    const relDir = typeof opts.relDir === 'string' ? opts.relDir.replace(/\/+$/, '') : '';
    let seed = 7;
    try {
      const u = new URL(entry.url);
      if (u.searchParams.has('seed')) seed = Number(u.searchParams.get('seed')) || 7;
    } catch { /* ignore */ }
    const task = {
      id,
      rev: 1,
      kind: entry.kind || 'http',
      state: 'connecting',
      name: meta.name,
      totalBytes: meta.size,
      completedBytes: 0,
      speedBps: 0,
      etaSec: null,
      connections: opts.connections ?? 1,
      targetRef: opts.targetRef ?? 'mediastore:downloads',
      relPath: relDir ? `${relDir}/${meta.name}` : meta.name,
      error: null,
      createdAt: nowSec(),
      startedAt: null,
      completedAt: null,
      timers: [],
      seed
    };
    if (isV2()) {
      if (opts.limitBps !== undefined) task.limitBps = opts.limitBps;
      if (opts.checksum) {
        task.checksumSpec = {
          algo: opts.checksum.algo,
          expected: String(opts.checksum.expected).toLowerCase()
        };
        task.checksumStatus = 'pending';
        task.checksumActual = null;
      }
      if (opts.startPaused === true) task.state = 'paused';
    }
    tasks.set(id, task);
    emitUpsert(task, ['state']);
    if (task.state !== 'paused') {
      schedule(
        task,
        () => {
          if (task.state !== 'connecting') return;
          updateTask(task, {
            state: 'downloading',
            startedAt: nowSec(),
            speedBps: 4096,
            etaSec: Math.max(1, Math.ceil(task.totalBytes / 4096))
          });
          // v2 脚本化：未 startPaused 的任务在开始下载后自动推进到终态
          // （v1 行为保持不变：p1-chain 依赖 pause/resume 驱动完成）。
          if (isV2()) schedule(task, () => finishTask(task), completeDelayMs);
        },
        startDelayMs
      );
    }
    return task;
  }

  function finishTask(task) {
    if (task.state !== 'downloading') return;
    clearTaskTimers(task);
    if (isV2() && task.checksumSpec) {
      updateTask(task, {
        state: 'verifying',
        speedBps: 0,
        etaSec: null,
        completedBytes: task.totalBytes
      });
      const mismatch = checksumSettle(task);
      if (mismatch) {
        updateTask(task, {
          state: 'failed',
          error: errObj('E_CHECKSUM_MISMATCH', false,
            `checksum mismatch (${task.checksumSpec.algo}): expected ${task.checksumSpec.expected} got ${task.checksumActual}`),
          completedAt: nowSec()
        });
        emit('task.notify', { id: task.id, kind: 'failed', code: 'E_CHECKSUM_MISMATCH' });
        return;
      }
      updateTask(task, {
        state: 'completed',
        completedBytes: task.totalBytes,
        speedBps: 0,
        etaSec: 0,
        completedAt: nowSec()
      });
      emit('task.notify', { id: task.id, kind: 'completed' });
      return;
    }
    updateTask(task, {
      state: 'completed',
      completedBytes: task.totalBytes,
      speedBps: 0,
      etaSec: 0,
      completedAt: nowSec()
    });
    emit('task.notify', { id: task.id, kind: 'completed' });
  }

  function pauseTask(task) {
    if (task.state === 'paused') return { ok: true };
    if (task.state === 'completed' || task.state === 'failed' || task.state === 'verifying') {
      return { ok: false, error: errObj('E_STATE', false, `cannot pause in state ${task.state}`) };
    }
    clearTaskTimers(task);
    updateTask(task, { state: 'paused', speedBps: 0, etaSec: null });
    return { ok: true };
  }

  function resumeTask(task) {
    if (task.state === 'downloading' || task.state === 'waiting' || task.state === 'connecting') return { ok: true };
    if (task.state !== 'paused') {
      return { ok: false, error: errObj('E_STATE', false, `cannot resume in state ${task.state}`) };
    }
    updateTask(task, {
      state: 'downloading',
      speedBps: 8192,
      etaSec: Math.max(1, Math.ceil(task.totalBytes / 8192))
    });
    schedule(
      task,
      () => {
        if (task.state !== 'downloading') return;
        const half = Math.floor(task.totalBytes / 2);
        if (half > task.completedBytes) updateTask(task, { completedBytes: half });
      },
      progressDelayMs
    );
    schedule(task, () => finishTask(task), completeDelayMs);
    return { ok: true };
  }

  function removeTask(task) {
    clearTaskTimers(task);
    tasks.delete(task.id);
    emit('task.removed', { id: task.id });
    return { ok: true };
  }

  function response(method, result) {
    return applyMutations(
      isV2() ? { v: 2, ok: true, result } : { v: 1, ok: true, result },
      mutations,
      'response',
      method
    );
  }

  function errorResponse(method, code, retryable, detail) {
    return applyMutations(
      isV2()
        ? { v: 2, ok: false, error: errObj(code, retryable, detail) }
        : { v: 1, ok: false, error: errObj(code, retryable, detail) },
      mutations,
      'response',
      method
    );
  }

  // ---------- v2 方法实现 ----------

  const RUNNING_STATES = new Set(['connecting', 'downloading', 'verifying']);

  function handleTaskUpdateV2(params) {
    if (engineState !== 'running') return errorResponse('task.update', 'E_STATE', false, 'engine not started');
    const patch = params.patch;
    if (!patch || typeof patch !== 'object' || Array.isArray(patch) || Object.keys(patch).length === 0) {
      return errorResponse('task.update', 'E_INVALID', false, 'patch must be an object with at least one field');
    }
    const task = tasks.get(params.id);
    if (!task) return errorResponse('task.update', 'E_NOT_FOUND', false, `task ${params.id} not found`);
    if (params.rev !== undefined && params.rev !== task.rev) {
      return errorResponse('task.update', 'E_CONFLICT', true, 'task rev mismatch');
    }
    // all-or-nothing：先整体校验（未知键/值域）。
    for (const key of Object.keys(patch)) {
      const val = patch[key];
      switch (key) {
        case 'limitBps':
          if (!Number.isSafeInteger(val) || val < 0) {
            return errorResponse('task.update', 'E_INVALID', false, 'limitBps must be an integer >= 0');
          }
          break;
        case 'connections':
          if (!Number.isSafeInteger(val) || val < 1 || val > 64) {
            return errorResponse('task.update', 'E_INVALID', false, 'connections must be 1..64');
          }
          break;
        case 'checksum': {
          if (task.kind === 'bt' || task.kind === 'magnet') {
            return errorResponse('task.update', 'E_INVALID', false, 'patch.checksum is not allowed for bt/magnet tasks');
          }
          if (!validChecksumSpec(val)) {
            return errorResponse('task.update', 'E_INVALID', false, 'patch.checksum must be {algo, expected} with digest-length hex');
          }
          break;
        }
        case 'headersRef':
        case 'proxyRef':
        case 'fileName':
          if (task.kind === 'bt' || task.kind === 'magnet') {
            return errorResponse('task.update', 'E_INVALID', false, `patch.${key} is not allowed for bt/magnet tasks`);
          }
          if (typeof val !== 'string' || val.length === 0) {
            return errorResponse('task.update', 'E_INVALID', false, `patch.${key} must be a non-empty string`);
          }
          break;
        case 'sourceUrls':
          if (task.kind === 'bt' || task.kind === 'magnet') {
            return errorResponse('task.update', 'E_INVALID', false, 'patch.sourceUrls is not allowed for bt/magnet tasks');
          }
          if (!Array.isArray(val) || val.length === 0 || val.some((u) => typeof u !== 'string' || u.length === 0)) {
            return errorResponse('task.update', 'E_INVALID', false, 'patch.sourceUrls must be a non-empty list of non-empty strings');
          }
          break;
        default:
          return errorResponse('task.update', 'E_INVALID', false, `unknown patch field: ${key}`);
      }
    }
    // 状态门（LEAD 裁定①）：源类字段仅 paused/waiting/failed 可改；running → E_STATE；
    // completed 终态 → E_STATE。limitBps/connections 任何非终态热生效。
    const sourceKeys = ['checksum', 'headersRef', 'proxyRef', 'sourceUrls', 'fileName'];
    const sourceEdit = sourceKeys.some((k) => k in patch);
    if (sourceEdit && task.state === 'completed') {
      return errorResponse('task.update', 'E_STATE', false, 'task is finished; changes are no longer applicable');
    }
    if (sourceEdit && RUNNING_STATES.has(task.state)) {
      return errorResponse('task.update', 'E_STATE', false, 'source/checksum/ref/fileName changes require a paused task');
    }
    // 应用（走 updateTask 的快照 diff 生成 changed）。
    if ('limitBps' in patch) task.limitBps = patch.limitBps;
    if ('connections' in patch) task.connections = patch.connections;
    if ('checksum' in patch) {
      task.checksumSpec = { algo: patch.checksum.algo, expected: patch.checksum.expected.toLowerCase() };
      task.checksumStatus = 'pending';
      task.checksumActual = null;
    }
    updateTask(task, {});
    return response('task.update', { task: snapshot(task) });
  }

  function handleSelectFilesV2(params) {
    if (engineState !== 'running') return errorResponse('task.selectFiles', 'E_STATE', false, 'engine not started');
    const task = tasks.get(params.id);
    if (!task) return errorResponse('task.selectFiles', 'E_NOT_FOUND', false, `task ${params.id} not found`);
    if (task.kind !== 'bt' && task.kind !== 'magnet') {
      return errorResponse('task.selectFiles', 'E_INVALID', false, 'task.selectFiles only applies to bt/magnet tasks');
    }
    const sel = params.selected;
    if (!Array.isArray(sel) || sel.length === 0 || sel.some((n) => !Number.isSafeInteger(n) || n < 0)) {
      return errorResponse('task.selectFiles', 'E_INVALID', false, 'selected must be a non-empty index list');
    }
    if (task.state === 'completed' || task.state === 'failed') {
      return errorResponse('task.selectFiles', 'E_STATE', false, `cannot change selection in state ${task.state}`);
    }
    task.selectedFiles = [...new Set(sel)];
    task.rev += 1;
    emitUpsert(task, ['rev']);
    return response('task.selectFiles', { task: snapshot(task) });
  }

  function handleReorderV2(params) {
    if (engineState !== 'running') return errorResponse('task.reorder', 'E_STATE', false, 'engine not started');
    const task = tasks.get(params.id);
    if (!task) return errorResponse('task.reorder', 'E_NOT_FOUND', false, `task ${params.id} not found`);
    if (task.state !== 'waiting') {
      return errorResponse('task.reorder', 'E_STATE', false, `task.reorder requires a waiting task (got ${task.state})`);
    }
    if (!Number.isSafeInteger(params.toIndex) || params.toIndex < 0) {
      return errorResponse('task.reorder', 'E_INVALID', false, 'toIndex must be >= 0');
    }
    return response('task.reorder', { ok: true });
  }

  function handleTaskGetV2(params) {
    const task = tasks.get(params.id);
    if (!task) return errorResponse('task.get', 'E_NOT_FOUND', false, `task ${params.id} not found`);
    const detail = snapshot(task);
    const include = Array.isArray(params.include) ? params.include : [];
    if (include.includes('connections')) {
      // 连接明细（配置上限 ≠ 明细条数；MOCK：活跃 2 条或上限较小者）。
      const n = Math.max(1, Math.min(2, task.connections));
      detail.connectionList = [];
      for (let i = 0; i < n; i += 1) {
        detail.connectionList.push({
          id: `${task.id}-conn-${i + 1}`,
          remote: '127.0.0.1:18080',
          state: RUNNING_STATES.has(task.state) ? 'active' : 'idle',
          downBps: RUNNING_STATES.has(task.state) ? task.speedBps : 0,
          upBps: 0,
          source: 'fixture'
        });
      }
    }
    return response('task.get', detail);
  }

  function handleUrlProbeV2(params) {
    const url = String(params.url || '');
    if (!url) return errorResponse('url.probe', 'E_INVALID', false, 'url required');
    const lower = url.toLowerCase();
    if (!lower.startsWith('http://') && !lower.startsWith('https://')) {
      return errorResponse('url.probe', 'E_INVALID', false, 'url.probe only supports http/https URLs');
    }
    // scripted 负例：query probe=fail 或回环 1 号端口 → E_PROBE_FAILED（request 阶段）。
    let parsed = null;
    try { parsed = new URL(url); } catch { /* fallthrough */ }
    const forcedFail = (parsed && parsed.searchParams.get('probe') === 'fail') || /:1\//.test(url);
    if (forcedFail) {
      return errorResponse('url.probe', 'E_PROBE_FAILED', true,
        'url.probe failed at request stage: connection refused (credentials redacted)');
    }
    const isHls = lower.includes('.m3u8') || (parsed && parsed.pathname.includes('/hls/'));
    let size = null;
    if (parsed && parsed.searchParams.has('size')) {
      const n = Number(parsed.searchParams.get('size'));
      if (Number.isSafeInteger(n) && n > 0) size = n;
    }
    const last = parsed ? parsed.pathname.split('/').filter(Boolean).pop() : '';
    const result = {
      kind: isHls ? 'hls' : 'http',
      contentType: isHls ? 'application/vnd.apple.mpegurl' : 'application/octet-stream',
      statusCode: 200,
      finalUrl: url,
      totalBytes: size,
      fileNameHint: last ? decodeURIComponent(last) : null,
      probedAt: nowSec()
    };
    return response('url.probe', result);
  }

  function handleSettingsGetV2() {
    return response('settings.get', { rev: settingsRev, values: { ...settings } });
  }

  function handleSettingsPatchV2(params) {
    if (params.rev !== settingsRev) {
      return errorResponse('settings.patch', 'E_CONFLICT', true, 'settings rev mismatch');
    }
    const patch = params.patch || {};
    for (const key of Object.keys(patch)) {
      if (!(key in settings)) {
        return errorResponse('settings.patch', 'E_INVALID', false, `unknown setting: ${key}`);
      }
    }
    Object.assign(settings, patch);
    settingsRev += 1;
    emit('settings.changed', { rev: settingsRev, changed: Object.keys(patch) });
    return response('settings.patch', { rev: settingsRev, values: { ...settings } });
  }

  function handleCallV2(request) {
    const method = request && request.method;
    const params = request && request.params && typeof request.params === 'object' ? request.params : {};
    if (typeof method !== 'string') {
      return errorResponse(String(method), 'E_INVALID', false, 'missing method');
    }
    switch (method) {
      case 'engine.start': {
        if (engineState !== 'running') {
          engineState = 'running';
          emit('engine.state', { state: 'running' });
        }
        return response(method, { state: 'running' });
      }
      case 'engine.stop': {
        if (engineState !== 'stopped') {
          for (const t of tasks.values()) clearTaskTimers(t);
          engineState = 'stopped';
          emit('engine.state', { state: 'stopped' });
        }
        return response(method, { state: 'stopped' });
      }
      case 'engine.info': {
        return response(method, {
          version: 'mock-0.0.0',
          abi: 1,
          caps: V2_CAPS,
          sessionSeq,
          contractVersion: 2,
          minClientVersion: 2
        });
      }
      case 'task.add': {
        if (engineState !== 'running') return errorResponse(method, 'E_STATE', false, 'engine not started');
        if (!Array.isArray(params.urls) || params.urls.length === 0) {
          return errorResponse(method, 'E_INVALID', false, 'urls must be non-empty');
        }
        const opts = params.options || {};
        if (opts.checksum !== undefined && !validChecksumSpec(opts.checksum)) {
          return errorResponse(method, 'E_INVALID', false,
            'options.checksum must be {algo, expected} with digest-length hex for md5|sha1|sha256|sha512');
        }
        if (opts.limitBps !== undefined && (!Number.isSafeInteger(opts.limitBps) || opts.limitBps < 0)) {
          return errorResponse(method, 'E_INVALID', false, 'options.limitBps must be an integer >= 0');
        }
        if (opts.selectedFiles !== undefined) {
          const kind = params.urls[0].kind;
          if (kind !== 'bt' && kind !== 'magnet') {
            return errorResponse(method, 'E_INVALID', false, 'options.selectedFiles only applies to bt/magnet tasks');
          }
        }
        const task = createTask(params);
        return response(method, {
          tasks: [{ id: task.id, state: task.state, name: task.name, kind: task.kind }]
        });
      }
      case 'task.get':
        return handleTaskGetV2(params);
      case 'task.update':
        return handleTaskUpdateV2(params);
      case 'task.selectFiles':
        return handleSelectFilesV2(params);
      case 'task.reorder':
        return handleReorderV2(params);
      case 'url.probe':
        return handleUrlProbeV2(params);
      case 'settings.get':
        return handleSettingsGetV2();
      case 'settings.patch':
        return handleSettingsPatchV2(params);
      case 'task.action': {
        if (engineState !== 'running') return errorResponse(method, 'E_STATE', false, 'engine not started');
        const results = [];
        for (const id of Array.isArray(params.ids) ? params.ids : []) {
          const task = tasks.get(id);
          if (!task) {
            results.push({ id, ok: false, error: errObj('E_NOT_FOUND', false, `task ${id} not found`) });
            continue;
          }
          let r;
          if (params.action === 'pause') r = pauseTask(task);
          else if (params.action === 'resume') r = resumeTask(task);
          else if (params.action === 'remove') r = removeTask(task);
          else if (params.action === 'retry') {
            if (task.state !== 'failed') {
              r = { ok: false, error: errObj('E_STATE', false, `retry requires a failed task (got ${task.state})`) };
            } else {
              task.error = null;
              task.checksumStatus = task.checksumSpec ? 'pending' : undefined;
              task.checksumActual = null;
              task.completedAt = null;
              updateTask(task, { state: 'connecting', error: null });
              schedule(task, () => {
                if (task.state !== 'connecting') return;
                updateTask(task, {
                  state: 'downloading',
                  startedAt: nowSec(),
                  speedBps: 4096,
                  etaSec: Math.max(1, Math.ceil(task.totalBytes / 4096))
                });
              }, startDelayMs);
              schedule(task, () => finishTask(task), completeDelayMs);
              r = { ok: true };
            }
          } else {
            r = { ok: false, error: errObj('E_INVALID', false, `unknown action ${params.action}`) };
          }
          results.push(r.ok ? { id, ok: true } : { id, ok: false, error: r.error });
        }
        return response(method, { results });
      }
      default:
        return errorResponse(method, 'E_INVALID', false, `mock does not implement ${method}`);
    }
  }

  function handleCall(request) {
    if (isV2()) return handleCallV2(request);
    const method = request && request.method;
    const params = request && request.params && typeof request.params === 'object' ? request.params : {};
    if (typeof method !== 'string') {
      return errorResponse(String(method), 'E_INVALID', false, 'missing method');
    }
    switch (method) {
      case 'engine.start': {
        if (engineState !== 'running') {
          engineState = 'running';
          emit('engine.state', { state: 'running' });
        }
        return response(method, { state: 'running' });
      }
      case 'engine.stop': {
        if (engineState !== 'stopped') {
          for (const t of tasks.values()) clearTaskTimers(t);
          engineState = 'stopped';
          emit('engine.state', { state: 'stopped' });
        }
        return response(method, { state: 'stopped' });
      }
      case 'engine.info': {
        return response(method, {
          version: 'mock-0.0.0',
          abi: 1,
          caps: [],
          sessionSeq,
          contractVersion: 1,
          minClientVersion: 1
        });
      }
      case 'task.add': {
        if (engineState !== 'running') return errorResponse(method, 'E_STATE', false, 'engine not started');
        if (!Array.isArray(params.urls) || params.urls.length === 0) {
          return errorResponse(method, 'E_INVALID', false, 'urls must be non-empty');
        }
        const task = createTask(params);
        return response(method, {
          tasks: [{ id: task.id, state: 'connecting', name: task.name }]
        });
      }
      case 'task.action': {
        if (engineState !== 'running') return errorResponse(method, 'E_STATE', false, 'engine not started');
        const results = [];
        for (const id of Array.isArray(params.ids) ? params.ids : []) {
          const task = tasks.get(id);
          if (!task) {
            results.push({
              id,
              ok: false,
              error: { code: 'E_NOT_FOUND', retryable: false, detail: `task ${id} not found` }
            });
            continue;
          }
          let r;
          if (params.action === 'pause') r = pauseTask(task);
          else if (params.action === 'resume') r = resumeTask(task);
          else if (params.action === 'remove') r = removeTask(task);
          else r = { ok: false, error: { code: 'E_INVALID', retryable: false, detail: `unknown action ${params.action}` } };
          results.push(r.ok ? { id, ok: true } : { id, ok: false, error: r.error });
        }
        return response(method, { results });
      }
      default:
        return errorResponse(method, 'E_INVALID', false, `mock does not implement ${method}`);
    }
  }

  return {
    name: 'mock',
    onEvent(cb) {
      listeners.push(cb);
      return () => {
        const i = listeners.indexOf(cb);
        if (i >= 0) listeners.splice(i, 1);
      };
    },
    async call(request) {
      return handleCall(request);
    },
    async close() {
      for (const t of tasks.values()) clearTaskTimers(t);
    }
  };
}

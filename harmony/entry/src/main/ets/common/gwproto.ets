/**
 * GW-WIRE-20261222 · 网关 RPC 数据面 纯函数层（gw-rpc-20261222.md §4 壳侧接线约定）
 *
 * 职责：配对响应校验 / v2 RPC 信封与响应解析 / SSE 帧解析 / 事件增量合并 /
 * task.upsert → nxdOnTaskUpsert 回推载荷。全部为纯函数（零 @kit 依赖、零 IO），
 * 与 gatewaybridge.ets 同为"transpile 即所测"的可测面：
 * harmony/scripts/test-gwproto.cjs 用 DevEco 内置 typescript 转译后在本 Node 进程断言，
 * 被断言的就是 assembleHap 编进 HAP 的同一份源文件。
 *
 * 字段口径真源：internal/gateway/gateway.go（/gw/pair /gw/rpc /gw/events 线格式）、
 * internal/enginefacade/types.go（EventsResyncResult / Event / TaskSummary）、
 * mobile/contracts/v2/generated/arkts/XdModelsV2（TaskSummary 语义）、errors.v2.json（20 码）。
 */

import { mapErrorCode, NxdError } from './gatewaybridge';

// ─── 配对（POST /gw/pair）─────────────────────────────────────────

/** 引擎信息（/gw/pair 成功响应 engine 字段，EngineInfoResult 子集）。 */
export interface GwPairEngineInfo {
  contractVersion: number;
  minClientVersion: number;
  sessionSeq: number;
}

/** 配对校验结果。kind 判定序：paired > unauthorized > bad-version > unreachable。 */
export interface GwPairOutcome {
  ok: boolean;
  /** paired | unauthorized | bad-version | unreachable（含解析失败/非 200/非 v2 网关） */
  kind: string;
  contractVersion: number;
  sessionSeq: number;
  /** 归一 v2 错误码（mapErrorCode 可直用）。 */
  errCode: string;
  /** GW-ROBUST-20261223：网络层失败分类（kind='unreachable' 时有意义）：timeout/refused/reset/dns/other。 */
  netKind?: string;
}

/** HTTP 状态 → v2 错误码（配对/RPC 通用；0=网络层失败）。 */
export function httpStatusToErrorCode(status: number): string {
  if (status === 0) {
    return 'E_NETWORK';
  }
  if (status === 401 || status === 403 || status === 400 || status === 405) {
    return 'E_INVALID';
  }
  if (status === 404) {
    return 'E_NOT_FOUND';
  }
  if (status === 413) {
    return 'E_PAYLOAD_TOO_LARGE';
  }
  return 'E_BAD_RESPONSE';
}

/**
 * 配对响应校验（纯函数）：
 * - 200 + {paired:true, engine:{contractVersion:2,…}} → ok（gw-rpc §4.2 契约版本钉死 2）；
 * - 200 + paired:true 但 contractVersion!==2 → bad-version（E_VERSION）；
 * - 401/403 → unauthorized（E_INVALID，服务端统一 401 文案不带 token 内容）；
 * - 其余（非 200 / JSON 畸形 / engine 缺失）→ unreachable + E_BAD_RESPONSE。
 */
export function parsePairResponse(statusCode: number, bodyText: string): GwPairOutcome {
  if (statusCode === 401 || statusCode === 403) {
    return { ok: false, kind: 'unauthorized', contractVersion: 0, sessionSeq: 0, errCode: 'E_INVALID' };
  }
  if (statusCode !== 200) {
    return { ok: false, kind: 'unreachable', contractVersion: 0, sessionSeq: 0, errCode: httpStatusToErrorCode(statusCode) };
  }
  try {
    const obj = JSON.parse(bodyText) as Record<string, Object>;
    if (obj['paired'] !== true) {
      return { ok: false, kind: 'unreachable', contractVersion: 0, sessionSeq: 0, errCode: 'E_BAD_RESPONSE' };
    }
    const engRaw: Object | undefined = obj['engine'];
    if (engRaw === undefined || engRaw === null) {
      return { ok: false, kind: 'unreachable', contractVersion: 0, sessionSeq: 0, errCode: 'E_BAD_RESPONSE' };
    }
    const eng = engRaw as Record<string, Object>;
    const cv: number = Number(eng?.['contractVersion'] ?? 0);
    const ss: number = Number(eng?.['sessionSeq'] ?? 0);
    if (cv === 2) {
      return { ok: true, kind: 'paired', contractVersion: cv, sessionSeq: ss, errCode: '' };
    }
    return { ok: false, kind: 'bad-version', contractVersion: cv, sessionSeq: ss, errCode: 'E_VERSION' };
  } catch (e) {
    return { ok: false, kind: 'unreachable', contractVersion: 0, sessionSeq: 0, errCode: 'E_BAD_RESPONSE' };
  }
}

// ─── 网络错误分类（GW-ROBUST-20261223 ① surfaced 文案区分）────────────

/**
 * 网络错误消息分类（纯函数）：timeout/refused/reset/dns/other。
 * 输入为 HTTP 栈抛出的原始 message（大小写不敏感、多来源关键词并集）。
 */
export function classifyNetError(msg: string): string {
  const s: string = (msg ?? '').toLowerCase();
  if (s.indexOf('timeout') >= 0 || s.indexOf('timed out') >= 0) {
    return 'timeout';
  }
  if (s.indexOf('refused') >= 0 || s.indexOf('connection refused') >= 0) {
    return 'refused';
  }
  if (s.indexOf('reset') >= 0 || s.indexOf('aborted') >= 0 || s.indexOf('broken') >= 0) {
    return 'reset';
  }
  if (s.indexOf('dns') >= 0 || s.indexOf('resolve') >= 0 || s.indexOf('unknown host') >= 0
    || s.indexOf('getaddrinfo') >= 0) {
    return 'dns';
  }
  return 'other';
}

/** 网络错误类别 → v2 错误码（timeout 归 E_TIMEOUT，其余归 E_NETWORK）。 */
export function netKindToErrorCode(kind: string): string {
  return kind === 'timeout' ? 'E_TIMEOUT' : 'E_NETWORK';
}

// ─── /gw/rpc 非 200 响应体解析（GW-ROBUST-20261223 ②）────────────────

/**
 * /gw/rpc 非 200 响应解析（纯函数）：
 * - 响应体为合法 JSON 且带 error.code → mapErrorCode 单链（401 体里的 E_VERSION 也能区分）；
 * - 401/403 → E_INVALID（unauthorized，提示重输 token）；
 * - 5xx → E_BAD_RESPONSE（网关侧异常，retryable=true）；
 * - 其余状态 → httpStatusToErrorCode 映射。
 */
export function parseRpcHttpFailure(statusCode: number, bodyText: string): GwRpcOutcome {
  if (bodyText !== undefined && bodyText !== null && bodyText.length > 0) {
    try {
      const obj = JSON.parse(bodyText) as Record<string, Object>;
      const errObj = obj['error'] as Record<string, Object> | undefined;
      if (errObj !== undefined && errObj !== null) {
        const code: string = String(errObj['code'] ?? '');
        const msg: string = String(errObj['message'] ?? '');
        if (code.length > 0) {
          return { ok: false, resultText: '', error: mapErrorCode(code, msg) };
        }
      }
    } catch (e) {
      // 非 JSON 错误体 → 落到 HTTP 状态映射
    }
  }
  if (statusCode === 401 || statusCode === 403) {
    return { ok: false, resultText: '', error: mapErrorCode('E_INVALID', 'unauthorized (http ' + statusCode + ')') };
  }
  const mapped: string = httpStatusToErrorCode(statusCode);
  return { ok: false, resultText: '', error: mapErrorCode(mapped, 'http ' + statusCode) };
}

// ─── 重连退避抖动（GW-ROBUST-20261223 ±20% 防雷群）──────────────────

/**
 * 指数退避 + 抖动（纯函数）：base*2^attempt 截到 max，再乘 [1-jitterPct, 1+jitterPct]。
 * rnd ∈ [0,1) 由调用方注入（IO 层传 Math.random()，单测传固定值保证确定性）。
 * 返回整数 ms，至少 1。
 */
export function jitterBackoffDelay(attempt: number, baseMs: number, maxMs: number,
  jitterPct: number, rnd: number): number {
  const raw: number = Math.min(baseMs * Math.pow(2, attempt), maxMs);
  const spread: number = raw * jitterPct;
  const delay: number = raw - spread + 2 * spread * rnd;
  return Math.max(1, Math.round(delay));
}

// ─── 配对持久化校验（GW-ROBUST-20261223 ④ 重启自动重连口径）─────────

/** 已存配置可重连性预检（纯函数）：url 与 token 均非空才算可尝试重连。 */
export function validatePersistedPair(savedUrl: string, token: string): boolean {
  const u: string = (savedUrl ?? '').trim();
  const t: string = (token ?? '').trim();
  return u.length > 0 && t.length > 0;
}

// ─── RPC（POST /gw/rpc，v2 信封硬切）──────────────────────────────

/** v2 请求信封（{v:2,id,method,params,timeoutMs?}；v1/v3 服务端回 E_VERSION）。 */
export interface GwRpcEnvelope {
  v: number;
  id: string;
  method: string;
  params: Object;
  timeoutMs?: number;
}

/** 构造 v2 信封。paramsObj 已是对象直接用；传 null/undefined 视为 {}。 */
export function buildRpcEnvelope(id: string, method: string, paramsObj: Object | null,
  timeoutMs?: number): GwRpcEnvelope {
  const empty: Record<string, Object> = {};
  const env: GwRpcEnvelope = {
    v: 2, id: id, method: method,
    params: (paramsObj === null || paramsObj === undefined) ? empty : paramsObj
  };
  if (timeoutMs !== undefined && timeoutMs > 0) {
    env.timeoutMs = timeoutMs;
  }
  return env;
}

/** /gw/rpc 响应解析结果（引擎响应原样透传，字段语义单源 enginefacade）。 */
export interface GwRpcOutcome {
  ok: boolean;
  /** 成功时为 result 的 JSON 文本（直接可 JSON.parse）；失败为 ''。 */
  resultText: string;
  /** 失败时归一 NxdError；成功为 null。 */
  error: NxdError | null;
}

/**
 * /gw/rpc 响应解析（纯函数）：{v,id,result?} → ok；{v,id,error:{code,message}} →
 * mapErrorCode 归一（未知码回落 E_INTERNAL，retryable=true）；JSON 畸形 → E_BAD_RESPONSE。
 */
export function parseRpcResponse(bodyText: string): GwRpcOutcome {
  try {
    const obj = JSON.parse(bodyText) as Record<string, Object>;
    const errObj = obj['error'] as Record<string, Object> | undefined;
    if (errObj !== undefined && errObj !== null) {
      const code: string = String(errObj['code'] ?? '');
      const msg: string = String(errObj['message'] ?? '');
      return { ok: false, resultText: '', error: mapErrorCode(code, msg) };
    }
    return { ok: true, resultText: JSON.stringify(obj['result'] ?? null), error: null };
  } catch (e) {
    return { ok: false, resultText: '', error: mapErrorCode('E_BAD_RESPONSE', 'rpc response not json') };
  }
}

// ─── SSE（GET /gw/events）────────────────────────────────────────

/** 单条 SSE 事件帧。 */
export interface SseFrame {
  event: string;
  data: string;
}

/** 一次 buffer 解析：完整帧列表 + 未收尾的尾部残片（下个 chunk 到达后拼回）。 */
export interface SseSplit {
  frames: SseFrame[];
  rest: string;
}

/**
 * SSE 帧解析（纯函数）：帧以空行（\n\n，CRLF 已归一）分隔；行 "event: x"/"data: y"
 * 多条 data 行以 \n 连接；":" 注释行（keepalive）忽略；只有 data 的帧 event 默认 'message'。
 * 尾部不完整块原样进 rest，绝不丢帧。
 */
export function extractSseFrames(buffer: string): SseSplit {
  const frames: SseFrame[] = [];
  let norm: string = buffer.replace(/\r\n/g, '\n');
  // 归一后还可能有裸 \r（部分代理），同样当换行
  norm = norm.replace(/\r/g, '\n');
  let rest: string = '';
  for (; ;) {
    const idx: number = norm.indexOf('\n\n');
    if (idx < 0) {
      rest = norm;
      break;
    }
    const block: string = norm.substring(0, idx);
    norm = norm.substring(idx + 2);
    const lines: string[] = block.split('\n');
    let ev: string = '';
    const datas: string[] = [];
    for (let i = 0; i < lines.length; i++) {
      const line: string = lines[i];
      if (line.length === 0 || line.startsWith(':')) {
        continue; // 空行/keepalive 注释
      }
      if (line.startsWith('event:')) {
        ev = line.substring(6).trim();
      } else if (line.startsWith('data:')) {
        datas.push(line.substring(5).replace(/^ /, ''));
      }
    }
    if (datas.length > 0) {
      frames.push({ event: ev.length > 0 ? ev : 'message', data: datas.join('\n') });
    }
  }
  return { frames: frames, rest: rest };
}

/** facade 事件线格式（Event envelope）。 */
export interface GwEvent {
  seq: number;
  type: string;
  /** data 字段的 JSON 文本（data 为 null 时为 ''）。 */
  dataText: string;
}

/**
 * data: 帧的事件体解析：{v:2,seq,type,data} → GwEvent；非 v2 / 畸形 → null。
 * （event: resync 首帧走 parseResyncFrame，不进此路。）
 */
export function parseEventFrame(frame: SseFrame): GwEvent | null {
  try {
    const obj = JSON.parse(frame.data) as Record<string, Object>;
    if (Number(obj['v'] ?? 0) !== 2) {
      return null;
    }
    const dataVal: Object | null = obj['data'] === undefined ? null : (obj['data'] as Object);
    return {
      seq: Number(obj['seq'] ?? 0),
      type: String(obj['type'] ?? ''),
      dataText: dataVal === null ? '' : JSON.stringify(dataVal)
    };
  } catch (e) {
    return null;
  }
}

/** events.resync 快照（EventsResyncResult + reset）。tasks 元素为 TaskSummary 对象。 */
export interface GwResyncSnapshot {
  sessionSeq: number;
  seq: number;
  reset: boolean;
  tasks: Object[];
}

/**
 * event: resync 帧解析：网关直发 CallEnvelope 原始响应 {v:2,id,result?} 或
 * RPC 响应文本均可（同一形状）；error 分支 / 畸形 → null。
 */
export function parseResyncFrame(frame: SseFrame): GwResyncSnapshot | null {
  return parseResyncText(frame.data);
}

/** RPC 响应文本 → resync 快照（prefill 增量补用，与 SSE 首帧同形状）。 */
export function parseResyncText(text: string): GwResyncSnapshot | null {
  try {
    const obj = JSON.parse(text) as Record<string, Object>;
    const errObj = obj['error'] as Record<string, Object> | undefined;
    if (errObj !== undefined && errObj !== null) {
      return null;
    }
    const r = obj['result'] as Record<string, Object>;
    const rawTasks: Object = r?.['tasks'] as Object;
    if (!Array.isArray(rawTasks)) {
      return null;
    }
    return {
      sessionSeq: Number(r?.['sessionSeq'] ?? 0),
      seq: Number(r?.['seq'] ?? 0),
      reset: r?.['reset'] === true,
      tasks: rawTasks as Object[]
    };
  } catch (e) {
    return null;
  }
}

// ─── 任务库增量合并（事件驱动重建）────────────────────────────────

/**
 * 断线重连增量补信封：events.resync{sinceSeq}；sinceSeq<=0 → 全量 params:{}（gw-rpc §4.4）。
 */
export function buildResyncEnvelope(id: string, sinceSeq: number): GwRpcEnvelope {
  const params: Record<string, Object> = {};
  if (sinceSeq > 0) {
    params['sinceSeq'] = sinceSeq as Object;
  }
  return buildRpcEnvelope(id, 'events.resync', params);
}

/** 一次合并操作结果（store 为合并后的新库；函数不改入参）。 */
export interface GwStoreOp {
  store: Record<string, Object>;
  action: string;
  count: number;
  lastSeq: number;
}

/**
 * resync 全量/增量灌库：reset=true 先清空再灌（gw-rpc §4.4）；否则 upsert 合并；
 * lastSeq 取 max(现值, snap.seq)。
 */
export function mergeResync(store: Record<string, Object>, snap: GwResyncSnapshot,
  lastSeq: number): GwStoreOp {
  const out: Record<string, Object> = {};
  if (!snap.reset) {
    const keys: string[] = Object.keys(store);
    for (let i = 0; i < keys.length; i++) {
      out[keys[i]] = store[keys[i]];
    }
  }
  let count: number = 0;
  for (let i = 0; i < snap.tasks.length; i++) {
    const rec = snap.tasks[i] as Record<string, Object>;
    const id: string = String(rec?.['id'] ?? '');
    if (id.length > 0) {
      out[id] = snap.tasks[i];
      count++;
    }
  }
  const seq: number = snap.seq > lastSeq ? snap.seq : lastSeq;
  return { store: out, action: 'resync', count: count, lastSeq: seq };
}

/** task.upsert 增量合并（按 task.id upsert；id 空丢弃）。 */
export function mergeUpsert(store: Record<string, Object>, taskObj: Object): GwStoreOp {
  const out: Record<string, Object> = {};
  const keys: string[] = Object.keys(store);
  for (let i = 0; i < keys.length; i++) {
    out[keys[i]] = store[keys[i]];
  }
  const rec = taskObj as Record<string, Object>;
  const id: string = String(rec?.['id'] ?? '');
  if (id.length === 0) {
    return { store: out, action: 'upsert-skip', count: 0, lastSeq: 0 };
  }
  out[id] = taskObj;
  return { store: out, action: 'upsert', count: 1, lastSeq: 0 };
}

/** task.removed 合并（data.id 删除；不返回被删项由调用方按 action/count 判定）。 */
export function mergeRemoved(store: Record<string, Object>, dataObj: Object): GwStoreOp {
  const id: string = String((dataObj as Record<string, Object>)?.['id'] ?? '');
  const out: Record<string, Object> = {};
  const keys: string[] = Object.keys(store);
  let count: number = 0;
  for (let i = 0; i < keys.length; i++) {
    if (keys[i] === id) {
      count++;
      continue; // 丢弃即删除（ArkTS 安全：不使用 delete 运算符）
    }
    out[keys[i]] = store[keys[i]];
  }
  return { store: out, action: count > 0 ? 'removed' : 'removed-miss', count: count, lastSeq: 0 };
}

// ─── WebUI 回推载荷 ─────────────────────────────────────────────

/** TaskSummary 对象 → JSON 文本（nxdOnTaskUpsert(taskJson) 直推体；畸形回 '{}'）。 */
export function taskSummaryJson(taskObj: Object): string {
  try {
    const s: string = JSON.stringify(taskObj);
    return s.length > 0 ? s : '{}';
  } catch (e) {
    return '{}';
  }
}

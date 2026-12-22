/**
 * GW-WIRE-20261222 · 网关 RPC 数据面 IO 层（gw-rpc-20261222.md §4 壳侧接线约定）
 *
 * 三个类，对应 PC 网关三端点（internal/gateway/gateway.go）：
 *   GwGatewayClient — POST /gw/pair（配对握手，contractVersion===2 才算配对成功）
 *                     + POST /gw/rpc（v2 信封 {v:2,id,method,params}，响应原样透传）
 *                     + events.resync{sinceSeq} 增量补（断线重连 prefill）；
 *   GwEventStream   — GET /gw/events SSE 流：首帧 event:resync 全量重建 → task.upsert /
 *                     task.notify / engine.state 逐帧分发 → 断线退避重连（重连先
 *                     prefill 增量，再开流取全量快照，幂等合并）。
 *   纯函数逻辑全部在 gwproto.ets（本文件只做 IO 与状态机接线）。
 *
 * 持久化沿用 Index.ets 既有口径（gateway_url + securestore rpc_token），本模块不落盘。
 * 零外呼：只连配对页输入的 host:port（外呼仅本机回环的联调口径由 PC 侧 bind 保证）。
 */

import { http } from '@kit.NetworkKit';
import { util } from '@kit.ArkTS';
import { hilog } from '@kit.PerformanceAnalysisKit';
import {
  GwPairOutcome, GwRpcOutcome, parsePairResponse, parseRpcResponse,
  buildRpcEnvelope, extractSseFrames, parseEventFrame, parseResyncText,
  mergeResync, mergeUpsert, mergeRemoved, buildResyncEnvelope,
  taskSummaryJson, SseFrame, GwResyncSnapshot,
  classifyNetError, netKindToErrorCode, parseRpcHttpFailure, jitterBackoffDelay
} from './gwproto';
import { mapErrorCode } from './gatewaybridge';

const TAG: string = 'xdownload-gw2';
/** SSE 断线重连退避上限（ms）。 */
const RECONNECT_MAX_MS: number = 15000;
/** 重连退避基础值（ms）。 */
const RECONNECT_BASE_MS: number = 1000;
/** 退避抖动幅度（±20%，防雷群）。 */
const RECONNECT_JITTER: number = 0.2;
/** 连续失败达到该次数 → 降级提示「检查 PC 网关」。 */
const DEGRADED_AFTER: number = 3;
/** SSE 读超时：网关 15s keepalive，读超时须显著大于它。 */
const SSE_READ_TIMEOUT_MS: number = 60000;

/** 一次 HTTP POST 的原始结果（网关不做二次建模，原样上抛给纯函数层）。 */
interface PostResult {
  code: number;
  text: string;
  netErr: string;
}

/** 网关 RPC 客户端（配对 + v2 信封调用 + resync 增量）。 */
export class GwGatewayClient {
  private base: string;
  private token: string;
  private nextId: number = 1;

  constructor(base: string, token: string) {
    this.base = base; // 已归一化基址（尾斜杠，如 http://127.0.0.1:8080/gw/）
    this.token = token;
  }

  getBase(): string {
    return this.base;
  }

  /** SSE 请求头用（token 不落日志、不落盘）。 */
  tokenOf(): string {
    return this.token;
  }

  /** 统一 POST（Bearer token；gw 端点同时接受 X-Download-Token/?token=，用头最稳）。 */
  private async post(endpoint: string, body: string): Promise<PostResult> {
    const req = http.createHttp();
    try {
      const resp = await req.request(`${this.base}${endpoint}`, {
        method: http.RequestMethod.POST,
        header: {
          'Content-Type': 'application/json',
          'Authorization': 'Bearer ' + this.token
        },
        extraData: body,
        connectTimeout: 8000,
        readTimeout: 15000,
        usingCache: false
      });
      return { code: resp.responseCode, text: String(resp.result ?? ''), netErr: '' };
    } catch (e) {
      return { code: 0, text: '', netErr: (e as Error).message };
    } finally {
      try {
        req.destroy();
      } catch (e2) {
      }
    }
  }

  /** 配对握手：POST /gw/pair。校验全在 parsePairResponse（纯函数，可单测）；
   *  网络失败附带分类（GW-ROBUST-20261223 surfaced：timeout/refused/reset/dns）。 */
  async pair(): Promise<GwPairOutcome> {
    const r = await this.post('pair', '{}');
    if (r.netErr.length > 0) {
      const kind: string = classifyNetError(r.netErr);
      hilog.warn(0, TAG, 'pair net err kind=%{public}s: %{public}s', kind, r.netErr);
      return { ok: false, kind: 'unreachable', contractVersion: 0, sessionSeq: 0,
        errCode: netKindToErrorCode(kind), netKind: kind };
    }
    return parsePairResponse(r.code, r.text);
  }

  /** v2 信封单次调用：{v:2,id,method,params} → parseRpcResponse；网络失败按分类 surfaced；
   *  非 200 响应体走 parseRpcHttpFailure（401/403/E_VERSION 区分，GW-ROBUST-20261223）。 */
  async call(method: string, params: Object): Promise<GwRpcOutcome> {
    const env = buildRpcEnvelope(`gw-${this.nextId++}`, method, params);
    const r = await this.post('rpc', JSON.stringify(env));
    if (r.netErr.length > 0) {
      const kind: string = classifyNetError(r.netErr);
      const code: string = netKindToErrorCode(kind);
      hilog.warn(0, TAG, 'rpc %{public}s net err kind=%{public}s: %{public}s (v2=%{public}s)',
        method, kind, r.netErr, code);
      return { ok: false, resultText: '', error: mapErrorCode(code, kind + ': ' + r.netErr) };
    }
    if (r.code !== 200) {
      // 非 200：先试响应体 JSON error.code（E_VERSION/业务码单链），否则按 HTTP 状态映射
      const out: GwRpcOutcome = parseRpcHttpFailure(r.code, r.text);
      hilog.warn(0, TAG, 'rpc %{public}s http %{public}d → %{public}s', method, r.code,
        out.error !== null ? out.error.code : '');
      return out;
    }
    return parseRpcResponse(r.text);
  }

  /** 断线重连增量补：events.resync{sinceSeq:lastSeq}（lastSeq=0 → 全量）。 */
  async resyncSince(sinceSeq: number): Promise<GwResyncSnapshot | null> {
    const env = buildResyncEnvelope(`gw-${this.nextId++}`, sinceSeq);
    const r = await this.post('rpc', JSON.stringify(env));
    if (r.netErr.length > 0) {
      return null;
    }
    return parseResyncText(r.text);
  }
}

/** SSE 事件分发回调面（Index.ets 接线 → pushExportJs / dlnotify）。 */
export interface GwEventHandlers {
  /** task.upsert：TaskSummary JSON（XdModelsV2 语义全量字段）→ WebUI nxdOnTaskUpsert。 */
  onTaskUpsert: (taskJson: string) => void;
  /** engine.state：state ∈ starting|running|degraded|stopping|stopped。 */
  onEngineState: (state: string) => void;
  /** task.notify：kind ∈ completed|failed|attention；name 为任务名（可空）。 */
  onTaskNotify: (kind: string, name: string) => void;
  /** resync 完成：count=本次灌库任务数，reset=是否全量重建。 */
  onResync: (count: number, reset: boolean) => void;
  /** 连接状态机（GW-ROBUST-20261223）：connected（流已建立）/ reconnecting（断线第 n 拍）
   *  / degraded（连续失败 ≥ DEGRADED_AFTER，提示「检查 PC 网关」）。 */
  onConnState?: (state: string) => void;
}

/**
 * SSE 事件流（GET /gw/events）。生命周期：start → prefill(增量) → openStream →
 * dataReceive 喂 extractSseFrames → dispatch；dataEnd/请求失败 → 退避重连。
 * stop 后一切在途回调丢弃（与 EngineWatch.stopped 同款闸）。
 */
export class GwEventStream {
  private client: GwGatewayClient;
  private handlers: GwEventHandlers;
  /** 任务库（id → TaskSummary 对象）——事件驱动重建的真源。 */
  private store: Record<string, Object> = {};
  /** 已见最大事件 seq（断线重连增量补的游标）。 */
  private lastSeq: number = 0;
  private running: boolean = false;
  private stopped: boolean = false;
  private req: http.HttpRequest | null = null;
  private buf: string = '';
  private timer: number = -1;
  private reconnectAttempts: number = 0;
  /** GW-ROBUST-20261223：连续失败计数（连接成功清零；≥DEGRADED_AFTER 降级提示）。 */
  private connFailures: number = 0;
  /** GW-ROBUST-20261223：最近一次上报的连接态（幂等去重上报面）。 */
  private lastConnState: string = '';

  /** 上报连接态（幂等：同态不重复回调；handlers.onConnState 可选）。 */
  private emitConnState(state: string): void {
    if (this.lastConnState === state) {
      return;
    }
    this.lastConnState = state;
    hilog.info(0, TAG, 'gw2 conn state: %{public}s (failures=%{public}d)', state, this.connFailures);
    if (this.handlers.onConnState !== undefined) {
      this.handlers.onConnState(state);
    }
  }

  constructor(client: GwGatewayClient, handlers: GwEventHandlers) {
    this.client = client;
    this.handlers = handlers;
  }

  /** 当前任务库快照（id → TaskSummary）。 */
  snapshot(): Record<string, Object> {
    return this.store;
  }

  getLastSeq(): number {
    return this.lastSeq;
  }

  /** 启动（幂等：先停旧的）。 */
  async start(): Promise<void> {
    this.stop();
    this.stopped = false;
    this.running = true;
    this.reconnectAttempts = 0;
    await this.prefill();
    if (this.running) {
      this.openStream();
    }
  }

  /** 停止：清定时器、销毁在途请求、stopped 闸丢弃迟到回调（连接态复位供重启重报）。 */
  stop(): void {
    this.stopped = true;
    this.running = false;
    this.lastConnState = '';
    this.connFailures = 0;
    if (this.timer >= 0) {
      clearTimeout(this.timer);
      this.timer = -1;
    }
    if (this.req !== null) {
      try {
        this.req.destroy();
      } catch (e) {
      }
      this.req = null;
    }
  }

  /** 重连增量补：RPC events.resync{sinceSeq} → 合并（reset:true 即全量重建）。 */
  private async prefill(): Promise<void> {
    const snap = await this.client.resyncSince(this.lastSeq);
    if (this.stopped || snap === null) {
      return;
    }
    const op = mergeResync(this.store, snap, this.lastSeq);
    this.store = op.store;
    this.lastSeq = op.lastSeq;
    this.handlers.onResync(op.count, snap.reset);
  }

  /** 打开 SSE 流（GET /gw/events，Bearer token；dataReceive 分块解码喂纯函数解析）。 */
  private openStream(): void {
    if (!this.running) {
      return;
    }
    this.buf = '';
    const req = http.createHttp();
    this.req = req;
    const decoder = util.TextDecoder.create('utf-8');
    req.on('dataReceive', (chunk: ArrayBuffer) => {
      if (!this.running || !chunk || chunk.byteLength === 0) {
        return;
      }
      try {
        const text: string = decoder.decodeToString(new Uint8Array(chunk));
        this.feed(text);
      } catch (e) {
        hilog.warn(0, TAG, 'sse decode failed: %{public}s', (e as Error).message);
      }
    });
    req.on('dataEnd', () => {
      // 流结束（网关侧断开/keepalive 之外）→ 退避重连
      this.scheduleReconnect('dataEnd');
    });
    req.on('headersReceive', (header: Object) => {
      // GW-ROBUST-20261223：SSE 开流响应头留证（401/5xx 与 200 后中途断流区分）
      try {
        const code: number = Number((header as Record<string, Object>)?.['#status'] ?? 0);
        hilog.info(0, TAG, 'sse open http %{public}d', code);
      } catch (e) {
      }
    });
    req.requestInStream(`${this.client.getBase()}events`, {
      method: http.RequestMethod.GET,
      header: {
        'Accept': 'text/event-stream',
        'Authorization': 'Bearer ' + this.client.tokenOf()
      },
      usingCache: false,
      connectTimeout: 8000,
      readTimeout: SSE_READ_TIMEOUT_MS
    }).then((_received: number) => {
      if (this.running) {
        // GW-ROBUST-20261223：流建立 → 清失败计数并上报恢复（UI 状态恢复事件）
        this.connFailures = 0;
        this.reconnectAttempts = 0;
        this.emitConnState('connected');
      }
    }).catch((e: Error) => {
      const kind: string = classifyNetError(e.message);
      hilog.warn(0, TAG, 'sse open failed kind=%{public}s: %{public}s', kind, e.message);
      this.scheduleReconnect('open-failed-' + kind);
    });
    hilog.info(0, TAG, 'sse stream opened (sinceSeq=%{public}d)', this.lastSeq);
  }

  /** chunk 文本喂解析：完整帧逐条 dispatch，残片留 buf（跨 chunk 帧不丢）。 */
  private feed(text: string): void {
    this.buf += text;
    const split = extractSseFrames(this.buf);
    this.buf = split.rest;
    for (let i = 0; i < split.frames.length; i++) {
      this.dispatch(split.frames[i]);
    }
  }

  /** 单帧分发：resync 首帧全量重建；task.upsert/task.notify/engine.state 逐帧回推。 */
  private dispatch(frame: SseFrame): void {
    if (frame.event === 'resync') {
      const snap = parseResyncText(frame.data);
      if (snap !== null) {
        const op = mergeResync(this.store, snap, this.lastSeq);
        this.store = op.store;
        this.lastSeq = op.lastSeq;
        this.handlers.onResync(op.count, snap.reset);
        // 全量重建：逐任务补发 upsert（WebUI 侧 reset 语义由 onResync 承载，此处幂等）
        const keys: string[] = Object.keys(this.store);
        for (let i = 0; i < keys.length; i++) {
          this.handlers.onTaskUpsert(taskSummaryJson(this.store[keys[i]]));
        }
      }
      return;
    }
    const ev = parseEventFrame(frame);
    if (ev === null) {
      return;
    }
    if (ev.seq > this.lastSeq) {
      this.lastSeq = ev.seq;
    }
    if (ev.type === 'task.upsert') {
      try {
        const data = JSON.parse(ev.dataText) as Record<string, Object>;
        const taskObj: Object = data['task'] as Object;
        if (taskObj !== undefined && taskObj !== null) {
          const op = mergeUpsert(this.store, taskObj);
          this.store = op.store;
          this.handlers.onTaskUpsert(taskSummaryJson(taskObj));
        }
      } catch (e) {
        hilog.warn(0, TAG, 'task.upsert parse failed: %{public}s', (e as Error).message);
      }
    } else if (ev.type === 'engine.state') {
      try {
        const data = JSON.parse(ev.dataText) as Record<string, Object>;
        const state: string = String(data['state'] ?? '');
        if (state.length > 0) {
          this.handlers.onEngineState(state);
        }
      } catch (e) {
      }
    } else if (ev.type === 'task.notify') {
      try {
        const data = JSON.parse(ev.dataText) as Record<string, Object>;
        const kind: string = String(data['kind'] ?? '');
        const taskRec = data['task'] as Record<string, Object> | undefined;
        const name: string = String(taskRec?.['name'] ?? '');
        if (kind.length > 0) {
          this.handlers.onTaskNotify(kind, name);
        }
      } catch (e) {
      }
    } else if (ev.type === 'task.removed') {
      try {
        const data = JSON.parse(ev.dataText) as Record<string, Object>;
        const op = mergeRemoved(this.store, data as Object);
        this.store = op.store;
      } catch (e) {
      }
    }
  }

  /**
   * 断线退避重连：1s/2s/4s… 上限 15s，±20% 抖动（GW-ROBUST-20261223 防雷群）；
   * 连续失败 ≥3 → degraded 上报；重连先 prefill 增量再开流（gw-rpc §4.4 事件序）。
   * reason 区分：dataEnd（200 后中途断流）与 open-http-<code> / open-failed-<kind>（5xx/网络错）。
   */
  private scheduleReconnect(reason: string): void {
    try {
      if (this.req !== null) {
        this.req.destroy();
      }
    } catch (e) {
    }
    this.req = null;
    if (!this.running) {
      return;
    }
    if (this.timer >= 0) {
      clearTimeout(this.timer);
      this.timer = -1;
    }
    this.connFailures++;
    this.reconnectAttempts++;
    if (this.connFailures >= DEGRADED_AFTER) {
      this.emitConnState('degraded');
    } else {
      this.emitConnState('reconnecting');
    }
    const delay: number = jitterBackoffDelay(this.reconnectAttempts, RECONNECT_BASE_MS,
      RECONNECT_MAX_MS, RECONNECT_JITTER, Math.random());
    hilog.info(0, TAG, 'sse reconnect in %{public}dms (%{public}s, attempt=%{public}d, failures=%{public}d)',
      delay, reason, this.reconnectAttempts, this.connFailures);
    this.timer = setTimeout(() => {
      this.timer = -1;
      if (!this.running) {
        return;
      }
      this.prefill().then(() => {
        if (this.running) {
          this.openStream();
        }
      });
    }, delay);
  }
}

/* MOBUI-F8-20261212：桌面服务卡片（2x2）提供方 —— 整体速度 + 当前任务进度，点按打开应用。
 *
 * 方案依据：《XDownload手机版UI设计方案.md》F8 行「桌面小组件｜显示整体速度 + 当前任务进度，
 * 点击直达任务页｜双端｜M4（可选）」。
 *
 * 数据链路（与 common/enginewatch.ets 完全同构，与 web/app.js `rpc()` 一致）：
 *   POST <base>jsonrpc  body {jsonrpc:"2.0", id, method, params:[]}
 *   header Content-Type: application/json + Authorization: Bearer <rpc-token>
 *   method `aria2.tellActive` → downloadSpeed 求和得整体速度；首个活动的
 *   completedLength/totalLength 得进度，bittorrent.info.name 或 files[0].path 得任务名。
 *
 * 地址与令牌来源（壳侧唯一配置源，见 pages/Index.ets）：
 *   preferences 'xdownload_gateway' → gateway_url（用户在网关配置页填写，含自建/LAN 引擎）；
 *   rpc_token 走 securestore.getSecure（Asset 加密，失败回退 secure_fallback），
 *   最终回退老版本 preferences 明文。两者都空时 base 取引擎默认 RPC 基址
 *   http://127.0.0.1:16800/（端口常量见 android-shell/README.md:60 `--rpc-port 16800`）。
 *
 * 刷新策略（FormExtensionAbility 生命周期限制：空闲 10s 被回收，无常驻进程）：
 *   ① onAddForm：先返回上次成功快照（persist 在 'xdownload_card'），再异步拉一次并 updateForm；
 *   ② onUpdateForm：系统按 form_config.updateDuration 周期（1×30min=30min，动态卡同为系统回调）拉取后 updateForm；
 *   ③ onFormEvent：卡片内「状态角标」发 message 事件 method=refresh → 立即刷新（手动兜底）；
 *   ④ 引擎不可达/解析异常 → status=off（卡片显示"引擎未连接"），且不覆盖上次成功快照。
 *
 * F8-CARD-PUSH-20261212（App 侧主动推送，解决"卡面停在初值"）：
 *   上面 ①②③ 全部由**卡片进程**驱动：①只在添加瞬间、②系统最长 30min 一次、③要用户手点。
 *   App 常驻 Web 态时速度变化因此推不下去 → 卡面停在初值。故新增第四条链路：
 *   **App 侧**（pages/Index.ets 的引擎轮询 tick）把 formId 列表读出来，主动 updateForm。
 *   - formId 列表是本 Ability 在 ①/onRemoveForm 时写入 preferences 'xdownload_card_ids'（JSON 数组）；
 *   - App 侧只读该列表，走静态方法 pushToForms(context, payload) 逐卡 updateForm；
 *   - 推送节流/三时机（速度变化 / 完成边沿 / 空闲 30s 心跳）由调用方 pages/Index.ets 判定，
 *     本文件只负责"把 payload 送到每张卡"，失败仅 hilog.warn（卡片缺失/被移除不打扰下载）。
 *   跨进程说明：FormExtensionAbility 与 UIAbility 通常不在同一进程，ArkData preferences 各自有内存缓存；
 *   列表在添加/移除时 flush 落盘，App 侧首次取用即从盘上读到（本改动不写回列表，避免两进程互覆）。
 *
 * R-20261212-005（卡片「已完成」完成态，修"完成后卡面立刻变空闲"）：
 *   原先 status 只有 ok/idle/off 三态，`tellActive` 一旦为空就直接 idle —— 下载完成瞬间卡面从
 *   "名称 99%" 跳成"空闲"，用户看不到"已完成"。故除 `tellActive` 外**再查 `aria2.tellStopped`**
 *   （最近 STOPPED_QUERY_LIMIT 条），取最近一条 status=complete 作为 lastDone（字段 lastDoneName /
 *   lastDoneSize / lastDoneAt，其中 lastDoneAt = 完成查询时刻）。活动数为 0 且存在 lastDone →
 *   status=done（卡面「已完成」+ 任务名 + 100% + 速度「—」）；无 lastDone 才是真实空闲 idle。
 *   lastDone 三字段一并落盘（'xdownload_card'），首帧秒显不会把完成态翻回 idle。
 *   与 App 推送侧（pages/Index.ets）共用同一构造点 `donePayload()`：完成边沿推的 done 帧与
 *   本 Ability 自己拉取的 done 帧形状完全一致（`donePayloadOf()` 供 Index 调用）。
 */

import { FormExtensionAbility, formBindingData, formProvider } from '@kit.FormKit';
import { Want, common } from '@kit.AbilityKit';
import { preferences } from '@kit.ArkData';
import { http } from '@kit.NetworkKit';
import { hilog } from '@kit.PerformanceAnalysisKit';
import { fmtSpeed } from '../common/enginewatch';
import { getSecure } from '../common/securestore';

const TAG: string = 'xdownload-card';
/** 壳侧网关配置（与 pages/Index.ets 同名同键，卡片刻度只读） */
const PREFS_GW: string = 'xdownload_gateway';
const KEY_URL: string = 'gateway_url';
const KEY_TOKEN: string = 'rpc_token';
/** 卡片自身快照（成功快照 only，用于 onAddForm 首帧秒显，避免白卡闪烁） */
const PREFS_CARD: string = 'xdownload_card';
const KEY_LAST: string = 'last_payload';
/** F8-CARD-PUSH-20261212：已添加卡片 formId 列表（JSON 数组，App 侧只读遍历推送） */
const KEY_CARD_IDS: string = 'xdownload_card_ids';
/** 列表上限：系统异常未回调 onRemoveForm 时丢最旧条目，避免无限增长（桌面 2x2 卡正常 1~3 张） */
const MAX_FORM_IDS: number = 16;
/** 引擎默认 RPC 端口（android-shell/README.md:60，enginewatch 亦以网关基址 :16800 为准） */
const ENGINE_PORT: string = '16800';
const LOCAL_BASE: string = 'http://127.0.0.1:' + ENGINE_PORT + '/';
/** 卡片进程空闲 10s 即被回收，单次 RPC 必须短（连接+读取各 3s） */
const RPC_TIMEOUT_MS: number = 3000;
const STATUS_OK: string = 'ok';
const STATUS_IDLE: string = 'idle';
const STATUS_OFF: string = 'off';
/** R-20261212-005：完成态（活动任务清零 **且** 存在最近完成记录） */
const STATUS_DONE: string = 'done';
/** 完成态「查不到」哨兵（donePayloadOf 用空 status 表示"没有 complete"，调用方据此推 idle） */
const STATUS_NONE: string = '';
/** aria2.tellStopped 查询条数（只需最近一条 complete；本引擎忽略 offset/num，按创建序返回） */
const STOPPED_QUERY_LIMIT: number = 5;
/** aria2 标准完成态词条（服务端自 R-20261207-014 起透出 complete；老实例可能仍透内部词 done） */
const STOP_STATUS_COMPLETE: string = 'complete';
const STOP_STATUS_COMPLETE_LEGACY: string = 'done';
/** form_config.src 的 formId 参数键（formInfo.FormParam.IDENTITY_KEY 字面量） */
const KEY_FORM_ID: string = 'ohos.extra.param.key.form_identity';
/** 卡片内「状态角标」点按 → onFormEvent(message) 的手动刷新指令 */
const MSG_REFRESH: string = 'refresh';

interface AriaFile {
  path?: string;
}

interface AriaBtInfo {
  name?: string;
}

interface AriaBt {
  info?: AriaBtInfo;
}

interface AriaTask {
  /** R-20261212-005：tellStopped 也按此形状解析（gid 用于对账；判定只看 status） */
  gid?: string;
  status?: string;
  totalLength?: string;
  completedLength?: string;
  downloadSpeed?: string;
  files?: Array<AriaFile>;
  bittorrent?: AriaBt;
}

interface RpcError {
  code?: number;
  message?: string;
}

interface RpcEnvelope {
  result?: Object;
  error?: RpcError;
}

interface RpcCall {
  jsonrpc: string;
  id: number;
  method: string;
  /** R-20261212-005：tellStopped 的 offset/num 是真 aria2 要求的整数，故允许数字位置参数 */
  params: Array<string | number>;
}

/** 卡片数据持久化形状（读回做容错，缺字段走默认值） */
interface CardLast {
  speed?: string;
  task?: string;
  progress?: number;
  status?: string;
  active?: number;
  /** R-20261212-005：完成态三字段（首帧秒显并保住 done，不回退 idle） */
  lastDoneName?: string;
  lastDoneSize?: string;
  lastDoneAt?: number;
}

/**
 * R-20261212-005：最近完成任务的摘要（`aria2.tellStopped` 取最近一条 status=complete）。
 * found=false 表示最近 N 条里没有完成项 → 卡片应展示 idle（真实空闲）。
 */
class LastDone {
  found: boolean = false;
  name: string = '';
  size: string = '';
  /** 完成查询时刻（ms；需求指定用查询时刻而非任务完成时刻——引擎不返回完成时间戳） */
  at: number = 0;
}

/**
 * 卡片数据。字段名 = 卡片页 `@LocalStorageProp` 键名（见 pages/SpeedCard.ets），
 * 契约来自方案 F8：{ speed, task, progress, status }，另加 active（活动任务数，>1 时任务行带 +N）。
 *
 * F8-CARD-PUSH-20261212：**对外导出** —— App 侧 pages/Index.ets 构造同一形状后交
 * `SpeedCardAbility.pushToForms()` 推给每张卡；字段语义与 snapshotOf() 完全一致，
 * 保证"Ability 拉取"与"App 推送"两路写进卡片的 payload 同构（不会出现两套渲染分支）。
 */
export class CardPayload {
  speed: string = '0 B/s';
  task: string = '';
  progress: number = 0;
  status: string = STATUS_IDLE;
  active: number = 0;
  /** R-20261212-005：最近完成的任务（仅 status=done 时填充；idle/ok/off 一律空） */
  lastDoneName: string = '';
  /** 最近完成任务的总大小（人类可读；卡面暂不渲染，供诊断/后续展示与持久化） */
  lastDoneSize: string = '';
  /** 最近完成查询时刻（ms epoch） */
  lastDoneAt: number = 0;
}

/** 数值字段容错解析（"123" → 123；缺失/NaN → 0） */
function numOf(raw: string | undefined): number {
  const n: number = Number(raw ?? '');
  return Number.isFinite(n) && n > 0 ? n : 0;
}

/** 路径取基本名（files[0].path 可能是远端完整路径） */
function baseName(path: string): string {
  const s: string = (path ?? '').replace(/[\\/]+$/, '');
  const at: number = s.lastIndexOf('/');
  return at >= 0 ? s.substring(at + 1) : s;
}

/** 任务显示名：BT 优先 info.name，否则首个文件基本名；取不到返回空串（卡片显示占位文案） */
function taskName(task: AriaTask): string {
  const btName: string | undefined = task.bittorrent?.info?.name;
  if (btName !== undefined && btName.length > 0) {
    return btName;
  }
  const files: Array<AriaFile> = task.files ?? [];
  if (files.length > 0) {
    const n: string = baseName(files[0].path ?? '');
    if (n.length > 0) {
      return n;
    }
  }
  return '';
}

/** 网关基址归一化（与 pages/Index.ets normalizeGwBase 同规则：剥尾部 ui/、补尾斜杠） */
function normalizeBase(raw: string): string {
  let u: string = (raw ?? '').trim();
  if (u.length === 0) {
    return '';
  }
  if (!/^https?:\/\//i.test(u)) {
    u = 'https://' + u;
  }
  u = u.replace(/ui\/?$/i, '');
  if (!u.endsWith('/')) {
    u += '/';
  }
  return u;
}

/** 释放 http 句柄（失败不抛） */
function destroyQuiet(req: http.HttpRequest): void {
  try {
    req.destroy();
  } catch (e) {
  }
}

/** 调 engine RPC 并取"任务数组"结果（tellActive/tellStopped 共用；token 走 Authorization 头） */
function rpcList(base: string, token: string, method: string,
  params: Array<string | number>): Promise<Array<AriaTask>> {
  return new Promise<Array<AriaTask>>((resolve: (list: Array<AriaTask>) => void,
    reject: (err: Error) => void) => {
    const req: http.HttpRequest = http.createHttp();
    const call: RpcCall = {
      jsonrpc: '2.0',
      id: Date.now(),
      method: method,
      params: params
    };
    req.request(base + 'jsonrpc', {
      method: http.RequestMethod.POST,
      header: {
        'Content-Type': 'application/json',
        'Authorization': 'Bearer ' + token
      },
      extraData: JSON.stringify(call),
      connectTimeout: RPC_TIMEOUT_MS,
      readTimeout: RPC_TIMEOUT_MS,
      usingCache: false
    }).then((resp: http.HttpResponse) => {
      destroyQuiet(req);
      try {
        const env: RpcEnvelope = JSON.parse(String(resp.result ?? '')) as RpcEnvelope;
        if (env.error !== undefined) {
          reject(new Error(env.error.message ?? 'rpc error'));
          return;
        }
        const raw: Object | undefined = env.result;
        resolve(Array.isArray(raw) ? raw as Array<AriaTask> : []);
      } catch (e) {
        reject(new Error('rpc parse failed'));
      }
    }).catch((err: Error) => {
      destroyQuiet(req);
      reject(err);
    });
  });
}

/** 活动任务（running/probing） */
function rpcTellActive(base: string, token: string): Promise<Array<AriaTask>> {
  return rpcList(base, token, 'aria2.tellActive', []);
}

/**
 * R-20261212-005：已停止任务（done + error）。取最近 STOPPED_QUERY_LIMIT 条用于判定完成态。
 * 本引擎的 `aria2.tellStopped` 忽略 offset/num 且按任务创建序（旧→新）返回，故 lastDoneOf 倒序扫；
 * 若对端是原生 aria2（offset 0 = 最新在前），"倒序第一条 complete"退化为最旧一条 ——
 * 仅影响卡面任务名文案，不影响 done 态判定（有无 complete）。
 */
function rpcTellStopped(base: string, token: string): Promise<Array<AriaTask>> {
  return rpcList(base, token, 'aria2.tellStopped', [0, STOPPED_QUERY_LIMIT]);
}

/** 文件大小格式化（lastDoneSize 用；单位是通用符号，不参与词条翻译） */
function fmtBytes(bytes: number): string {
  if (bytes >= 1073741824) {
    return (bytes / 1073741824).toFixed(1) + ' GB';
  }
  if (bytes >= 1048576) {
    return (bytes / 1048576).toFixed(1) + ' MB';
  }
  if (bytes >= 1024) {
    return (bytes / 1024).toFixed(0) + ' KB';
  }
  return String(Math.round(bytes)) + ' B';
}

/**
 * R-20261212-005：从 tellStopped 结果取最近一条完成态。
 * 倒序扫描（本引擎按创建序返回 → 末尾最新），命中第一条 status=complete 即返回；
 * `done` 是老引擎透出的内部词（见 internal/rpc/client/client.go normalizeStatus），一并接受。
 * 找不到 complete（只有 error / 空列表）→ found=false，卡片走 idle（真实空闲）。
 */
function lastDoneOf(stopped: Array<AriaTask>, at: number): LastDone {
  const out: LastDone = new LastDone();
  for (let i = stopped.length - 1; i >= 0; i--) {
    const st: string = stopped[i].status ?? '';
    if (st !== STOP_STATUS_COMPLETE && st !== STOP_STATUS_COMPLETE_LEGACY) {
      continue;
    }
    out.found = true;
    out.name = taskName(stopped[i]);
    const total: number = numOf(stopped[i].totalLength);
    const doneLen: number = numOf(stopped[i].completedLength);
    out.size = fmtBytes(total > 0 ? total : doneLen);
    out.at = at;
    return out;
  }
  return out;
}

/**
 * R-20261212-005：完成态 payload 的**唯一构造点**。
 * Ability 自拉（snapshotOf）与 App 推送（donePayloadOf）都走这里，保证两条链路写进卡片的
 * done 帧逐字一致：状态 done、速度空串（卡面兜底渲染「—」）、进度 100%、
 * 任务行「名称 100%」（名称缺失时只留「100%」）。
 */
function donePayload(lastDone: LastDone): CardPayload {
  const p: CardPayload = new CardPayload();
  p.status = STATUS_DONE;
  p.active = 0;
  p.speed = '';
  p.progress = 100;
  p.task = lastDone.name.length > 0 ? `${lastDone.name} 100%` : '100%';
  p.lastDoneName = lastDone.name;
  p.lastDoneSize = lastDone.size;
  p.lastDoneAt = lastDone.at;
  return p;
}

/**
 * 活动任务 + 最近完成记录 → 卡片数据。
 *   ① 有活动任务 → ok（速度求和、首任务进度，语义与 R-005 前完全一致）；
 *   ② 无活动任务且存在 lastDone → done（R-20261212-005 新增）；
 *   ③ 无活动任务且无 lastDone → idle（真实空闲）。
 */
function snapshotOf(tasks: Array<AriaTask>, lastDone: LastDone): CardPayload {
  const p: CardPayload = new CardPayload();
  let speed: number = 0;
  for (let i = 0; i < tasks.length; i++) {
    speed += numOf(tasks[i].downloadSpeed);
  }
  p.active = tasks.length;
  p.speed = fmtSpeed(speed);
  if (tasks.length === 0) {
    if (lastDone.found) {
      return donePayload(lastDone);
    }
    p.status = STATUS_IDLE;
    p.task = '';
    p.progress = 0;
    return p;
  }
  const first: AriaTask = tasks[0];
  const total: number = numOf(first.totalLength);
  const done: number = numOf(first.completedLength);
  const pct: number = total > 0 ? Math.floor(done * 100 / total) : 0;
  const name: string = taskName(first);
  p.status = STATUS_OK;
  p.progress = Math.min(100, pct);
  if (name.length > 0) {
    p.task = total > 0 ? `${name} ${pct}%` : name;
  } else {
    p.task = total > 0 ? `${pct}%` : '';
  }
  if (tasks.length > 1) {
    p.task = p.task + '  +' + String(tasks.length - 1);
  }
  return p;
}

/** 桌面卡片提供方（module.json5 extensionAbilities: SpeedCardAbility, type=form） */
export default class SpeedCardAbility extends FormExtensionAbility {
  /** 卡片创建：登记 formId（供 App 侧推送）→ 回上次成功快照（秒显）→ 异步刷新一次 */
  onAddForm(want: Want): formBindingData.FormBindingData {
    const formId: string = this.formIdOf(want);
    const cached: CardPayload = this.loadLast();
    // F8-CARD-PUSH-20261212：先登记再刷新——App 侧下一次 tick 就能推给这张新卡
    this.addFormId(formId);
    hilog.info(0, TAG, 'onAddForm %{public}s cached=%{public}s', formId, cached.status);
    if (formId.length > 0) {
      this.refresh(formId).catch((e: Error) => {
        hilog.warn(0, TAG, 'onAddForm refresh failed: %{public}s', e.message);
      });
    }
    return formBindingData.createFormBindingData(cached);
  }

  /** 系统周期刷新（form_config.updateDuration） */
  onUpdateForm(formId: string, wantParams?: Record<string, Object>): void {
    hilog.info(0, TAG, 'onUpdateForm %{public}s', formId);
    this.refresh(formId).catch((e: Error) => {
      hilog.warn(0, TAG, 'onUpdateForm refresh failed: %{public}s', e.message);
    });
  }

  /** 卡片事件：状态角标点按 → message {method:"refresh"} → 立即刷新（手动兜底） */
  onFormEvent(formId: string, message: string): void {
    hilog.info(0, TAG, 'onFormEvent %{public}s: %{public}s', formId, message);
    if (message.indexOf(MSG_REFRESH) >= 0) {
      this.refresh(formId).catch((e: Error) => {
        hilog.warn(0, TAG, 'onFormEvent refresh failed: %{public}s', e.message);
      });
    }
  }

  /** 卡片移除：从推送列表摘除（快照保留，下次添加仍秒显） */
  onRemoveForm(formId: string): void {
    this.removeFormId(formId);
    hilog.info(0, TAG, 'onRemoveForm %{public}s', formId);
  }

  // ─── F8-CARD-PUSH-20261212：formId 列表持久化 + App 侧主动推送 ─────────────────

  /** 读已添加 formId 列表（preferences 'xdownload_card_ids'，JSON 数组；坏数据一律当空表） */
  static loadFormIds(context: common.Context): Array<string> {
    const out: Array<string> = [];
    try {
      const prefs: preferences.Preferences = preferences.getPreferencesSync(context, { name: PREFS_CARD });
      const raw: string = prefs.getSync(KEY_CARD_IDS, '') as string;
      if (raw.length === 0) {
        return out;
      }
      const arr: Array<string> = JSON.parse(raw) as Array<string>;
      if (!Array.isArray(arr)) {
        return out;
      }
      for (let i = 0; i < arr.length; i++) {
        const id: string = String(arr[i] ?? '');
        if (id.length > 0 && out.indexOf(id) < 0) {
          out.push(id);
        }
      }
    } catch (e) {
      hilog.warn(0, TAG, 'load card ids failed: %{public}s', (e as Error).message);
    }
    return out;
  }

  /** 写回 formId 列表（flush 落盘，供 App 进程读取） */
  static saveFormIds(context: common.Context, ids: Array<string>): void {
    try {
      const prefs: preferences.Preferences = preferences.getPreferencesSync(context, { name: PREFS_CARD });
      prefs.putSync(KEY_CARD_IDS, JSON.stringify(ids));
      prefs.flush();
    } catch (e) {
      hilog.warn(0, TAG, 'save card ids failed: %{public}s', (e as Error).message);
    }
  }

  /**
   * App 侧主动推送：遍历已添加 formId 逐个 updateForm。
   *
   * 调用方：pages/Index.ets 的引擎轮询 tick（节流 ≥5s，见那边三时机注释）。
   * 失败语义：单卡失败（已被移除/系统拒绝/卡片进程未就绪）**只 hilog.warn 不抛**——
   *   下载不能因为桌面卡片而受影响；返回成功张数供调用方记日志。
   * 不写 last_payload：该快照由卡片进程自己维护，两进程同时写会互相覆盖（见文件头跨进程说明）。
   */
  static async pushToForms(context: common.Context, payload: CardPayload): Promise<number> {
    const ids: Array<string> = SpeedCardAbility.loadFormIds(context);
    let ok: number = 0;
    for (let i = 0; i < ids.length; i++) {
      const formId: string = ids[i];
      try {
        await formProvider.updateForm(formId, formBindingData.createFormBindingData(payload));
        ok++;
      } catch (e) {
        hilog.warn(0, TAG, 'push form %{public}s failed: %{public}s', formId, (e as Error).message);
      }
    }
    if (ids.length > 0) {
      hilog.info(0, TAG, 'pushToForms %{public}d/%{public}d status=%{public}s active=%{public}d',
        ok, ids.length, payload.status, payload.active);
    }
    return ok;
  }

  /** 登记 formId（onAddForm；已存在则跳过，超出上限丢最旧） */
  private addFormId(formId: string): void {
    if (formId.length === 0) {
      return;
    }
    try {
      const ids: Array<string> = SpeedCardAbility.loadFormIds(this.context);
      if (ids.indexOf(formId) >= 0) {
        return;
      }
      ids.push(formId);
      while (ids.length > MAX_FORM_IDS) {
        ids.shift();
      }
      SpeedCardAbility.saveFormIds(this.context, ids);
      hilog.info(0, TAG, 'card id added %{public}s total=%{public}d', formId, ids.length);
    } catch (e) {
      hilog.warn(0, TAG, 'add card id failed: %{public}s', (e as Error).message);
    }
  }

  /** 摘除 formId（onRemoveForm） */
  private removeFormId(formId: string): void {
    if (formId.length === 0) {
      return;
    }
    try {
      const ids: Array<string> = SpeedCardAbility.loadFormIds(this.context);
      const at: number = ids.indexOf(formId);
      if (at < 0) {
        return;
      }
      ids.splice(at, 1);
      SpeedCardAbility.saveFormIds(this.context, ids);
      hilog.info(0, TAG, 'card id removed %{public}s total=%{public}d', formId, ids.length);
    } catch (e) {
      hilog.warn(0, TAG, 'remove card id failed: %{public}s', (e as Error).message);
    }
  }

  /**
   * 拉一次 RPC 并 updateForm；失败 → status=off（不覆盖上次成功快照）。
   * R-20261212-005：tellActive 与 tellStopped **并发**起飞（各自 3s 超时，总耗时仍≈1 个 RPC），
   * tellStopped 失败只降级（按"无完成记录"处理，卡片退 idle）不阻断本次刷新 ——
   * 卡片进程空闲 10s 就被回收，不能因为多一条查询把刷新拖过回收窗口。
   */
  private async refresh(formId: string): Promise<void> {
    if (formId.length === 0) {
      return;
    }
    try {
      const base: string = this.readBase();
      const token: string = this.readToken();
      const stoppedP: Promise<Array<AriaTask>> = rpcTellStopped(base, token)
        .catch((e: Error): Array<AriaTask> => {
          hilog.warn(0, TAG, 'tellStopped failed (degrade to no lastDone): %{public}s', e.message);
          const empty: Array<AriaTask> = [];
          return empty;
        });
      const tasks: Array<AriaTask> = await rpcTellActive(base, token);
      const stopped: Array<AriaTask> = await stoppedP;
      const payload: CardPayload = snapshotOf(tasks, lastDoneOf(stopped, Date.now()));
      await formProvider.updateForm(formId, formBindingData.createFormBindingData(payload));
      this.saveLast(payload);
      hilog.info(0, TAG, 'card %{public}s updated status=%{public}s active=%{public}d lastDone=%{public}s',
        formId, payload.status, payload.active, payload.lastDoneName);
    } catch (e) {
      hilog.warn(0, TAG, 'card %{public}s engine unreachable: %{public}s', formId, (e as Error).message);
      const off: CardPayload = new CardPayload();
      off.status = STATUS_OFF;
      off.speed = '';
      off.task = '';
      off.progress = 0;
      off.active = 0;
      try {
        await formProvider.updateForm(formId, formBindingData.createFormBindingData(off));
      } catch (e2) {
        hilog.warn(0, TAG, 'card %{public}s off-update failed: %{public}s', formId, (e2 as Error).message);
      }
    }
  }

  /** 引擎基址：用户配置的网关 → 归一化；未配置回退引擎默认端口 16800 */
  private readBase(): string {
    return SpeedCardAbility.readBaseOf(this.context);
  }

  /** RPC token：Asset 加密优先 → 老 preferences 明文兜底；空串表示网关未开鉴权 */
  private readToken(): string {
    return SpeedCardAbility.readTokenOf(this.context);
  }

  /**
   * R-20261212-005：App 侧完成边沿用 —— 单独查一次 tellStopped 构造 done 帧。
   *
   * 与 snapshotOf 的完成分支共用 `donePayload()` 唯一构造点，故 Index 推的 done 帧与
   * 本 Ability 自己拉取时写进卡片的字段逐字一致（不会出现两套 done 渲染数据）。
   * 返回值语义：status=done 且携带 lastDoneName/lastDoneSize/lastDoneAt 表示查到完成记录；
   * status 为空串（STATUS_NONE）表示最近 N 条里没有 complete 或引擎不可达 → 调用方推 idle。
   */
  static async donePayloadOf(context: common.Context): Promise<CardPayload> {
    const none: CardPayload = new CardPayload();
    none.status = STATUS_NONE;
    try {
      const stopped: Array<AriaTask> = await rpcTellStopped(
        SpeedCardAbility.readBaseOf(context), SpeedCardAbility.readTokenOf(context));
      const lastDone: LastDone = lastDoneOf(stopped, Date.now());
      if (!lastDone.found) {
        return none;
      }
      return donePayload(lastDone);
    } catch (e) {
      hilog.warn(0, TAG, 'done payload query failed (degrade to idle): %{public}s', (e as Error).message);
      return none;
    }
  }

  /** 引擎基址（静态版：App 侧与卡片进程共用同一配置源，避免两处读法漂移） */
  static readBaseOf(context: common.Context): string {
    let raw: string = '';
    try {
      const prefs: preferences.Preferences = preferences.getPreferencesSync(context, { name: PREFS_GW });
      raw = prefs.getSync(KEY_URL, '') as string;
    } catch (e) {
      hilog.warn(0, TAG, 'read gateway_url failed: %{public}s', (e as Error).message);
    }
    const base: string = normalizeBase(raw);
    return base.length > 0 ? base : LOCAL_BASE;
  }

  /** RPC token（静态版）：Asset 加密优先 → 老 preferences 明文兜底；空串表示网关未开鉴权 */
  static readTokenOf(context: common.Context): string {
    let token: string = '';
    try {
      token = getSecure(context, KEY_TOKEN);
    } catch (e) {
      hilog.warn(0, TAG, 'secure token read failed: %{public}s', (e as Error).message);
    }
    if (token.length === 0) {
      try {
        const prefs: preferences.Preferences = preferences.getPreferencesSync(context, { name: PREFS_GW });
        token = prefs.getSync(KEY_TOKEN, '') as string;
      } catch (e) {
        hilog.warn(0, TAG, 'plain token read failed: %{public}s', (e as Error).message);
      }
    }
    return token;
  }

  /** 上次成功快照（首帧秒显；无快照返回 idle 默认，卡片随后被真实刷新覆盖） */
  private loadLast(): CardPayload {
    const p: CardPayload = new CardPayload();
    try {
      const prefs: preferences.Preferences = preferences.getPreferencesSync(this.context, { name: PREFS_CARD });
      const raw: string = prefs.getSync(KEY_LAST, '') as string;
      if (raw.length === 0) {
        return p;
      }
      const o: CardLast = JSON.parse(raw) as CardLast;
      p.speed = o.speed ?? p.speed;
      p.task = o.task ?? '';
      p.progress = o.progress ?? 0;
      p.status = o.status ?? STATUS_IDLE;
      p.active = o.active ?? 0;
      // R-20261212-005：完成态三字段随快照回读，首帧卡面直接显示「已完成」而不是闪一下 idle
      p.lastDoneName = o.lastDoneName ?? '';
      p.lastDoneSize = o.lastDoneSize ?? '';
      p.lastDoneAt = o.lastDoneAt ?? 0;
    } catch (e) {
      hilog.warn(0, TAG, 'load last snapshot failed: %{public}s', (e as Error).message);
    }
    return p;
  }

  /** 落盘成功快照（ok/idle/done 都写，off 不写，避免离线时覆盖最后一次可见数据） */
  private saveLast(payload: CardPayload): void {
    try {
      const prefs: preferences.Preferences = preferences.getPreferencesSync(this.context, { name: PREFS_CARD });
      prefs.putSync(KEY_LAST, JSON.stringify(payload));
      prefs.flush();
    } catch (e) {
      hilog.warn(0, TAG, 'save snapshot failed: %{public}s', (e as Error).message);
    }
  }

  /** want → formId（onAddForm 的 want 参数携带 form_identity） */
  private formIdOf(want: Want): string {
    const id: Object | undefined = want.parameters?.[KEY_FORM_ID];
    return typeof id === 'string' ? id as string : '';
  }
}

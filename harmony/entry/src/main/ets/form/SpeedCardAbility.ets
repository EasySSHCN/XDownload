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
 */

import { FormExtensionAbility, formBindingData, formProvider } from '@kit.FormKit';
import { Want } from '@kit.AbilityKit';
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
/** 引擎默认 RPC 端口（android-shell/README.md:60，enginewatch 亦以网关基址 :16800 为准） */
const ENGINE_PORT: string = '16800';
const LOCAL_BASE: string = 'http://127.0.0.1:' + ENGINE_PORT + '/';
/** 卡片进程空闲 10s 即被回收，单次 RPC 必须短（连接+读取各 3s） */
const RPC_TIMEOUT_MS: number = 3000;
const STATUS_OK: string = 'ok';
const STATUS_IDLE: string = 'idle';
const STATUS_OFF: string = 'off';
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
  params: Array<string>;
}

/** 卡片数据持久化形状（读回做容错，缺字段走默认值） */
interface CardLast {
  speed?: string;
  task?: string;
  progress?: number;
  status?: string;
  active?: number;
}

/**
 * 卡片数据。字段名 = 卡片页 `@LocalStorageProp` 键名（见 pages/SpeedCard.ets），
 * 契约来自方案 F8：{ speed, task, progress, status }，另加 active（活动任务数，>1 时任务行带 +N）。
 */
class CardPayload {
  speed: string = '0 B/s';
  task: string = '';
  progress: number = 0;
  status: string = STATUS_IDLE;
  active: number = 0;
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

/** 调 engine RPC（与 common/enginewatch.ets rpcList 同构：无位置参数、token 走 Authorization 头） */
function rpcTellActive(base: string, token: string): Promise<Array<AriaTask>> {
  return new Promise<Array<AriaTask>>((resolve: (list: Array<AriaTask>) => void,
    reject: (err: Error) => void) => {
    const req: http.HttpRequest = http.createHttp();
    const call: RpcCall = {
      jsonrpc: '2.0',
      id: Date.now(),
      method: 'aria2.tellActive',
      params: []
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

/** 活动任务列表 → 卡片数据（速度求和、首个任务进度；无活动任务 → idle） */
function snapshotOf(tasks: Array<AriaTask>): CardPayload {
  const p: CardPayload = new CardPayload();
  let speed: number = 0;
  for (let i = 0; i < tasks.length; i++) {
    speed += numOf(tasks[i].downloadSpeed);
  }
  p.active = tasks.length;
  p.speed = fmtSpeed(speed);
  if (tasks.length === 0) {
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
  /** 卡片创建：先回上次成功快照（秒显），再异步刷新一次 */
  onAddForm(want: Want): formBindingData.FormBindingData {
    const formId: string = this.formIdOf(want);
    const cached: CardPayload = this.loadLast();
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

  /** 卡片移除：无持久资源需释放（快照保留，下次添加仍秒显） */
  onRemoveForm(formId: string): void {
    hilog.info(0, TAG, 'onRemoveForm %{public}s', formId);
  }

  /** 拉一次 RPC 并 updateForm；失败 → status=off（不覆盖上次成功快照） */
  private async refresh(formId: string): Promise<void> {
    if (formId.length === 0) {
      return;
    }
    try {
      const tasks: Array<AriaTask> = await rpcTellActive(this.readBase(), this.readToken());
      const payload: CardPayload = snapshotOf(tasks);
      await formProvider.updateForm(formId, formBindingData.createFormBindingData(payload));
      this.saveLast(payload);
      hilog.info(0, TAG, 'card %{public}s updated status=%{public}s active=%{public}d',
        formId, payload.status, payload.active);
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
    let raw: string = '';
    try {
      const prefs: preferences.Preferences = preferences.getPreferencesSync(this.context, { name: PREFS_GW });
      raw = prefs.getSync(KEY_URL, '') as string;
    } catch (e) {
      hilog.warn(0, TAG, 'read gateway_url failed: %{public}s', (e as Error).message);
    }
    const base: string = normalizeBase(raw);
    return base.length > 0 ? base : LOCAL_BASE;
  }

  /** RPC token：Asset 加密优先 → 老 preferences 明文兜底；空串表示网关未开鉴权 */
  private readToken(): string {
    let token: string = '';
    try {
      token = getSecure(this.context, KEY_TOKEN);
    } catch (e) {
      hilog.warn(0, TAG, 'secure token read failed: %{public}s', (e as Error).message);
    }
    if (token.length === 0) {
      try {
        const prefs: preferences.Preferences = preferences.getPreferencesSync(this.context, { name: PREFS_GW });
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
    } catch (e) {
      hilog.warn(0, TAG, 'load last snapshot failed: %{public}s', (e as Error).message);
    }
    return p;
  }

  /** 落盘成功快照（仅 ok/idle，off 不写，避免离线时覆盖最后一次可见数据） */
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

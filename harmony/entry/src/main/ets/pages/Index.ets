// XDownload 鸿蒙壳 · 网关代下模式
// ① 未配置网关 → 网关配置页（地址 + 可选 rpc-token，@ohos.data.preferences 持久化，含连接测试）
// ② 已配置 → 全屏 ArkWeb 加载网关 WebUI（非网关域名外跳系统浏览器；加载失败显示错误页可回配置态）
import { webview } from '@kit.ArkWeb';
import { preferences } from '@kit.ArkData';
import { http } from '@kit.NetworkKit';
import { abilityAccessCtrl, bundleManager, common, PermissionRequestResult, Permissions, Want } from '@kit.AbilityKit';
import { hilog } from '@kit.PerformanceAnalysisKit';
import { mediaquery, display } from '@kit.ArkUI';
// F8-haptic-20261212：触觉反馈——@ohos.vibrator（@kit.SensorServiceKit 再导出）
import { vibrator } from '@kit.SensorServiceKit';
// API 19 兼容：该 SDK @kit.CoreFileKit 导出名为 fileIo（fs 别名自更高 SDK 版本引入）
import { fileIo as fs } from '@kit.CoreFileKit';
import { getSecure, setSecure, auditPrefsKeys } from '../common/securestore';
// W-19（1.4.21 热修）：旧壳导出映射/构造（xdownload-legacy-export@1 / manifest@1）
import {
  SCHEMA_TASKS, LegacyTask, ManifestFile, mapDetailToTask, buildTasksJson, buildManifestJson, hostOnly
} from '../common/legacyexport';
// I18N-20261203：UI 文案四语言化（跟随系统语言）；MOBUI-20261210 扩为 zh-CN/zh-TW/en/ko 四套
import { t, tf } from '../common/i18n';
// MOBUI-20261210 F2：系统分享接收（want 解析 + WebUI 桥 JS 常量；
// KEY_SHARE_PULSE 由 EntryAbility 写入，页面侧以 @StorageProp('xd_share_pulse') 字面量监听）
import { KEY_PENDING_SHARE, JS_PLATFORM_INJECT, jsCheckNxdOpen, jsCallNxdOpen } from '../common/sharebridge';
// F8-CARD-20261212：桌面卡片点按（want.parameters.from）→ 定位回任务页
import { KEY_OPEN_TASK, jsReturnToTasks } from '../common/sharebridge';
// MOBUI-F1-20261211（§7 F1）：默认网络计费判定 → window.nxdOnNetworkMetered(<bool>)
import { MeteredKind, currentMeteredKind, jsMeteredCall, startNetWatch, stopNetWatch } from '../common/netmeter';
// MOBUI-F3-20261211（§7 F3 / §8 回传桥）：通知中心（常驻进度/完成/点击拉起 UIAbility）
import {
  NOTIFY_ID_ENGINE, NOTIFY_ID_ENGINE_DONE, NOTIFY_ID_GW2_CONN, NOTIFY_ID_HANDOFF,
  cancel, primeClickAgent, publish, requestNotifyPermission
} from '../common/dlnotify';
// MOBUI-F3-20261211：引擎进度数据源（整体速度 + 当前任务）
import { EngineFinished, EngineSnapshot, EngineWatch, fmtSpeed } from '../common/enginewatch';
// R1-SHELL-20261222（2.0 架构）：gatewaybridge 纯函数面接线——7 方法/7 回推 + 错误映射/URL 判定单源
import {
  classifyUrl, engineStatusJson, mapErrorCode, mapLegacyExportCode, normalizeGatewayBase,
  parseShareUrls, sanitizeFileName, taskUpsertJson, NxdError
} from '../common/gatewaybridge';
// GW-WIRE-20261222：网关 RPC 数据面（/gw/pair 配对 + /gw/rpc v2 信封 + /gw/events SSE）
import { GwGatewayClient, GwEventStream } from '../common/gwrpc';
import { GwPairOutcome, validatePersistedPair } from '../common/gwproto';
// PAIR-PREFILL-20261222（E2E 窗二前置）：配对页 debug prefill（xdPairHost/Port/Token/AutoSubmit）
import { PairPrefill, buildPairPrefillUrl } from '../common/pairprefill';
// F8-CARD-PUSH-20261212：桌面卡片实时推送（App 侧主动 updateForm，见 pushCardOnTick）
import SpeedCardAbility, { CardPayload } from '../form/SpeedCardAbility';
const PREFS_NAME: string = 'xdownload_gateway';
const KEY_URL: string = 'gateway_url';
const KEY_TOKEN: string = 'rpc_token';
const TAG: string = 'xdownload-hap';

// F8-haptic-20261212：触觉反馈（与 Android 壳同名同语义——prefs 名 'xd-shell'，键 'haptic'，默认 true）
const HAPTIC_PREFS_NAME: string = 'xd-shell';
const KEY_HAPTIC: string = 'haptic';
const PERM_VIBRATE: Permissions = 'ohos.permission.VIBRATE';
// kind → 时长（ms），与 Android MainActivity HAPTIC_MS_* 逐值对齐
const HAPTIC_MS_CONFIRM: number = 12;   // pause / resume：轻确认
const HAPTIC_MS_DELETE: number = 20;    // delete：略重
const HAPTIC_MS_DONE: number = 25;      // done：最长，完成感
const HAPTIC_MS_FALLBACK: number = 10;  // 未知 kind（含旧版 WebUI 传值）

// F8-CARD-PUSH-20261212：桌面卡片推送节流门限（毫秒）
/** 推送节流窗口：同一张卡 5s 内不重复 updateForm（引擎轮询一拍 5s，故每拍至多一帧） */
const CARD_PUSH_MIN_MS: number = 5000;
/** 空闲心跳：进入空闲后 30s 推一帧 status:'idle' 即可（无意义刷屏会白耗卡片进程唤醒） */
const CARD_IDLE_HEARTBEAT_MS: number = 30000;
/** R-20261212-005：卡片完成态词条（与 form/SpeedCardAbility.ets 的 STATUS_DONE 同一字面量） */
const CARD_STATUS_DONE: string = 'done';

/** F8-haptic：window.XdShell 注入语句——方法转发到 javaScriptProxy 对象 nxd（幂等，可重复注入）。
 *  独立注入而不注册第二个 javaScriptProxy：本 SDK 对象注册以单对象为准，复用 nxd 最稳。
 *  v1.4.17 复审 nit 1/2：
 *   ① `setHaptic` **透传 nxd 的真实返回值**（去掉 `!== false` 强转）——否则 WebUI 永远只看到布尔，
 *      「桥返回非布尔 → 回读 getHaptic」的兜底分支成死代码；`getHaptic` 则把非布尔归一成 `true`
 *      （与壳侧默认开一致），保证 WebUI 回读拿到的仍是真布尔，不会把 `undefined` 当「关」。
 *   ② 失败路径**不留残骸**：nxd 未就绪（或三方法不全）时先 `delete window.XdShell` 再 return false，
 *      只有三个方法全部挂好才赋值 —— 避免平台上出现"存在但不可用"的空壳对象。
 *  返回值：`true` = 注入完整，`false` = 未注入（调用方据此 200ms 补一次重试）。 */
const JS_XDSHELL_INJECT: string =
  "(function(){try{var b=window.nxd;" +
  "if(!b||typeof b.vibrate!=='function'||typeof b.getHaptic!=='function'||typeof b.setHaptic!=='function'){" +
  "try{delete window.XdShell;}catch(e0){window.XdShell=undefined;}return false;}" +
  "var s=window.XdShell||{};" +
  "s.vibrate=function(kind){try{b.vibrate(String(kind||''));}catch(e){}};" +
  "s.getHaptic=function(){try{var v=b.getHaptic();return (v===true||v===false)?v:true;}catch(e){return true;}};" +
  "s.setHaptic=function(on){try{return b.setHaptic(!!on);}catch(e){return false;}};" +
  "window.XdShell=s;return true;" +
  "}catch(e){return false;}})();";

// W-19（方案 B，LEAD 2026-12-20 22:56 裁定②）：壳注入小 JS——网关 WebUI 不改，任务页注入
// 「导出任务(JSON)」浮动按钮 + 一次性说明条；点击经 nxd.exportLegacy 走壳侧导出链路。
// 幂等（按钮已存在即 return true），nxd.exportLegacy 未就绪返回 false 由壳侧 200ms 重试一次。
const JS_MIGRATE_INJECT: string =
  "(function(){try{var b=window.nxd;" +
  "if(!b||typeof b.exportLegacy!=='function'){return false;}" +
  "if(document.getElementById('nxd-legacy-export-btn')){return true;}" +
  "var mk=function(txt){var e=document.createElement('button');e.textContent=txt;" +
  "e.style.cssText='position:fixed;left:12px;bottom:calc(76px + env(safe-area-inset-bottom));" +
  "z-index:2147483000;padding:10px 16px;border-radius:24px;border:none;background:#8b5cf6;" +
  "color:#fff;font-size:13px;box-shadow:0 2px 8px rgba(0,0,0,.35);';return e;};" +
  "var btn=mk('\\u5bfc\\u51fa\\u4efb\\u52a1(JSON)');" +
  "btn.id='nxd-legacy-export-btn';" +
  "btn.onclick=function(){try{b.exportLegacy('{}');}catch(e){}};" +
  "(document.body||document.documentElement).appendChild(btn);" +
  "var tip=document.createElement('div');" +
  "tip.id='nxd-legacy-export-tip';" +
  "tip.style.cssText='position:fixed;left:12px;bottom:calc(124px + env(safe-area-inset-bottom));" +
  "z-index:2147483000;max-width:300px;padding:8px 12px;border-radius:10px;background:rgba(0,0,0,.78);" +
  "color:#e5e7eb;font-size:11px;line-height:1.5;';" +
  "tip.textContent='\\u51ed\\u636e\\u4e0d\\u5bfc\\u51fa\\uff1b\\u5c06\\u5bfc\\u51fa\\u4efb\\u52a1\\u5217\\u8868 JSON \\u4f9b\\u65b0\\u7248\\u201c\\u4ece\\u65e7\\u7248\\u5bfc\\u5165\\u201d\\u4f7f\\u7528';" +
  "(document.body||document.documentElement).appendChild(tip);" +
  "setTimeout(function(){try{var t=document.getElementById('nxd-legacy-export-tip');" +
  "if(t){t.remove();}}catch(e){}},6000);" +
  "return true;}catch(e){return false;}})();";

// MOBUI-20261210：品牌 token 对齐设计方案 §4.1（暗色主题列），替换原硬编码色板
const THEME_BG: string = '#0f1115';        // --xd-bg（暗色）
const THEME_CARD: string = '#171a20';      // --xd-surface（暗色；原 #171a21 修正为方案表值）
const THEME_TEXT: string = '#e5e7eb';      // --xd-text（暗色）
const THEME_SUB: string = '#9ca3af';       // --xd-muted（暗色）
const THEME_DIM: string = '#6b7280';       // --xd-muted（浅色档，占位/页脚更弱级）
const THEME_ACCENT: string = '#8b5cf6';    // --xd-primary 品牌紫（原 #F0961E 橙 → 品牌化）
const THEME_WARN: string = '#F0961E';      // --m-warn（原橙降级为警示色，仅警示场景）
const THEME_BORDER: string = 'rgba(255,255,255,0.18)'; // --bd（暗色硬边框，§4.1）
const THEME_ERR: string = '#e05a5a';       // 语义色·错误（§4.1 收编，沿用）
const THEME_OK: string = '#58c07a';        // 语义色·成功（§4.1 收编，沿用）

/** FILEDL-20261203：window.nxd 桥接口（API 19 javaScriptProxy 对象注册用）
 *  F8-haptic-20261212：新增 vibrate/getHaptic/setHaptic，经 window.XdShell 转发给 WebUI
 *  W-19：新增 exportLegacy(optionsJson)——旧壳导出链路（壳侧写盘，回调经 runJavaScript 回推） */
interface NxdBridge {
  downloadTask: (taskId: string, fileName: string) => string;
  vibrate: (kind: string) => void;
  getHaptic: () => boolean;
  setHaptic: (enabled: boolean) => boolean;
  exportLegacy: (optionsJson: string) => string;
  /** R1-SHELL（2.0 桥 7 方法）：分享/剪贴板直建任务——壳侧 parseShareUrls 校验后转发 WebUI nxdOpenNewTask */
  openNewTask: (urls: string[]) => void;
  /** R1-SHELL（2.0 桥 7 方法）：网关引擎快照 JSON（engineStatusJson 单源；无快照时 '{}'） */
  engineStatus: () => string;
}

/**
 * F8-CARD-PUSH-20261212：EngineSnapshot → 卡片 payload。
 *
 * 与 form/SpeedCardAbility.ets `snapshotOf()` **同结构同语义**（speed/task/progress/status/active），
 * 使"Ability 自己拉取"与"App 主动推送"两条链路写进卡片的字段完全一致，卡片页无需分支：
 *   · 无活动任务 → status=idle + speed 零值 + task 空 + progress 0；
 *   · 有活动任务 → status=ok，speed=fmtSpeed(整体速度)，progress=首任务百分比（总长未知时 0），
 *     task="名称 N%"（名称空则只留 "N%"），多任务追加 "  +其余数"（与 snapshotOf 逐字一致）。
 */
function cardPayloadOf(snap: EngineSnapshot): CardPayload {
  const p: CardPayload = new CardPayload();
  p.active = snap.active > 0 ? snap.active : 0;
  if (p.active === 0) {
    p.status = 'idle';
    p.speed = fmtSpeed(0);
    p.task = '';
    p.progress = 0;
    return p;
  }
  p.status = 'ok';
  p.speed = fmtSpeed(snap.speed);
  const pct: number = snap.pct >= 0 ? Math.min(100, snap.pct) : 0;
  p.progress = pct;
  const name: string = snap.name ?? '';
  if (name.length > 0) {
    p.task = snap.pct >= 0 ? `${name} ${pct}%` : name;
  } else {
    p.task = snap.pct >= 0 ? `${pct}%` : '';
  }
  if (p.active > 1) {
    p.task = p.task + '  +' + String(p.active - 1);
  }
  return p;
}

// ─── 全屏网关 Web 容器 ────────────────────────────────────────────
@Component
struct GatewayWebView {
  @Prop webUrl: string = '';

  /** W-19：导出单飞标志（进行中重复触发回 E_BUSY）。 */
  private exportBusy: boolean = false;
  @Prop gatewayHost: string = '';
  // FILEDL-20261203：回传链 B/C 段——nxd.downloadTask 下载 URL 基址与鉴权 token
  @Prop gwBase: string = '';
  @Prop rpcToken: string = '';
  @Link webError: boolean;
  @Link webErrMsg: string;
  onReconfigure: () => void = () => { };
  // P3-R1-20261220：R1 迁移说明入口（由 Index 弹出内置迁移说明面板）
  onShowMigrate: () => void = () => { };
  private controller: webview.WebviewController = new webview.WebviewController();
  // MOBUI-20261210：系统深浅色跟随（EntryAbility onConfigurationUpdate 经 AppStorage 同步）
  @StorageProp('xd_sys_theme') @Watch('onSysThemeChange') sysTheme: string = '';
  // MOBUI-20261210 F2：分享到达脉冲（EntryAbility onNewWant 经 AppStorage 通知页面重新 drain）
  @StorageProp('xd_share_pulse') @Watch('onSharePulse') sharePulse: number = 0;
  // F8-CARD-20261212：桌面卡片点按脉冲（EntryAbility.handleOpenTaskWant 写入 → 回到任务页）
  @StorageProp('xd_open_task_pulse') @Watch('onOpenTaskPulse') openTaskPulse: number = 0;
  // F8-CARD-PUSH-20261212：卡片推送状态机（节流时间戳 + 上拍活动数 + 内容签名）
  /** App 侧 updateForm 用的 Context（aboutToAppear 取 host context 缓存） */
  private cardCtx?: common.UIAbilityContext;
  /** 上次推送时刻（ms；0 = 从未推过，用于首帧 / 空闲心跳判定） */
  private cardPushAt: number = 0;
  /** 上拍活动任务数（用于"下载完成"边沿：N>0 → 0） */
  private cardActivePrev: number = 0;
  /** 上拍已推送内容签名（速度+任务+进度+状态+活动数；用于"速度变化"判定，只在实际推送后更新） */
  private cardSigPrev: string = '';
  /** 在途闸：上一帧 updateForm 未回则本拍跳过，避免卡片进程被叠加唤醒 */
  private cardPushing: boolean = false;
  // MOBUI-BACK-20261211（§5）：系统返回请求脉冲（Index.onBackPress 递增 → 本组件执行返回栈）
  @StorageProp('xd_back_req') @Watch('onBackRequest') backReq: number = 0;
  // 已写入 WebUI 并刷新生效的主题值（防 onPageEnd→refresh→onPageEnd 死循环）
  @State lastThemeApplied: string = '';
  // MOBUI-F3-20261211（§7 F3）：引擎进度轮询器（整体速度 + 当前任务 → 常驻通知）
  private engWatch: EngineWatch = new EngineWatch();
  // GW-WIRE-20261222：v2 数据面（配对通过后启动；与 EngineWatch 轮询链路并存，SSE 事件驱动）
  @Prop gw2Paired: boolean = false;
  private gw2Client: GwGatewayClient | null = null;
  private gw2Stream: GwEventStream | null = null;
  // R1-SHELL（2.0 回推面 7/7）：最近一拍引擎快照 JSON——nxd.engineStatus() 读数 + nxdOnEngineState 回推体
  private lastSnapJson: string = '{}';
  // 常驻进度通知是否在通知栏（空闲/销毁时据此撤销，避免悬挂"下载中"）
  private engOngoing: boolean = false;
  // F8-haptic-20261212：触觉偏好 preferences（'xd-shell'）+ VIBRATE 运行时申请去重
  private hapticPrefs?: preferences.Preferences;
  private vibratePermReady: boolean = false;
  private vibratePermAsked: boolean = false;

  /** MOBUI-F1/F3-20261211：进入 Web 态——通知授权与点击 agent、网络计费监听、引擎进度轮询 */
  aboutToAppear(): void {
    const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
    // F8-CARD-PUSH-20261212：缓存 Context 供卡片推送使用（preferences 读 formId 列表 + formProvider）
    this.cardCtx = ctx;
    // 通知授权（首次）+ 点击通知拉起 UIAbility 的 WantAgent
    requestNotifyPermission(ctx);
    primeClickAgent(ctx);
    // §7 F1：默认网络能力变化 → window.nxdOnNetworkMetered(<bool>)
    startNetWatch((metered: boolean): void => {
      this.pushMetered(metered);
    });
    // §7 F3：引擎进度 → 通知栏（整体速度 + 当前任务）
    this.startEngineWatch();
    // GW-WIRE-20261222：v2 数据面（配对通过才启动；SSE 事件 → nxdOnTaskUpsert/nxdOnEngineState）
    this.startGw2DataPlane();
  }

  /** 页面销毁：反注册网络监听（§7 F1 要求）+ 停轮询 + 撤常驻通知 + 停 v2 数据面 */
  aboutToDisappear(): void {
    stopNetWatch();
    this.engWatch.stop();
    this.stopGw2DataPlane();
    if (this.engOngoing) {
      cancel(NOTIFY_ID_ENGINE);
      this.engOngoing = false;
    }
  }

  /** §7 F1：计费判定回推 WebUI（app.js 已有提示条 + toast，WebUI 侧零改动） */
  private pushMetered(metered: boolean): void {
    try {
      this.controller.runJavaScript(jsMeteredCall(metered)).catch(() => {
      });
      hilog.info(0, TAG, 'metered → WebUI: %{public}s', metered ? 'true' : 'false');
    } catch (e) {
      // controller 未附着 → onPageEnd 会再补一次
    }
  }

  /** §7 F3：启动引擎进度轮询（网关基址缺失则跳过） */
  private startEngineWatch(): void {
    const base: string = this.normalizeGwBase(this.gwBase);
    if (base.length === 0) {
      return;
    }
    this.engWatch.start(base, this.rpcToken, (snap: EngineSnapshot): void => {
      this.onEngineSnapshot(snap);
    });
  }

  /** GW-WIRE-20261222：启动 v2 数据面（配对通过 + 基址/token 齐备；失败静默，轮询链路仍可用）。 */
  private startGw2DataPlane(): void {
    if (!this.gw2Paired) {
      return; // legacy R1 网关（无 /gw/pair）不启动，避免无谓重连噪声
    }
    const base: string = this.normalizeGwBase(this.gwBase);
    const token: string = this.rpcToken;
    if (base.length === 0 || token.length === 0) {
      return;
    }
    this.stopGw2DataPlane();
    this.gw2Client = new GwGatewayClient(base, token);
    const stream: GwEventStream = new GwEventStream(this.gw2Client, {
      onTaskUpsert: (taskJson: string): void => {
        // v2 TaskSummary（XdModelsV2 全量字段语义）→ WebUI nxdOnTaskUpsert
        this.pushExportJs(`window.nxdOnTaskUpsert && window.nxdOnTaskUpsert(${taskJson});`);
      },
      onEngineState: (state: string): void => {
        this.pushExportJs(`window.nxdOnEngineState && window.nxdOnEngineState(${JSON.stringify(state)});`);
      },
      onTaskNotify: (kind: string, name: string): void => {
        // task.notify 终态 → 通知面 dlnotify（常驻进度/卡片仍由 EngineWatch 链路承担）
        if (kind === 'completed') {
          publish(NOTIFY_ID_ENGINE_DONE, t('notice.engDoneTitle'),
            tf('notice.engDoneText', [name]), '', false);
        } else if (kind === 'failed') {
          publish(NOTIFY_ID_ENGINE_DONE, t('notice.engFailTitle'),
            tf('notice.engFailText', [name]), '', false);
        }
      },
      onResync: (count: number, reset: boolean): void => {
        hilog.info(0, TAG, 'gw2 resync count=%{public}d reset=%{public}s seq-served',
          count, reset ? 'true' : 'false');
      },
      onConnState: (state: string): void => {
        // GW-ROBUST-20261223：连接状态机 → WebUI nxdOnGwConnState（reconnecting/degraded/
        // connected；degraded = 连续失败 ≥3，提示「检查 PC 网关」；恢复 connected 即 UI 恢复）
        hilog.info(0, TAG, 'gw2 conn state → WebUI: %{public}s', state);
        this.pushExportJs(`window.nxdOnGwConnState && window.nxdOnGwConnState(${JSON.stringify(state)});`);
        if (state === 'degraded') {
          publish(NOTIFY_ID_GW2_CONN, t('gw2.degraded'), '', '', false);
        } else if (state === 'connected') {
          cancel(NOTIFY_ID_GW2_CONN);
        }
      }
    });
    this.gw2Stream = stream;
    stream.start().catch((e: Error) => {
      hilog.warn(0, TAG, 'gw2 stream start failed: %{public}s', e.message);
    });
    hilog.info(0, TAG, 'gw2 data plane started base=%{public}s', base);
  }

  /** GW-WIRE-20261222：停 v2 数据面（页面销毁/重启前；stop 后在途回调由 stopped 闸丢弃）。 */
  private stopGw2DataPlane(): void {
    if (this.gw2Stream !== null) {
      this.gw2Stream.stop();
      this.gw2Stream = null;
    }
    this.gw2Client = null;
  }

  /** §7 F3：快照 → 常驻进度通知（2002）/ 任务结束通知（2003） */
  private onEngineSnapshot(snap: EngineSnapshot): void {
    try {
      if (snap.active > 0) {
        // 标题=整体速度，正文=当前任务 + 进度，附加行=其余任务数
        const title: string = tf('notice.engTitle', [fmtSpeed(snap.speed)]);
        const body: string = snap.pct >= 0
          ? tf('notice.engText', [snap.name, String(snap.pct)])
          : tf('notice.engTextUnknown', [snap.name]);
        const more: string = snap.active > 1 ? tf('notice.engMore', [String(snap.active - 1)]) : '';
        publish(NOTIFY_ID_ENGINE, title, body, more, true);
        this.engOngoing = true;
      } else if (this.engOngoing) {
        // 全部任务结束 → 撤销常驻通知（终态通知由 2003 承接）
        cancel(NOTIFY_ID_ENGINE);
        this.engOngoing = false;
      }
      for (let i = 0; i < snap.finished.length; i++) {
        const item: EngineFinished = snap.finished[i];
        if (item.ok) {
          publish(NOTIFY_ID_ENGINE_DONE, t('notice.engDoneTitle'),
            tf('notice.engDoneText', [item.name]), '', false);
        } else {
          publish(NOTIFY_ID_ENGINE_DONE, t('notice.engFailTitle'),
            tf('notice.engFailText', [item.name]), '', false);
        }
      }
    } catch (e) {
      hilog.warn(0, TAG, 'engine notify failed: %{public}s', (e as Error).message);
    }
    // R1-SHELL（2.0 回推面 6/7、7/7）：快照 JSON → nxd.engineStatus() 读数 + nxdOnEngineState；
    // 终态条目 → nxdOnTaskUpsert（v2 预留载荷 taskUpsertJson）
    this.lastSnapJson = engineStatusJson(snap.active, snap.speed, snap.pct, snap.name ?? '');
    this.pushEngineState();
    for (let i = 0; i < snap.finished.length; i++) {
      this.pushTaskUpsert(snap.finished[i]);
    }
    // F8-CARD-PUSH-20261212：同一拍把快照推给桌面卡片（自带节流/边沿判定，失败不影响通知）
    this.pushCardOnTick(snap);
  }

  /** R1-SHELL：nxdOnEngineState 回推（pushExportJs 自带 guard + 静默容错）。 */
  private pushEngineState(): void {
    this.pushExportJs(`window.nxdOnEngineState && window.nxdOnEngineState(${this.lastSnapJson});`);
  }

  /** R1-SHELL：nxdOnTaskUpsert 回推（终态 completed/failed；全量 TaskSummary 待 XdModelsV2 RPC 接入）。 */
  private pushTaskUpsert(item: EngineFinished): void {
    this.pushExportJs(`window.nxdOnTaskUpsert && window.nxdOnTaskUpsert(${taskUpsertJson(item.name, item.ok)});`);
  }

  /**
   * F8-CARD-PUSH-20261212：桌面卡片实时推送 —— 在引擎轮询每一拍（common/enginewatch.ets
   * POLL_MS=5000 的 tick 回调）里判定"该不该推"，推则调 SpeedCardAbility.pushToForms()。
   *
   * 为什么要有这条链路：卡片提供方只有 ①onAddForm ②onUpdateForm(系统 30min) ③onFormEvent(手点)
   * 三个时机，App 运行中速度变化根本推不到卡面 → 卡面停在初值。故由 App 侧主动 updateForm。
   *
   * 三时机（用时间戳 + 上拍计数 + 内容签名实现，全部单拍内判定，无额外定时器）：
   *   ① 速度变化：存在活动任务 **且** 内容签名(状态|速度|任务|进度|活动数) 与上拍不同 → 推；
   *      受 CARD_PUSH_MIN_MS=5s 节流（窗口内改变化只记不推，签名不更新 → 下一拍补推，不丢变化）。
   *   ② 下载完成：活动数 cardActivePrev>0 → 本拍 0 的**边沿** → 必推一帧，**不受节流限制**
   *      （语义跳变，宁多一帧也不让卡面停在"下载中 N%"）。R-20261212-005：这一帧不再是无条件
   *      idle，而是先查 `aria2.tellStopped` 取最近完成项 → 推 **done**（「已完成」+ 任务名 + 100%
   *      + 速度「—」）；查不到 complete 才退化成 idle。推完 cardPushAt 随之刷新，
   *      于是下一次空闲心跳自然顺延 30s（done 帧至少停留 30s，不会被下一拍立刻盖掉）。
   *   ③ 空闲心跳：无活动任务且（从未推过 或 距上次推送 ≥30s）→ 推一帧；R-005 起同样先问一次
   *      tellStopped：有 lastDone 就继续推 done（"真实空闲"= 无活动任务**且**无 lastDone 才推 idle），
   *      窗口内重复的空闲拍**一律不推**（避免每 5s 白唤醒卡片进程）。
   *
   * 闸：cardPushing（在途未回不叠拍）、cardCtx 未就绪不推（aboutToAppear 之前不会进来，双保险）。
   * 失败：pushToForms 内部逐卡 warn 不抛；pushCardFrame 只兜"查完成态/构造异常"。
   */
  private pushCardOnTick(snap: EngineSnapshot): void {
    const ctx: common.UIAbilityContext | undefined = this.cardCtx;
    // Context 未就绪（页面还没起来）→ 什么都不推；**不更新上拍计数**，等真正能推的那拍再判边沿。
    // 在途闸命中同理：保持 cardActivePrev 不变，「完成边沿」留给闸放开后的下一拍，不被吞掉。
    if (ctx === undefined || this.cardPushing) {
      return;
    }
    const now: number = Date.now();
    const payload: CardPayload = cardPayloadOf(snap);
    const sig: string = `${payload.status}|${payload.speed}|${payload.task}|${payload.progress}|${payload.active}`;
    const wasActive: boolean = this.cardActivePrev > 0;
    const isActive: boolean = payload.active > 0;
    const sincePush: number = this.cardPushAt === 0 ? Number.MAX_SAFE_INTEGER : now - this.cardPushAt;
    let reason: string = '';
    if (wasActive && !isActive) {
      reason = 'finish';            // ② 完成边沿（优先判定，独立于节流）→ done 帧，见 pushCardFrame
    } else if (isActive && sig !== this.cardSigPrev) {
      if (sincePush >= CARD_PUSH_MIN_MS) {
        reason = 'speed';           // ① 速度/进度变化
      }
    } else if (!isActive && sincePush >= CARD_IDLE_HEARTBEAT_MS) {
      reason = 'idle';              // ③ 空闲心跳（含首帧：cardPushAt=0 时 sincePush 取极大值）
    }
    this.cardActivePrev = snap.active;
    if (reason.length === 0) {
      return;
    }
    this.cardPushAt = now;
    this.cardSigPrev = sig;         // 只有真正推送才更新签名：被节流挡掉的变化留给下一拍
    this.cardPushing = true;
    this.pushCardFrame(ctx, reason, payload);
  }

  /**
   * R-20261212-005：送一帧到卡片。finish（完成边沿）与 idle（空闲心跳）两路都要先问一次
   * `aria2.tellStopped`：
   *   · 查到 complete → 推 done 帧（状态「已完成」/ 任务名 / 100% / 速度「—」，携带 lastDone 信息）；
   *   · 查不到 → 退化成 idle（真实空闲 = 无活动任务 **且** 无 lastDone）。
   * speed 路不查（活动任务 >0 时完成态无意义，省一次 RPC，也不给卡片进程加唤醒）。
   */
  private pushCardFrame(ctx: common.UIAbilityContext, reason: string, payload: CardPayload): void {
    if (reason !== 'finish' && reason !== 'idle') {
      this.sendCardFrame(ctx, reason, payload);
      return;
    }
    SpeedCardAbility.donePayloadOf(ctx).then((done: CardPayload) => {
      this.sendCardFrame(ctx, reason, done.status === CARD_STATUS_DONE ? done : payload);
    }).catch((e: Error) => {
      this.cardPushing = false;
      hilog.warn(0, TAG, 'card push %{public}s (done probe) failed: %{public}s', reason, e.message);
    });
  }

  /** 真正 updateForm 的一步（含在途闸复位与日志；失败只 warn，不影响下载） */
  private sendCardFrame(ctx: common.UIAbilityContext, reason: string, out: CardPayload): void {
    // R-20261212-005（复审 NIT）：done 帧单独留一条可 grep 的日志——真机复验判据
    // `hilog | grep "card push finish status=done"`，带上 lastDone 任务名便于与 tellStopped 对账。
    if (out.status === CARD_STATUS_DONE) {
      hilog.info(0, TAG, 'card push finish status=done active=%{public}d lastDone=%{public}s',
        out.active, out.lastDoneName);
    }
    SpeedCardAbility.pushToForms(ctx, out).then((ok: number) => {
      this.cardPushing = false;
      hilog.info(0, TAG, 'card push %{public}s ok=%{public}d status=%{public}s active=%{public}d speed=%{public}s',
        reason, ok, out.status, out.active, out.speed);
    }).catch((e: Error) => {
      this.cardPushing = false;
      hilog.warn(0, TAG, 'card push %{public}s failed: %{public}s', reason, e.message);
    });
  }

  /** MOBUI-20261210：系统深浅色变化 → localStorage['xd-theme'] + refresh（WebUI 预解析） */
  onSysThemeChange(): void {
    this.syncTheme(this.sysTheme);
  }

  /** 写主题并按需 refresh：仅值变化时刷新一次，防止 onPageEnd 回调自触发刷新 */
  private syncTheme(theme: string): void {
    if (theme !== 'dark' && theme !== 'light') {
      return;
    }
    // MOBUI-BACK-20261211（§4.3 主题三态修复）：先读 WebUI 现有设置——
    // 用户已显式选 light / dark / follow-system 时一律不覆写（follow-system 由
    // WebUI 侧 prefers-color-scheme 实时解析）；仅在从未设置（空串）时写入系统值。
    const probe: string = "(function(){try{return String(localStorage.getItem('xd-theme')||'')}catch(e){return ''}})()";
    try {
      this.controller.runJavaScript(probe).then((cur: string) => {
        const c: string = String(cur || '').trim();
        if (c.length > 0) {
          return; // 已有用户选择（含 follow-system）→ 尊重，不写
        }
        const js: string = `try{localStorage.setItem('xd-theme','${theme}')}catch(e){}`;
        try {
          this.controller.runJavaScript(js).then(() => {
            if (theme !== this.lastThemeApplied) {
              this.lastThemeApplied = theme;
              try {
                this.controller.refresh();
              } catch (e) {
                // controller 未附着 → 忽略
              }
            }
          }).catch(() => {
          });
        } catch (e) {
        }
      }).catch(() => {
      });
    } catch (e) {
      // 页面未就绪 → 静默（onPageEnd 会再同步）
    }
  }

  /** MOBUI-BACK-20261211（§5 返回栈）：系统返回 → WebUI 内部返回栈。
   *  Index.onBackPress 递增 xd_back_req，本组件执行 window.nxdAndroidBack()：
   *  弹层 → 详情页 → 设置二级页 → 批量态 → 左滑，逐级关闭；
   *  返回 false（内部无层可关）→ 退出 Ability（等同系统根页返回行为）。 */
  private onBackRequest(): void {
    const js: string = jsReturnToTasks();
    try {
      this.controller.runJavaScript(js).then((r: string) => {
        if (String(r || '').trim() !== 'true') {
          this.exitAbility();
        }
      }).catch(() => {
        this.exitAbility();
      });
    } catch (e) {
      this.exitAbility();
    }
  }

  private exitAbility(): void {
    try {
      const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
      ctx.terminateSelf();
    } catch (e) {
      hilog.warn(0, TAG, 'back exit failed: %{public}s', (e as Error).message);
    }
  }

  /** MOBUI-20261210：页面每次加载完成——平台标识注入 + 主题同步 + 分享转发 */
  private onPageLoaded(): void {
    try {
      // nxdPlatform="harmony-gw"（WebUI 平台分支：详情页"回传到手机"按钮等）
      this.controller.runJavaScript(JS_PLATFORM_INJECT).catch(() => {
      });
      // F8-haptic-20261212：window.XdShell（vibrate/getHaptic/setHaptic）——每次页面加载后重注入，
      // 供 WebUI 触觉设置行与关键操作轻震（与 Android 壳同名同语义）
      // v1.4.17 nit 2：nxd 注册可能晚于 onPageEnd → 注入返回 false 时 200ms 后补一次重试（最多一次）
      this.injectXdShell(0);
      // W-19（方案 B）：迁移导出入口注入（同款 200ms 重试一次）
      this.injectMigrate(0);
    } catch (e) {
    }
    this.syncTheme(this.sysTheme);
    this.drainPendingShare(0);
    // F8-CARD-20261212：冷启动卡片点按（脉冲在页面创建前已写入 → 不会触发 @Watch，这里补一次）
    this.drainOpenTask(0);
    // MOBUI-F1-20261211（§7 F1）：页面加载完成补一次网络计费初始态——
    // WebUI 需初始值才能决定计费提示条是否显示（监听回调只覆盖"变化"）
    const kind: MeteredKind = currentMeteredKind();
    if (kind !== 'unknown') {
      this.pushMetered(kind === 'metered');
    }
  }

  /** F8-haptic（v1.4.17 nit 2）：注入 window.XdShell，失败（nxd 未就绪/桥方法不全）时 200ms 后补一次重试。
   *  注入语句自身保证「失败不留空壳」（详见 JS_XDSHELL_INJECT）；这里只负责一次重试与告警。 */
  private injectXdShell(attempt: number): void {
    try {
      this.controller.runJavaScript(JS_XDSHELL_INJECT).then((r: string) => {
        if (String(r || '').trim() === 'true') {
          return;
        }
        if (attempt < 1) {
          setTimeout(() => this.injectXdShell(attempt + 1), 200);
        } else {
          hilog.warn(0, TAG, 'XdShell inject skipped: nxd bridge not ready (no retry left)');
        }
      }).catch(() => {
        if (attempt < 1) {
          setTimeout(() => this.injectXdShell(attempt + 1), 200);
        }
      });
    } catch (e) {
      // controller 未附着 → 由下一次 onPageEnd 再试
    }
  }

  /** W-19（方案 B）：注入迁移导出浮动入口；失败（nxd.exportLegacy 未就绪）200ms 后补一次重试。 */
  private injectMigrate(attempt: number): void {
    try {
      this.controller.runJavaScript(JS_MIGRATE_INJECT).then((r: string) => {
        if (String(r || '').trim() === 'true') {
          return;
        }
        if (attempt < 1) {
          setTimeout(() => this.injectMigrate(attempt + 1), 200);
        } else {
          hilog.warn(0, TAG, 'migrate inject skipped: nxd.exportLegacy not ready');
        }
      }).catch(() => {
        if (attempt < 1) {
          setTimeout(() => this.injectMigrate(attempt + 1), 200);
        }
      });
    } catch (e) {
      // controller 未附着 → 由下一次 onPageEnd 再试
    }
  }

  /** W-19：导出进度/结果回推 WebUI（页面已注入回调则生效；guard 防旧页无回调报错）。 */
  private pushExportJs(js: string): void {
    try {
      this.controller.runJavaScript(js).catch(() => {
      });
    } catch (e) {
    }
  }

  private pushExportProgress(phase: string, done: number, total: number): void {
    this.pushExportJs(`window.nxdOnExportProgress && window.nxdOnExportProgress(${JSON.stringify({
      phase: phase, done: done, total: total
    })});`);
  }

  private pushExportResult(ok: boolean, code: string, detail: string, dir: string,
    taskCount: number, fileCount: number, warnings: string[]): void {
    // R1-SHELL（错误映射接线）：遗留码经 mapLegacyExportCode 归一到 v2 20 码 + mapErrorCode
    // 出 NxdError（i18nKey/retryable 单源），与 ok/code 原值并排放回推体——WebUI 旧字段不动。
    const err: NxdError = mapErrorCode(mapLegacyExportCode(code), ok ? '' : detail);
    this.pushExportJs(`window.nxdOnExportResult && window.nxdOnExportResult(${JSON.stringify({
      ok: ok, code: code, detail: detail, dir: dir,
      taskCount: taskCount, fileCount: fileCount, warnings: warnings,
      errCode: err.code, errRetryable: err.retryable, errKey: err.i18nKey
    })});`);
  }

  /**
   * W-19：旧壳导出链路（网关模式；单飞，重复触发回 E_BUSY）。
   * ① 网关 RPC 取任务（aria2.tell* 取 gid → xdownload.getTaskDetail 逐条映射，白名单重建）；
   * ② picker.DocumentViewPicker 选目录（FOLDER_SELECT），失败/取消回退私有 filesDir/downloads/；
   * ③ 写 <base>/XDownload-export-<ts>/{tasks.json,manifest.json}（fs 流式，先 .part 后转正）；
   * ④ 结果回推 window.nxdOnExportResult（含 dir/taskCount/warnings）。
   * 凭据不导出：仅白名单重建；token 只用于本机 RPC 请求头，不落任何导出文件。
   */
  private async startLegacyExport(optionsJson: string): Promise<void> {
    if (this.exportBusy) {
      this.pushExportResult(false, 'E_BUSY', 'export in progress', '', 0, 0, []);
      return;
    }
    this.exportBusy = true;
    try {
      const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
      // 凭据兜底读取（与 startDownload 同款，仅用于本机 RPC，不落盘）
      let base: string = this.gwBase;
      let token: string = this.rpcToken;
      if (base.length === 0 || token.length === 0) {
        try {
          const p = preferences.getPreferencesSync(ctx, { name: PREFS_NAME });
          if (base.length === 0) {
            base = p.getSync(KEY_URL, '') as string;
          }
          if (token.length === 0) {
            token = getSecure(ctx, KEY_TOKEN);
          }
        } catch (e) {
        }
      }
      base = this.normalizeGwBase(base);
      if (base.length === 0 || token.length === 0) {
        this.pushExportResult(false, 'E_NO_GATEWAY', 'gateway not configured', '', 0, 0, []);
        return;
      }
      // ① 取 gid（active/waiting/stopped）
      const gids: string[] = [];
      const keysFilter: Array<string> = ['gid'];
      for (const m of ['aria2.tellActive', 'aria2.tellWaiting', 'aria2.tellStopped']) {
        const params: Array<Object> = (m === 'aria2.tellStopped')
          ? [0 as Object, 500 as Object, keysFilter as Object]
          : [0 as Object, 500 as Object, keysFilter as Object];
        const r = await this.rpcCall(base, token, m, params);
        if (r === null) {
          continue;
        }
        const rows = r as Array<Object> as Object;
        if (rows instanceof Array) {
          for (const row of (rows as Array<Object>)) {
            const rec = row as Record<string, string>;
            if (rec && rec['gid']) {
              gids.push(rec['gid']);
            }
          }
        }
      }
      if (gids.length === 0) {
        this.pushExportResult(false, 'E_EMPTY', 'no tasks from gateway', '', 0, 0, []);
        return;
      }
      // ② 逐条映射（白名单重建；敏感/不支持条目记 warnings）
      const tasks: LegacyTask[] = [];
      const warnings: string[] = [];
      let idx = 0;
      for (const gid of gids) {
        const detail = await this.rpcCall(base, token, 'xdownload.getTaskDetail', [gid as Object]);
        if (detail === null) {
          warnings.push(`task[${idx}] rpc-failed`);
          idx++;
          this.pushExportProgress('collect', idx, gids.length);
          continue;
        }
        const rec = detail as Record<string, Object>;
        const t = mapDetailToTask(rec, (w: string) => {
          warnings.push(`task[${idx}] ${w}`);
        });
        if (t !== null) {
          tasks.push(t);
        }
        idx++;
        this.pushExportProgress('collect', idx, gids.length);
      }
      if (tasks.length === 0) {
        this.pushExportResult(false, 'E_EMPTY', 'no exportable tasks', '', 0, warnings.length, warnings);
        return;
      }
      // ③ 目标目录：本 SDK DocumentSelectMode 无 FOLDER_SELECT（编译实证），picker 选目录列
      //    NOT_RUN（LEAD 裁定④：Harmony 导出能力并入 2.0）；本 inc 回退私有 filesDir/downloads/
      //    （导出文件随应用卸载清除，在结果回执中如实回报 dir）。
      const ts: string = this.exportTimestamp();
      let baseDir: string = `${ctx.filesDir}/downloads`;
      if (!baseDir.endsWith('/')) {
        baseDir += '/';
      }
      const exportDir: string = `${baseDir}XDownload-export-${ts}`;
      try {
        fs.mkdirSync(exportDir, true);
      } catch (e) {
      }
      // ④ 写三件套之两件（tasks.json + manifest.json；文件复制（files/）本轮不做——网关文件在远端，
      //    仅导出任务 JSON；manifest.files 恒空并在 warnings 记 files-not-exported）
      const now: number = Math.floor(Date.now() / 1000);
      const versionName: string = this.selfVersionName();
      const tasksJson: string = buildTasksJson(tasks, now, versionName, 'gateway');
      const manifest: string = buildManifestJson(now, versionName, 'gateway', hostOnly(base),
        [], warnings.concat(['files-not-exported']));
      const w1: boolean = await this.writeTextFile(`${exportDir}/tasks.json`, tasksJson);
      const w2: boolean = await this.writeTextFile(`${exportDir}/manifest.json`, manifest);
      if (!w1 || !w2) {
        this.pushExportResult(false, 'E_WRITE', `write failed dir=${exportDir}`, exportDir, 0, 0, warnings);
        return;
      }
      hilog.info(0, TAG, 'legacy export done: %{public}s tasks=%{public}d', exportDir, tasks.length);
      this.pushExportResult(true, 'OK', '', exportDir, tasks.length, 0, warnings);
    } catch (e) {
      hilog.error(0, TAG, 'legacy export fail: %{public}s', (e as Error).message);
      this.pushExportResult(false, 'E_INTERNAL', (e as Error).message, '', 0, 0, []);
    } finally {
      this.exportBusy = false;
    }
  }

  /** 网关 RPC 单次调用（token 仅入请求 URL，不落导出文件；失败返回 null）。 */
  private async rpcCall(gwBase: string, token: string, method: string,
    params: Array<Object>): Promise<Object | null> {
    const req = http.createHttp();
    try {
      const url: string = `${gwBase}jsonrpc?token=${encodeURIComponent(token)}`;
      const body: string = JSON.stringify({ jsonrpc: '2.0', id: 'legacy-export', method: method, params: params });
      const resp = await req.request(url, {
        method: http.RequestMethod.POST,
        header: { 'Content-Type': 'application/json' },
        extraData: body,
        connectTimeout: 8000,
        readTimeout: 15000
      });
      const text: string = String(resp.result);
      const parsed = JSON.parse(text) as Record<string, Object>;
      if (parsed && parsed['result'] !== undefined) {
        return parsed['result'];
      }
      return null;
    } catch (e) {
      hilog.warn(0, TAG, 'rpc %{public}s failed: %{public}s', method, (e as Error).message);
      return null;
    } finally {
      try {
        req.destroy();
      } catch (e) {
      }
    }
  }

  /** 文本文件写入（先 .part 后 fs.renameSync 转正：中断不留半成品正式名）。 */
  private async writeTextFile(path: string, text: string): Promise<boolean> {
    let file: fs.File | null = null;
    try {
      file = fs.openSync(`${path}.part`, fs.OpenMode.READ_WRITE | fs.OpenMode.CREATE | fs.OpenMode.TRUNC);
      fs.writeSync(file.fd, text);
      fs.closeSync(file);
      file = null;
      try {
        fs.renameSync(`${path}.part`, path);
      } catch (e) {
        // 已存在同名正式件：新时间戳目录下不应发生；保底覆盖式删除后重命名
        try {
          fs.unlinkSync(path);
        } catch (e2) {
        }
        fs.renameSync(`${path}.part`, path);
      }
      return true;
    } catch (e) {
      hilog.warn(0, TAG, 'write %{public}s failed: %{public}s', path, (e as Error).message);
      if (file !== null) {
        try {
          fs.closeSync(file);
        } catch (e2) {
        }
      }
      try {
        fs.unlinkSync(`${path}.part`);
      } catch (e2) {
      }
      return false;
    }
  }

  private exportTimestamp(): string {
    const d = new Date();
    const p = (n: number): string => (n < 10 ? `0${n}` : `${n}`);
    return `${d.getFullYear()}${p(d.getMonth() + 1)}${p(d.getDate())}-${p(d.getHours())}${p(d.getMinutes())}${p(d.getSeconds())}`;
  }

  /** 本应用 versionName（manifest 导出 appVersion 字段；bundleManager 同步读取，失败回退空串）。 */
  private selfVersionName(): string {
    try {
      const info = bundleManager.getBundleInfoForSelfSync(
        bundleManager.BundleFlag.GET_BUNDLE_INFO_DEFAULT);
      return info.versionName ?? '';
    } catch (e) {
      return '';
    }
  }

  onSharePulse(): void {
    this.drainPendingShare(0);
  }

  /** F8-CARD-20261212：卡片点按脉冲（热启动）→ 定位回任务页 */
  onOpenTaskPulse(): void {
    this.drainOpenTask(0);
  }

  /** MOBUI-20261210 F2：pending 分享 → window.nxdOpenNewTask。
   *  契约：函数未就绪时短轮询 10 次 × 200ms 再调（与 Android 壳一致），消费后清空 pending。 */
  private drainPendingShare(attempt: number): void {
    const urls: string = AppStorage.get<string>(KEY_PENDING_SHARE) ?? '';
    if (urls.length === 0) {
      return;
    }
    try {
      this.controller.runJavaScript(jsCheckNxdOpen()).then((r: string) => {
        if (r === 'fn') {
          // R1-SHELL：URL/kind 判定接线——parseShareUrls 校验 + classifyUrl 分 kind 记日志
          const valid: string[] = parseShareUrls(urls);
          const kinds: string[] = [];
          for (let i = 0; i < valid.length; i++) {
            kinds.push(classifyUrl(valid[i]));
          }
          try {
            this.controller.runJavaScript(
              jsCallNxdOpen(valid.length > 0 ? valid.join('\n') : urls)).catch(() => {
            });
          } catch (e) {
          }
          AppStorage.setOrCreate(KEY_PENDING_SHARE, '');
          hilog.info(0, TAG, 'share handed to WebUI (%{public}d line(s), kinds=%{public}s)',
            urls.split('\n').length, kinds.join(','));
        } else if (attempt < 10) {
          setTimeout(() => this.drainPendingShare(attempt + 1), 200);
        }
      }).catch(() => {
        if (attempt < 10) {
          setTimeout(() => this.drainPendingShare(attempt + 1), 200);
        }
      });
    } catch (e) {
      // controller 未附着 → 由下一次 onPageEnd / share pulse 再试
    }
  }

  /** F8-CARD-20261212：卡片点按 → 定位回任务页（消费 EntryAbility 写入的 KEY_OPEN_TASK）。
   *  与分享 drain 同款短轮询（控制器未附着 / 页面 JS 未就绪时 10 次 × 200ms 重试）；
   *  调用 WebUI 已有返回栈入口 window.nxdAndroidBack：'true' = 关掉了一层（设置/详情/弹层）
   *  并已回到任务页，'false' = 本来就在任务页。**无论如何都清空标记**，避免下次刷新重复触发；
   *  与系统返回键不同，这里不 exitAbility（卡片只要求"定位到任务页"，不该退出应用）。 */
  private drainOpenTask(attempt: number): void {
    const from: string = AppStorage.get<string>(KEY_OPEN_TASK) ?? '';
    if (from.length === 0) {
      return;
    }
    try {
      this.controller.runJavaScript(jsReturnToTasks()).then((r: string) => {
        AppStorage.setOrCreate(KEY_OPEN_TASK, '');
        hilog.info(0, TAG, 'card open from=%{public}s → task page (closed=%{public}s)',
          from, String(r || 'false'));
      }).catch(() => {
        if (attempt < 10) {
          setTimeout(() => this.drainOpenTask(attempt + 1), 200);
        }
      });
    } catch (e) {
      if (attempt < 10) {
        setTimeout(() => this.drainOpenTask(attempt + 1), 200);
      }
    }
  }

  /**
   * FILEDL-20261203（C 段）：回传到手机——WebUI「回传到手机」按钮经
   * javaScriptProxy nxd.downloadTask(taskId, fileName) 进入。
   * ① gateway_url/rpc_token 拼下载 URL：<gwBase>file?taskId=<gid>&token=<tok>
   *    （gwBase 形如 https://api.xdownload.cn/gw/，nginx 反代到引擎 /file）
   * ② @ohos.net.http requestInStream 流式下载：dataReceive 分块 fs.write 落盘
   * ③ 保存到 filesDir/downloads/<fileName>
   * ④ 完成发系统通知；进度经 controller.runJavaScript 回推 window.nxdOnProgress
   */
  private async startDownload(taskId: string, fileName: string): Promise<void> {
    const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
    let base: string = this.gwBase;
    let token: string = this.rpcToken;
    if (base.length === 0 || token.length === 0) {
      // 兜底：preferences/Asset 再读一次（组件重建/prop 未随配置刷新场景）
      try {
        if (base.length === 0) {
          const p = preferences.getPreferencesSync(ctx, { name: PREFS_NAME });
          base = p.getSync(KEY_URL, '') as string;
        }
        if (token.length === 0) {
          // 凭据加密迁移：rpc_token 改由 Asset 加密存储读取（securestore）
          token = getSecure(ctx, KEY_TOKEN);
        }
      } catch (e) {
        hilog.warn(0, TAG, 'dl prefs fallback failed: %{public}s', (e as Error).message);
      }
    }
    base = this.normalizeGwBase(base);
    if (base.length === 0) {
      hilog.error(0, TAG, 'dl refused: no gateway base');
      this.pushProgress(taskId, -1);
      this.notifyFail(fileName);
      return;
    }
    // 文件名防目录穿越：sanitizeFileName 单源（R1-SHELL，对齐 Android DownloadStore 语义）
    const safeName: string = sanitizeFileName(fileName);
    const url: string = `${base}file?taskId=${encodeURIComponent(taskId)}&token=${encodeURIComponent(token)}`;
    const dir: string = `${ctx.filesDir}/downloads`;
    try {
      fs.mkdirSync(dir);
    } catch (e) {
      // 目录已存在/已创建 → 忽略
    }
    const filePath: string = `${dir}/${safeName}`;
    hilog.info(0, TAG, 'dl start %{public}s → %{public}s', taskId, filePath);
    // MOBUI-20261210：下载开始通知（进度/完成经同 id 覆盖更新）
    this.notifyStart(safeName);
    let file: fs.File | null = null;
    let received: number = 0;
    let total: number = 0;
    let lastPush: number = -10;
    const req = http.createHttp();
    const closeFile = (): void => {
      if (file !== null) {
        try {
          fs.closeSync(file);
        } catch (e) {
        }
        file = null;
      }
    };
    try {
      file = fs.openSync(filePath, fs.OpenMode.READ_WRITE | fs.OpenMode.CREATE | fs.OpenMode.TRUNC);
      req.on('headersReceive', (headers: Object) => {
        try {
          const h = headers as Record<string, string>;
          const low: Record<string, string> = {};
          const keys = Object.keys(h);
          for (const k of keys) {
            low[k.toLowerCase()] = h[k];
          }
          total = Number(low['content-length'] || '') || 0;
        } catch (e) {
        }
      });
      req.on('dataReceive', (chunk: ArrayBuffer) => {
        if (chunk && chunk.byteLength > 0 && file !== null) {
          fs.writeSync(file.fd, chunk, { offset: received });
          received += chunk.byteLength;
          const pct: number = total > 0 ? Math.floor(received * 100 / total) : -1;
          if (pct >= 0 && (pct - lastPush >= 5 || pct >= 100)) {
            lastPush = pct;
            this.pushProgress(taskId, pct);
            // MOBUI-20261210：进度通知（与页内回推同节流，≥5%）
            this.notifyProgress(safeName, pct);
          }
        }
      });
      req.on('dataEnd', () => {
        closeFile();
        this.pushProgress(taskId, 100);
        this.notifyDone(safeName, filePath);
        hilog.info(0, TAG, 'dl done %{public}s bytes=%{public}d', taskId, received);
        req.destroy();
      });
      await req.requestInStream(url, {
        method: http.RequestMethod.GET,
        usingCache: false,
        connectTimeout: 10000,
        readTimeout: 60000,
        header: { 'Accept': '*/*' }
      });
    } catch (err) {
      const em = (err as Error).message;
      // R1-SHELL：回传失败归一 v2 E_NETWORK（i18nKey/retryable 单源；通知文本仍走 notice.*）
      const dlErr: NxdError = mapErrorCode('E_NETWORK', em);
      hilog.error(0, TAG, 'dl fail %{public}s: %{public}s (v2=%{public}s key=%{public}s)',
        taskId, em, dlErr.code, dlErr.i18nKey);
      closeFile();
      try {
        fs.unlinkSync(filePath);
      } catch (e) {
      }
      this.pushProgress(taskId, -1);
      this.notifyFail(safeName);
      req.destroy();
    }
  }

  /** 进度回推 WebUI：window.nxdOnProgress(gid, pct)；pct=-1 未知/失败 */
  private pushProgress(taskId: string, pct: number): void {
    try {
      const js: string =
        `window.nxdOnProgress && window.nxdOnProgress(${JSON.stringify(taskId)}, ${pct})`;
      this.controller.runJavaScript(js);
    } catch (e) {
      // 页面未就绪/控制器未附着 → 静默
    }
  }

  /** MOBUI-20261210：回传桥通知化——开始/进度/失败/完成四条通知路径共用
   *  同一 id（2001）覆盖式更新，通知栏始终单条滚动展示。文本型进度通知
   *  （downloadTemplate 各设备支持度不一，保守不启用，回退百分比文本）。
   *  MOBUI-F3-20261211：发布逻辑收口到 common/dlnotify（统一附带 wantAgent，
   *  点击通知拉起 UIAbility；通知授权与 cancel 时机同处维护）。 */
  private notifyText(title: string, text: string, additional: string = ''): void {
    publish(NOTIFY_ID_HANDOFF, title, text, additional, false);
  }

  /** 下载开始通知 */
  private notifyStart(name: string): void {
    this.notifyText(t('notice.dlStartTitle'), tf('notice.dlStartText', [name]));
  }

  /** 下载进度通知（≥5% 节流，调用方控制） */
  private notifyProgress(name: string, pct: number): void {
    this.notifyText(t('notice.dlStartTitle'), tf('notice.dlProgText', [name, String(pct)]));
  }

  /** 下载失败通知（终态覆盖"回传中"，避免通知栏悬挂误导） */
  private notifyFail(name: string): void {
    this.notifyText(t('notice.dlFailTitle'), tf('notice.dlFailText', [name]));
  }

  /** 完成系统通知（权限未授予时静默降级） */
  private notifyDone(name: string, path: string): void {
    this.notifyText(t('notice.dlDoneTitle'), tf('notice.dlDoneText', [name]), path);
  }

  /** F8-haptic-20261212：触觉开关（preferences 'xd-shell/haptic'，默认 true；
   *  读取失败按开处理——与 Android hapticEnabled() 的 runCatching 默认值一致） */
  private hapticEnabled(): boolean {
    try {
      if (!this.hapticPrefs) {
        const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
        this.hapticPrefs = preferences.getPreferencesSync(ctx, { name: HAPTIC_PREFS_NAME });
      }
      return (this.hapticPrefs.getSync(KEY_HAPTIC, true) as boolean) !== false;
    } catch (e) {
      hilog.warn(0, TAG, 'haptic prefs read failed: %{public}s', (e as Error).message);
      return true;
    }
  }

  /** F8-haptic：写开关并 flush，返回落盘后实际值（与 Android setHaptic 语义一致） */
  private setHapticPref(enabled: boolean): boolean {
    try {
      this.hapticEnabled(); // 确保 hapticPrefs 已初始化
      if (this.hapticPrefs) {
        this.hapticPrefs.putSync(KEY_HAPTIC, enabled);
        this.hapticPrefs.flush().catch(() => {
        });
      }
    } catch (e) {
      hilog.warn(0, TAG, 'setHaptic(%{public}s) failed: %{public}s', String(enabled), (e as Error).message);
    }
    return this.hapticEnabled();
  }

  /** F8-haptic：kind → 时长映射与 Android 对齐后短震；无马达/模拟器/权限缺失一律静默降级 */
  private vibrateFor(kind: string): void {
    if (!this.hapticEnabled()) {
      return; // 开关关闭：与 Android vibrateFor 首行一致
    }
    this.ensureVibratePermission();
    const k: string = (kind ?? '').trim();
    let ms: number = HAPTIC_MS_FALLBACK;
    if (k === 'pause' || k === 'resume') {
      ms = HAPTIC_MS_CONFIRM;
    } else if (k === 'delete') {
      ms = HAPTIC_MS_DELETE;
    } else if (k === 'done') {
      ms = HAPTIC_MS_DONE;
    }
    try {
      const effect: vibrator.VibrateTime = { type: 'time', duration: ms };
      const attr: vibrator.VibrateAttribute = { id: 0, usage: 'unknown' };
      vibrator.startVibration(effect, attr).then(() => {
        this.vibratePermReady = true;
      }).catch((err: Error) => {
        hilog.warn(0, TAG, 'vibrate(%{public}s) failed: %{public}s', k, err.message);
      });
    } catch (e) {
      hilog.warn(0, TAG, 'vibrate(%{public}s) failed: %{public}s', k, (e as Error).message);
    }
  }

  /** F8-haptic：VIBRATE 权限兜底申请（module.json5 声明为 system_grant，安装即授予；
   *  运行时申请仅覆盖 SDK/设备额外校验场景，失败只告警、不弹窗打断） */
  private ensureVibratePermission(): void {
    if (this.vibratePermReady || this.vibratePermAsked) {
      return;
    }
    this.vibratePermAsked = true;
    try {
      const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
      const at = abilityAccessCtrl.createAtManager();
      at.requestPermissionsFromUser(ctx, [PERM_VIBRATE]).then((res: PermissionRequestResult) => {
        const results: Array<number> = res.authResults;
        const ok: boolean = results.length > 0 && results[0] === 0;
        this.vibratePermReady = ok;
        if (!ok) {
          hilog.warn(0, TAG, 'VIBRATE permission not granted: %{public}s', JSON.stringify(results));
        }
      }).catch((err: Error) => {
        hilog.warn(0, TAG, 'VIBRATE request failed: %{public}s', err.message);
      });
    } catch (e) {
      hilog.warn(0, TAG, 'VIBRATE request failed: %{public}s', (e as Error).message);
    }
  }

  /** window.nxd 桥对象（javaScriptProxy 对象注册，API 19 兼容写法；
   *  F8-haptic：vibrate/getHaptic/setHaptic 供注入的 window.XdShell 转发） */
  private nxdProxy(): NxdBridge {
    const bridge: NxdBridge = {
      downloadTask: (taskId: string, fileName: string): string => {
        this.startDownload(taskId, fileName);
        return 'accepted';
      },
      vibrate: (kind: string): void => {
        this.vibrateFor(kind);
      },
      getHaptic: (): boolean => this.hapticEnabled(),
      setHaptic: (enabled: boolean): boolean => this.setHapticPref(enabled),
      exportLegacy: (optionsJson: string): string => {
        this.startLegacyExport(optionsJson);
        return 'accepted';
      },
      openNewTask: (urls: string[]): void => {
        // R1-SHELL（2.0 桥 6/7）：桥参数校验（parseShareUrls 过滤/去重/上限）→ WebUI nxdOpenNewTask；
        // 与分享接收同一条转发链（先回根再弹新建层的坑位规则由 WebUI 侧 jsCallNxdOpen 承接）
        const list: string[] = parseShareUrls(urls.join('\n'));
        if (list.length === 0) {
          hilog.warn(0, TAG, 'openNewTask: no valid url after parse');
          return;
        }
        try {
          this.controller.runJavaScript(jsCallNxdOpen(list.join('\n'))).catch(() => {
          });
        } catch (e) {
        }
        hilog.info(0, TAG, 'openNewTask → WebUI: %{public}s', list.join(' | '));
      },
      engineStatus: (): string => {
        // R1-SHELL（2.0 桥 7/7）：最近一拍引擎快照 JSON（engineStatusJson 单源；未轮询到时 '{}'）
        return this.lastSnapJson;
      }
    };
    return bridge;
  }

  /** 归一化网关基址：gatewaybridge.normalizeGatewayBase 单源实现（R1-SHELL 2.0 重构） */
  private normalizeGwBase(raw: string): string {
    return normalizeGatewayBase(raw);
  }

  private hostOf(raw: string): string {
    // 手动解析 authority（该 SDK 的 url.URL 无 scheme 属性，正则解析更稳）
    const s: string = raw.trim();
    if (s.length === 0) {
      return '';
    }
    const m = s.match(/^[a-zA-Z][a-zA-Z0-9+.\-]*:\/\/([^\/?#]+)/);
    if (!m) {
      return '';
    }
    let authority: string = m[1];
    const at: number = authority.indexOf('@');
    if (at >= 0) {
      authority = authority.slice(at + 1); // 去掉 userinfo
    }
    let host: string = authority;
    let port: string = '';
    if (authority.startsWith('[')) {
      const close: number = authority.indexOf(']');
      if (close < 0) {
        return '';
      }
      host = authority.slice(0, close + 1);
      const rest: string = authority.slice(close + 1);
      if (rest.startsWith(':')) {
        port = rest.slice(1);
      }
    } else {
      const colon: number = authority.indexOf(':');
      if (colon >= 0) {
        host = authority.slice(0, colon);
        port = authority.slice(colon + 1);
      }
    }
    if (port.length === 0) {
      const low: string = s.toLowerCase();
      port = (low.startsWith('http://') || low.startsWith('ws://')) ? '80' : '443';
    }
    return `${host.toLowerCase()}:${port}`;
  }

  private isGatewayLink(link: string): boolean {
    const low: string = link.toLowerCase();
    if (low.startsWith('about:') || low.startsWith('data:') || low.startsWith('blob:')
      || low.startsWith('javascript:')) {
      return true;
    }
    const isHttp: boolean = low.startsWith('http://') || low.startsWith('https://');
    const isWs: boolean = low.startsWith('ws://') || low.startsWith('wss://');
    if (!isHttp && !isWs) {
      return false;
    }
    const linkHost: string = this.hostOf(link);
    return linkHost.length > 0 && linkHost === this.gatewayHost;
  }

  private openExternal(link: string): void {
    const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
    const want: Want = {
      action: 'ohos.want.action.viewData',
      entities: ['entity.system.browsable'],
      uri: link
    };
    try {
      ctx.startAbility(want).catch(() => { });
    } catch (e) {
      // 外跳失败静默，避免打断 WebUI
    }
  }

  private retry(): void {
    this.webError = false;
    this.webErrMsg = '';
    try {
      this.controller.refresh();
    } catch (e) {
      // controller 未附着时忽略，Web 会按 src 重新加载
    }
  }

  /** P3-R1-20261220：R1 网关模式常驻提示条（任务页顶部；离线/加载失败改为离线提示）
   *  只读展示网关主机 + 连接状态，不透出 RPC Token；网关配置/迁移说明入口常驻可见。 */
  @Builder
  modeBanner() {
    Column({ space: 4 }) {
      Row({ space: 6 }) {
        Text('●')
          .fontSize(10)
          .fontColor(this.webError ? THEME_WARN : THEME_OK)
        Text(this.webError ? t('m.gateway.mode_offline') : t('m.gateway.mode_notice'))
          .fontSize(11)
          .fontColor(THEME_TEXT)
          .layoutWeight(1)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      Row({ space: 8 }) {
        Text(tf('m.gateway.mode_server', [this.gatewayHost,
          this.webError ? t('m.gateway.status_offline') : t('m.gateway.status_online')]))
          .fontSize(10)
          .fontColor(THEME_SUB)
          .layoutWeight(1)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        Button(t('m.gateway.entry_config'))
          .fontSize(10)
          .fontColor(THEME_TEXT)
          .backgroundColor(THEME_BG)
          .borderRadius(8)
          .height(24)
          .padding({ left: 8, right: 8 })
          .onClick(() => this.onReconfigure())
        Button(t('m.gateway.migrate_title'))
          .fontSize(10)
          .fontColor(THEME_TEXT)
          .backgroundColor(THEME_BG)
          .borderRadius(8)
          .height(24)
          .padding({ left: 8, right: 8 })
          .onClick(() => this.onShowMigrate())
      }
        .width('100%')
        .alignItems(VerticalAlign.Center)
    }
      .width('100%')
      .padding({ left: 12, right: 12, top: 6, bottom: 6 })
      .backgroundColor(THEME_CARD)
  }

  build() {
    Column() {
      this.modeBanner()
      Stack() {
      Web({ src: this.webUrl, controller: this.controller })
        .width('100%')
        .height('100%')
        // MOBUI-20261210：底部沉浸到手势条区（WebUI 侧 env(safe-area-inset-bottom)
        // 兜底避让，网关 dist index.html 已带 viewport-fit=cover）；顶部保持默认避让，
        // 状态栏不遮挡 WebUI 顶栏
        .expandSafeArea([SafeAreaType.SYSTEM], [SafeAreaEdge.BOTTOM])
        .javaScriptAccess(true)
        .domStorageAccess(true)
        .backgroundColor(THEME_BG)
        // FILEDL-20261203（B 段）：注入 window.nxd——WebUI「回传到手机」按钮
        // 调 nxd.downloadTask(taskId, fileName)，由壳侧流式下载到 filesDir/downloads
        // API 19 兼容：javaScriptProxy 用对象注册 + methodList（object:'nxd' 字符串新签名本 SDK 无）
        .javaScriptProxy({
          object: this.nxdProxy(),
          name: 'nxd',
          methodList: ['downloadTask', 'vibrate', 'getHaptic', 'setHaptic', 'exportLegacy',
            'openNewTask', 'engineStatus'],
          controller: this.controller,
        })
        .onControllerAttached(() => {
          // controller 附着：此后拦截/错误回调均生效
        })
        .onPageEnd(() => {
          // MOBUI-20261210：页面加载完成——平台标识注入 + 主题同步 + 分享转发
          this.onPageLoaded();
        })
        .onLoadIntercept((event) => {
          const link: string = event.data.getRequestUrl();
          if (this.isGatewayLink(link)) {
            return false; // 网关域内（页面 / 接口 / WS）放行
          }
          this.openExternal(link); // 非网关链接 → 系统浏览器
          return true;
        })
        .onErrorReceive((event) => {
          if (event && event.request.isMainFrame()) {
            this.webErrMsg = t('web.errLoad');
            this.webError = true;
          }
        })

      if (this.webError) {
        // 错误页内容限宽居中：竖屏全宽、横屏 ≤480vp 居中（constraintSize 自动断点，无需条件渲染）
        Column({ space: 14 }) {
          Text('!')
            .fontSize(30)
            .fontColor(THEME_WARN) // MOBUI-20261210：警示场景用 --m-warn（原橙降级语义）
            .width(64)
            .height(64)
            .textAlign(TextAlign.Center)
            .backgroundColor(THEME_CARD)
            .borderRadius(18)
          Text(t('web.cannotConnect'))
            .fontSize(20)
            .fontWeight(FontWeight.Bold)
            .fontColor(THEME_TEXT)
          Text(this.webErrMsg)
            .fontSize(13)
            .fontColor(THEME_ERR)
          Text(this.webUrl)
            .fontSize(12)
            .fontColor(THEME_DIM)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .padding({ left: 24, right: 24 })
          Row({ space: 12 }) {
            Button(t('web.retryBtn'))
              .fontSize(15)
              .fontColor(THEME_TEXT)
              .backgroundColor(THEME_CARD)
              .borderRadius(10)
              .height(42)
              .onClick(() => this.retry())
            Button(t('web.reconfigBtn'))
              .fontSize(15)
              .fontColor('#ffffff')
              .backgroundColor(THEME_ACCENT)
              .borderRadius(10)
              .height(42)
              .onClick(() => this.onReconfigure())
          }
        }
          .constraintSize({ maxWidth: 480 })
          .width('100%')
          .height('100%')
          .justifyContent(FlexAlign.Center)
          .backgroundColor(THEME_BG)
      }
      }
        .width('100%')
        .layoutWeight(1)
    }
      .width('100%')
      .height('100%')
      .backgroundColor(THEME_BG)
  }
}

// ─── 入口页：配置态 / Web 态双态切换 ───────────────────────────────
@Entry
@Component
struct Index {
  @State mode: string = 'config';   // 'config' | 'web'
  @State cfgUrl: string = '';
  @State cfgToken: string = '';
  @State testMsg: string = '';
  @State testOk: boolean = false;
  @State testing: boolean = false;
  @State webUrl: string = '';

  /** W-19：导出单飞标志（进行中重复触发回 E_BUSY）。 */
  private exportBusy: boolean = false;
  @State gatewayHost: string = '';
  @State webError: boolean = false;
  @State webErrMsg: string = '';
  // GW-WIRE-20261222：v2 配对通过标记（/gw/pair contractVersion===2 → 启动数据面）
  @State gw2Paired: boolean = false;
  // P3-R1-20261220：R1 迁移说明面板开关（配置页/任务页顶部提示条入口共用）
  @State showMigrate: boolean = false;
  // 横竖屏断点：min-width 600vp → isWide；配置卡片/错误页用 constraintSize 限宽自动居中
  @State isWide: boolean = false;
  // MOBUI-20261210：输入框聚焦态（品牌紫描边，§6.6）
  @State focusUrl: boolean = false;
  @State focusToken: boolean = false;
  // PAIR-PREFILL-20261222：配对页 debug prefill 到达脉冲（EntryAbility onCreate/onNewWant 写入）
  @StorageProp('xd_pair_prefill_pulse') @Watch('onPairPrefillPulse') pairPrefillPulse: number = 0;
  private mqListener: mediaquery.MediaQueryListener | null = null;
  private prefs?: preferences.Preferences;

  aboutToAppear(): void {
    this.initBreakpoint();
    const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
    try {
      this.prefs = preferences.getPreferencesSync(ctx, { name: PREFS_NAME });
      const saved: string = this.prefs.getSync(KEY_URL, '') as string;
      if (saved && saved.length > 0) {
        // 凭据加密迁移：rpc_token 改由 Asset 加密存储读取（securestore，
        // Asset 失败自动回退 secure_fallback），preferences 中已无明文字段
        const token: string = getSecure(ctx, KEY_TOKEN);
        this.cfgUrl = saved;
        this.cfgToken = token;
        // GW-ROBUST-20261223 ④：持久化值预检（url/token 齐备才自动重连；缺项回配对页）
        if (!validatePersistedPair(saved, token)) {
          hilog.warn(0, TAG, 'persisted pair incomplete (url=%{public}s token=%{public}s) → config page',
            saved.length > 0 ? '1' : '0', token.length > 0 ? '1' : '0');
          this.testMsg = t('gw2.reconnectFail');
          this.testOk = false;
          return;
        }
        this.applyGateway(saved, token);
        // GW-WIRE-20261222：恢复配置后后台复验 /gw/pair（paired → 启动 v2 数据面；
        // legacy 网关 unreachable → 维持 R1 轮询链路，不打扰用户；
        // unauthorized/bad-version → 重启自动重连失败，回配对页提示重输）
        this.gw2PairCheck(saved, token).then((c: GwPairOutcome) => {
          if (c.kind === 'paired') {
            this.gw2Paired = true;
          } else if (c.kind === 'unauthorized' || c.kind === 'bad-version') {
            hilog.warn(0, TAG, 'restore pair check %{public}s → back to config page', c.kind);
            this.mode = 'config';
            this.testMsg = c.kind === 'bad-version'
              ? tf('gw2.pairBadVer', [String(c.contractVersion)])
              : tf('gw2.pairFail', [t('cfg.tokenLabel')]);
            this.testOk = false;
          }
        }).catch(() => {
        });
        return;
      }
    } catch (e) {
      // preferences 读取失败 → 落到配置态
    }
    // want 参数预填（配合 aa start --ps gateway_url ...，无需软键盘）
    const launchUrl: string = AppStorage.get<string>('xd_launch_url') ?? '';
    if (launchUrl.length > 0) {
      this.cfgUrl = launchUrl;
      this.cfgToken = AppStorage.get<string>('xd_launch_token') ?? '';
    }
    this.mode = 'config';
    // PAIR-PREFILL-20261222：冷启动消费配对 prefill（脉冲在页面创建前已写入，
    // @Watch 不会触发初始化，这里补一次；autoSubmit=1 → 自动触发 saveAndEnter 提交）
    this.drainPairPrefill(0);
  }

  /** PAIR-PREFILL-20261222：热启动配对 prefill 脉冲（应用停在配置态时生效；
   *  Web 态忽略——prefill 目标场景是首次安装/未配置态的配对页）。 */
  onPairPrefillPulse(): void {
    this.drainPairPrefill(0);
  }

  /**
   * PAIR-PREFILL-20261222（E2E 窗二前置）：消费配对页 debug prefill。
   * EntryAbility 已把 parsePairPrefill 结果 JSON 写入 AppStorage('xd_pair_prefill')：
   * ① 仅配置态生效（mode==='config'）；② TextInput 预填（cfgUrl=http://host:port、cfgToken=token，
   * 错误 token 同样预填——供 /gw/pair 401 路径取证）；③ xdPairAutoSubmit=1 → 自动触发
   * saveAndEnter()（等价人点「保存并进入」；401 走 gw2.pairFail 横幅，不落库）。
   * 消费后清除 AppStorage 键，避免组件重建时重复提交。
   */
  private drainPairPrefill(attempt: number): void {
    const json: string = AppStorage.get<string>('xd_pair_prefill') ?? '';
    if (json.length === 0) {
      return;
    }
    if (this.mode !== 'config') {
      return; // 非配置态忽略（Web 态下 prefill 无意义，键保留待回配置态时消费）
    }
    let prefill: PairPrefill | null = null;
    try {
      prefill = JSON.parse(json) as PairPrefill;
    } catch (e) {
      prefill = null;
    }
    if (prefill === null || !prefill.present) {
      AppStorage.setOrCreate('xd_pair_prefill', '');
      return;
    }
    const auto: boolean = prefill.autoSubmit;
    const url: string = buildPairPrefillUrl(prefill.host, prefill.port);
    this.cfgUrl = url.length > 0 ? url : this.cfgUrl;
    this.cfgToken = prefill.token;
    AppStorage.setOrCreate('xd_pair_prefill', '');
    hilog.info(0, TAG, 'pair prefill applied host=%{public}s port=%{public}s auto=%{public}s',
      prefill.host, prefill.port, auto ? '1' : '0');
    if (auto && this.cfgUrl.trim().length > 0) {
      // 自动提交（调试壳口径）；saveAndEnter 内部异步配对校验，401 → 错误横幅
      this.saveAndEnter();
    }
  }

  /** 断点监听：min-width 600vp → isWide；旋转/窗口 resize 由系统重算回调 */
  private initBreakpoint(): void {
    try {
      this.mqListener = mediaquery.matchMediaSync('(min-width: 600vp)');
      this.mqListener.on('change', (res: mediaquery.MediaQueryResult) => {
        this.isWide = res.matches;
        this.logBreakpoint('change');
      });
      this.isWide = this.mqListener.matches;
      this.logBreakpoint('init');
    } catch (e) {
      hilog.warn(0, TAG, 'mediaquery init failed: %{public}s', (e as Error).message);
    }
  }

  /** hilog 断点证据：isWide + 显示器宽高 + 密度 */
  private logBreakpoint(when: string): void {
    try {
      const d = display.getDefaultDisplaySync();
      hilog.info(0, TAG, 'bp[%{public}s] wide=%{public}s display=%{public}dx%{public}d density=%{public}f',
        when, String(this.isWide), d.width, d.height, d.densityPixels);
    } catch (e) {
      hilog.warn(0, TAG, 'bp log failed: %{public}s', (e as Error).message);
    }
  }

  aboutToDisappear(): void {
    if (this.mqListener !== null) {
      this.mqListener.off('change');
      this.mqListener = null;
    }
  }

  private openMigrate(): void {
    this.showMigrate = true;
  }

  private closeMigrate(): void {
    this.showMigrate = false;
  }

  /** P3-R1-20261220：R1 迁移说明面板（旧壳内最小实现；配置页与任务页顶部提示条均可打开） */
  @Builder
  migrateGuide() {
    Column() {
      Column({ space: 10 }) {
        Row({ space: 8 }) {
          Text(t('m.gateway.migrate_title'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(THEME_TEXT)
            .layoutWeight(1)
          Button(t('m.gateway.close'))
            .fontSize(12)
            .fontColor(THEME_TEXT)
            .backgroundColor(THEME_BG)
            .borderRadius(8)
            .height(28)
            .padding({ left: 10, right: 10 })
            .onClick(() => this.closeMigrate())
        }
          .width('100%')
          .alignItems(VerticalAlign.Center)
        Scroll() {
          Column({ space: 8 }) {
            Text(t('m.gateway.migrate_body_1'))
              .fontSize(12)
              .fontColor(THEME_TEXT)
              .lineHeight(18)
              .width('100%')
            Text(t('m.gateway.migrate_body_2'))
              .fontSize(12)
              .fontColor(THEME_TEXT)
              .lineHeight(18)
              .width('100%')
            Text(t('m.gateway.migrate_body_3'))
              .fontSize(12)
              .fontColor(THEME_TEXT)
              .lineHeight(18)
              .width('100%')
            Text(t('m.gateway.migrate_body_4'))
              .fontSize(12)
              .fontColor(THEME_TEXT)
              .lineHeight(18)
              .width('100%')
            Text(t('m.gateway.migrate_body_5'))
              .fontSize(12)
              .fontColor(THEME_TEXT)
              .lineHeight(18)
              .width('100%')
          }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
        }
          .width('100%')
          .constraintSize({ maxHeight: 420 })
      }
        .padding(18)
        .backgroundColor(THEME_CARD)
        .borderRadius(14)
        .constraintSize({ maxWidth: 520 })
        .width('100%')
    }
      .width('100%')
      .height('100%')
      .padding({ left: 20, right: 20 })
      .justifyContent(FlexAlign.Center)
      .backgroundColor('rgba(0,0,0,0.62)')
  }

  private hostOf(raw: string): string {
    const s: string = raw.trim();
    if (s.length === 0) {
      return '';
    }
    const m = s.match(/^[a-zA-Z][a-zA-Z0-9+.\-]*:\/\/([^\/?#]+)/);
    if (!m) {
      return '';
    }
    let authority: string = m[1];
    const at: number = authority.indexOf('@');
    if (at >= 0) {
      authority = authority.slice(at + 1);
    }
    let host: string = authority;
    let port: string = '';
    if (authority.startsWith('[')) {
      const close: number = authority.indexOf(']');
      if (close < 0) {
        return '';
      }
      host = authority.slice(0, close + 1);
      const rest: string = authority.slice(close + 1);
      if (rest.startsWith(':')) {
        port = rest.slice(1);
      }
    } else {
      const colon: number = authority.indexOf(':');
      if (colon >= 0) {
        host = authority.slice(0, colon);
        port = authority.slice(colon + 1);
      }
    }
    if (port.length === 0) {
      const low: string = s.toLowerCase();
      port = (low.startsWith('http://') || low.startsWith('ws://')) ? '80' : '443';
    }
    return `${host.toLowerCase()}:${port}`;
  }

  private buildLoadUrl(raw: string, token: string): string {
    let u: string = raw.trim();
    if (u.length === 0) {
      return 'about:blank';
    }
    if (!/^https?:\/\//i.test(u)) {
      u = 'https://' + u;
    }
    const t: string = token.trim();
    if (t.length > 0 && !/[?&]token=/.test(u)) {
      u += (u.indexOf('?') >= 0 ? '&' : '?') + 'token=' + encodeURIComponent(t);
    }
    return u;
  }

  private applyGateway(u: string, token: string): void {
    this.gatewayHost = this.hostOf(u);
    this.webUrl = this.buildLoadUrl(u, token);
    this.webError = false;
    this.webErrMsg = '';
    this.mode = 'web';
  }

  /** GW-WIRE-20261222：v2 配对校验（POST /gw/pair，parsePairResponse 纯函数单测锁定）。
   *  判定序：paired（contractVersion===2）→ gw2Paired=true 启动数据面；
   *  unauthorized/bad-version → 拦截提示重输；unreachable（legacy 网关无 /gw/pair）→
   *  回退 R1 原流程（照常落库进入，数据面不启动，EngineWatch 轮询链路承担）。 */
  private async gw2PairCheck(u: string, token: string): Promise<GwPairOutcome> {
    const base: string = normalizeGatewayBase(u);
    const client: GwGatewayClient = new GwGatewayClient(base, token);
    return client.pair();
  }

  /** FILEDL-20261203：网关基址推导（file 下载 URL 用）：normalizeGatewayBase 单源（R1-SHELL） */
  private deriveGwBase(raw: string): string {
    return normalizeGatewayBase(raw);
  }

  private goConfig(): void {
    this.mode = 'config';
  }

  private runTest(): void {
    if (this.testing) {
      return;
    }
    let u: string = this.cfgUrl.trim();
    if (u.length === 0) {
      this.testMsg = t('cfg.needUrl');
      this.testOk = false;
      return;
    }
    if (!/^https?:\/\//i.test(u)) {
      u = 'https://' + u;
    }
    this.testing = true;
    this.testOk = false;
    this.testMsg = tf('cfg.testing', [u]);
    const start: number = Date.now();
    const req = http.createHttp();
    req.request(u, {
      method: http.RequestMethod.GET,
      connectTimeout: 8000,
      readTimeout: 8000,
      usingCache: false,
      header: { 'Accept': '*/*' }
    }).then((resp: http.HttpResponse) => {
      const ms: number = Date.now() - start;
      this.testMsg = tf('cfg.reachable', [String(resp.responseCode), String(ms)]);
      this.testOk = resp.responseCode < 500;
      this.testing = false;
      req.destroy();
    }).catch((err: object) => {
      const ms: number = Date.now() - start;
      const em = err as Error;
      this.testMsg = tf('cfg.connFail', [em.message, String(ms)]);
      this.testOk = false;
      this.testing = false;
      req.destroy();
    });
  }

  /** 保存并进入（GW-WIRE-20261222 起：先 /gw/pair 校验，契约版本===2 才落库 + 启动数据面；
   *  非 v2 网关（端点不可达）回退 R1 原流程；401/版本不符拦截不落库）。 */
  private async saveAndEnter(): Promise<void> {
    let u: string = this.cfgUrl.trim();
    if (u.length === 0) {
      this.testMsg = t('cfg.emptyUrl');
      this.testOk = false;
      return;
    }
    if (!/^https?:\/\//i.test(u)) {
      u = 'https://' + u;
    }
    const token: string = this.cfgToken.trim();
    // v2 配对校验（8s 连接 + 15s 读超时由 GwGatewayClient 内置）
    const check: GwPairOutcome = await this.gw2PairCheck(u, token);
    if (check.kind === 'unauthorized') {
      this.testMsg = tf('gw2.pairFail', [t('cfg.tokenLabel')]);
      this.testOk = false;
      return;
    }
    if (check.kind === 'bad-version') {
      this.testMsg = tf('gw2.pairBadVer', [String(check.contractVersion)]);
      this.testOk = false;
      return;
    }
    if (check.kind === 'unreachable' && check.netKind !== undefined) {
      // GW-ROBUST-20261223 ①：网络错误分类 surfaced（不笼统「连接失败」）；
      // 仍走 legacy R1 回退口径照常进入（数据面不启动，EngineWatch 承担）
      this.testMsg = check.netKind === 'timeout' ? t('gw2.netTimeout')
        : check.netKind === 'refused' ? t('gw2.netRefused')
        : check.netKind === 'reset' ? t('gw2.netReset')
        : check.netKind === 'dns' ? t('gw2.netDns')
        : t('gw2.netOther');
      this.testOk = false;
      hilog.warn(0, TAG, 'pair unreachable kind=%{public}s (R1 fallback kept)', check.netKind);
    }
    this.gw2Paired = check.kind === 'paired';
    if (this.gw2Paired) {
      this.testMsg = t('gw2.pairOk');
      this.testOk = true;
    }
    const p = this.prefs;
    if (p) {
      try {
        p.putSync(KEY_URL, u);
        // 凭据加密迁移：rpc_token 改走 Asset Store Kit 加密存储（securestore），
        // 不再写入 preferences 明文；老版本残留明文字段一并清除
        const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
        setSecure(ctx, KEY_TOKEN, token);
        p.deleteSync(KEY_TOKEN);
        p.flush().catch(() => { });
      } catch (e) {
        // 持久化失败仍允许本次进入
      }
    }
    this.applyGateway(u, token);
  }

  /** MOBUI-BACK-20261211（§5 返回栈）：系统返回键/返回手势。
   *  配置态 → 交系统默认（退出 Ability）；错误页 → 回网关配置；
   *  Web 态 → 通知 GatewayWebView 执行 WebUI 返回栈（无层可关时由子组件退出）。 */
  onBackPress(): boolean {
    // P3-R1-20261220：迁移说明面板打开时返回键先关闭面板
    if (this.showMigrate) {
      this.showMigrate = false;
      return true;
    }
    if (this.mode !== 'web') {
      return false;
    }
    if (this.webError) {
      this.goConfig();
      return true;
    }
    AppStorage.setOrCreate('xd_back_req', (AppStorage.get<number>('xd_back_req') ?? 0) + 1);
    return true;
  }

  build() {
    Stack() {
      if (this.mode === 'web') {
        GatewayWebView({
          webUrl: this.webUrl,
          gatewayHost: this.gatewayHost,
          gwBase: this.deriveGwBase(this.cfgUrl),
          rpcToken: this.cfgToken,
          gw2Paired: this.gw2Paired,
          webError: this.webError,
          webErrMsg: this.webErrMsg,
          onReconfigure: (): void => this.goConfig(),
          onShowMigrate: (): void => this.openMigrate()
        })
      } else {
        // BP-20261203：配置页包 Scroll——横屏/矮窗口下卡片按钮（保存并进入）不再被裁剪
        Scroll() {
          Column({ space: 0 }) {
            Blank().height(56)

          // BRAND-ICON-20261210：配置页 LOGO 引用与 Windows 端同源的品牌图标（$media:startIcon = icon.png 同源字节），
          // 不再手绘「X」方块；品牌字符恒为文本 XDownload（方案 §4.4）
          Image($r('app.media.startIcon'))
            .width(72)
            .height(72)
            .objectFit(ImageFit.Contain)
            .borderRadius(18)
            .draggable(false)
            .accessibilityText('XDownload')
          Text('XDownload')
            .fontSize(24)
            .fontWeight(FontWeight.Bold)
            .fontColor(THEME_TEXT)
            .margin({ top: 16 })
          Text(t('app.subtitle'))
            .fontSize(13)
            .fontColor(THEME_SUB)
            .margin({ top: 6, bottom: 12 })

          // P3-R1-20261220：R1 网关模式提示（启动/配置页即可见；未填网关地址时显示离线提示）
          Column({ space: 4 }) {
            Row({ space: 6 }) {
              Text('●')
                .fontSize(10)
                .fontColor(this.cfgUrl.trim().length > 0 ? THEME_OK : THEME_WARN)
              Text(this.cfgUrl.trim().length > 0 ? t('m.gateway.mode_notice') : t('m.gateway.mode_offline'))
                .fontSize(11)
                .fontColor(THEME_TEXT)
                .layoutWeight(1)
            }
              .width('100%')
              .alignItems(VerticalAlign.Center)
            if (this.cfgUrl.trim().length > 0) {
              Text(tf('m.gateway.mode_server', [this.hostOf(this.cfgUrl), t('m.gateway.status_offline')]))
                .fontSize(10)
                .fontColor(THEME_SUB)
                .width('100%')
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
          }
            .padding(10)
            .backgroundColor(THEME_CARD)
            .borderRadius(10)
            .constraintSize({ maxWidth: 640 })
            .width('100%')
            .margin({ bottom: 12 })

          // 配置卡片
          Column({ space: 12 }) {
            Text(t('cfg.urlLabel'))
              .fontSize(13)
              .fontColor(THEME_SUB)
              .width('100%')
            TextInput({ text: this.cfgUrl, placeholder: 'https://api.xdownload.cn/ui/' })
              .fontSize(15)
              .fontColor(THEME_TEXT)
              .placeholderColor(THEME_DIM)
              .placeholderFont({ size: 14 })
              .backgroundColor(THEME_CARD)
              .borderRadius(10)
              // MOBUI-20261210：聚焦态品牌紫描边（§6.6 输入框聚焦态）
              .border({
                width: 1.5,
                color: this.focusUrl ? THEME_ACCENT : THEME_BORDER
              })
              .onFocus(() => {
                this.focusUrl = true;
              })
              .onBlur(() => {
                this.focusUrl = false;
              })
              .height(46)
              .width('100%')
              .onChange((v: string) => {
                this.cfgUrl = v;
              })

            Text(t('cfg.tokenLabel'))
              .fontSize(13)
              .fontColor(THEME_SUB)
              .width('100%')
            TextInput({ text: this.cfgToken, placeholder: t('cfg.tokenPh') })
              .fontSize(15)
              .fontColor(THEME_TEXT)
              .placeholderColor(THEME_DIM)
              .placeholderFont({ size: 14 })
              .backgroundColor(THEME_CARD)
              .borderRadius(10)
              // MOBUI-20261210：聚焦态品牌紫描边（§6.6 输入框聚焦态）
              .border({
                width: 1.5,
                color: this.focusToken ? THEME_ACCENT : THEME_BORDER
              })
              .onFocus(() => {
                this.focusToken = true;
              })
              .onBlur(() => {
                this.focusToken = false;
              })
              .height(46)
              .width('100%')
              .onChange((v: string) => {
                this.cfgToken = v;
              })

            Row({ space: 12 }) {
              // MOBUI-20261210：连接测试中 spinner（品牌紫 LoadingProgress，§6.6）
              Button() {
                Row({ space: 8 }) {
                  if (this.testing) {
                    LoadingProgress()
                      .width(16)
                      .height(16)
                      .color(THEME_ACCENT)
                  }
                  Text(this.testing ? t('cfg.testingBtn') : t('cfg.testBtn'))
                    .fontSize(15)
                }
                  .alignItems(VerticalAlign.Center)
                  .justifyContent(FlexAlign.Center)
              }
                .fontSize(15)
                .fontColor(THEME_TEXT)
                .backgroundColor(THEME_CARD)
                .borderRadius(10)
                .height(44)
                .layoutWeight(1)
                .enabled(!this.testing)
                .onClick(() => this.runTest())
              Button(t('cfg.saveBtn'))
                .fontSize(15)
                .fontColor('#ffffff')
                .backgroundColor(THEME_ACCENT)
                .borderRadius(10)
                .height(44)
                .layoutWeight(1)
                .onClick(() => this.saveAndEnter())
            }
              .width('100%')
              .margin({ top: 4 })

            if (this.testMsg.length > 0) {
              // MOBUI-20261210：成功/失败语义色横幅（§6.6，语义色 §4.1 收编沿用）
              Row({ space: 8 }) {
                Text(this.testOk ? '✓' : '!')
                  .fontSize(14)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.testOk ? THEME_OK : THEME_ERR)
                  .width(22)
                  .height(22)
                  .textAlign(TextAlign.Center)
                  .backgroundColor(this.testOk ? 'rgba(88,192,122,0.16)' : 'rgba(224,90,90,0.16)')
                  .borderRadius(11)
                Text(this.testMsg)
                  .fontSize(13)
                  .fontColor(this.testOk ? THEME_OK : THEME_ERR)
                  .layoutWeight(1)
              }
                .alignItems(VerticalAlign.Center)
                .padding(10)
                .backgroundColor(this.testOk ? 'rgba(88,192,122,0.10)' : 'rgba(224,90,90,0.10)')
                .borderRadius(8)
                .width('100%')
            }
          }
            .padding(18)
            .backgroundColor(THEME_CARD)
            .borderRadius(14)
            .constraintSize({ maxWidth: 640 })
            .width('100%')

          // P3-R1-20261220：迁移说明入口（常驻可见；旧壳无独立设置/关于页，落在配置页）
          Row({ space: 8 }) {
            Text(t('m.gateway.migrate_title'))
              .fontSize(13)
              .fontWeight(FontWeight.Medium)
              .fontColor(THEME_ACCENT)
              .layoutWeight(1)
            Text('›')
              .fontSize(16)
              .fontColor(THEME_ACCENT)
          }
            .width('100%')
            .constraintSize({ maxWidth: 640 })
            .padding({ left: 14, right: 14, top: 10, bottom: 10 })
            .margin({ top: 12 })
            .backgroundColor(THEME_CARD)
            .borderRadius(10)
            .alignItems(VerticalAlign.Center)
            .onClick(() => this.openMigrate())
          Text(t('m.gateway.migrate_hint'))
            .fontSize(11)
            .fontColor(THEME_DIM)
            .lineHeight(16)
            .padding({ left: 4, right: 4 })
            .width('100%')
            .constraintSize({ maxWidth: 640 })
            .margin({ top: 6 })

          Blank().layoutWeight(1)

          Text(t('cfg.footNote'))
            .fontSize(11)
            .fontColor(THEME_DIM)
            .textAlign(TextAlign.Center)
            .lineHeight(18)
            // MOBUI-20261210：底部避让系统手势条（配合 Scroll 底部安全区展开）
            .margin({ bottom: 36 })
          }
            .width('100%')
            .padding({ left: 24, right: 24 })
            .backgroundColor(THEME_BG)
        }
          .width('100%')
          .height('100%')
          .backgroundColor(THEME_BG)
          // MOBUI-20261210：底部延伸到手势条区，内容经 footer 下边距避让（§6.6 安全区）
          .expandSafeArea([SafeAreaType.SYSTEM], [SafeAreaEdge.BOTTOM])
      }
      // P3-R1-20261220：迁移说明面板（覆盖配置态与 Web 态）
      if (this.showMigrate) {
        this.migrateGuide()
      }
    }
      .width('100%')
      .height('100%')
      .backgroundColor(THEME_BG)
  }
}

/**
 * T4-ARCH-20261222 · Harmony 2.0 网关壳 接口先行（interface-first）
 *
 * 承载三层契约的 ArkTS 接口定义 + 纯函数可测单元：
 *  1) nxd 桥方法面（WebUI→壳，registerJavaScriptProxy 注入）与壳→WebUI 回推面；
 *  2) 错误码映射：对齐 mobile/contracts/v2/errors.v2.json 的 v2 20 码（真源，
 *     v1 18 码不动 + E_CHECKSUM_MISMATCH + E_PROBE_FAILED）；
 *  3) URL/kind 判定纯函数（分享/新建任务入口共用）。
 *
 * 与 Android 壳同构：字段语义逐项对照 mobile/contracts/v2/generated/arkts/XdModelsV2
 * （TaskSummary/TaskAddParams/SettingsValues/ErrorObject），本文件为 harmony 模块内
 * 镜像定义（跨模块不入 import），字段名/可空性/单位（字节/秒/毫秒）保持一致；
 * 两端共同红线：未知错误码统一回落 E_INTERNAL。
 *
 * 四语言词条键位规划：err.E_* ×20（前缀与 errors.v2.json keyPrefix:"err." 一致）、
 * gw2.engine.* / gw2.task.* / gw2.storage.* / gw2.notify.*（2.0 新面）；m.gateway.*（R1）不动。
 * 纯函数面无 @kit 依赖，可被 entry/src/test（hypium）与 scripts/test-gatewaybridge.mjs
 * （Node+typescript 转译等价单测）双路执行。
 */

/** 任务链接种类判定结果（分享接收/剪贴板/新建任务共用）。 */
export type TaskKind = 'http' | 'https' | 'magnet' | 'torrent' | 'm3u8' | 'unknown';

/** v2 错误对象（镜像 XdModelsV2 ErrorObject 客户端映射面）。 */
export interface NxdError {
  /** v2 错误码（20 码全集之一；未知码归一为 E_INTERNAL）。 */
  code: string;
  /** 默认可重试标记（实例以响应 error.retryable 为准）。 */
  retryable: boolean;
  /** 四语言词条键（i18n.ets tf() 直用）。 */
  i18nKey: string;
  /** 可选 detail（如 probe 失败阶段）。 */
  detail?: string;
}

/** nxd 桥方法面（WebUI→壳）。与 pages/Index.ets NxdBridge 现状对齐 + v2 预留。 */
export interface NxdJsBridge {
  /** 平台分支标记，恒为 "harmony-gw"。 */
  nxdPlatform: () => string;
  /** 任务文件回传：启动导出并返回 {started, path} JSON；fileName 空则由壳侧补名。 */
  downloadTask: (taskId: string, fileName: string) => string;
  /** 震动反馈：kind ∈ short|medium|long。 */
  vibrate: (kind: string) => void;
  /** 读震动开关。 */
  getHaptic: () => boolean;
  /** 写震动开关，返回写入后的生效值。 */
  setHaptic: (enabled: boolean) => boolean;
  /** 旧版数据迁移导出（legacyexport），options/结果均为 JSON 字符串。 */
  exportLegacy: (optionsJson: string) => string;
  /** v2 预留：分享/剪贴板直建任务（壳侧先回根再弹新建层）。 */
  openNewTask: (urls: string[]) => void;
  /** v2 预留：网关引擎快照（SpeedCard/状态条同源），JSON 字符串。 */
  engineStatus: () => string;
}

/** 壳→WebUI 回推面（pushExportJs 经 window.nxd*，存在性判定后调用）。 */
export interface NxdShellEvents {
  /** 任务进度回推：pct=-1 表示未知/失败。 */
  nxdOnProgress: (taskId: string, pct: number) => void;
  /** 回传导出进度（taskCount/warnings 等）。 */
  nxdOnExportProgress: (payloadJson: string) => void;
  /** 回传导出结果（dir/taskCount/warnings）。 */
  nxdOnExportResult: (payloadJson: string) => void;
  /** 默认网络计费状态变化。 */
  nxdOnNetworkMetered: (metered: boolean) => void;
  /** 返回栈协同：'true'=WebUI 关掉一层。 */
  nxdAndroidBack: () => string;
  /** v2 预留：task-upsert 事件直推（XdModelsV2 TaskSummary）。 */
  nxdOnTaskUpsert: (taskJson: string) => void;
  /** v2 预留：引擎状态变化直推。 */
  nxdOnEngineState: (state: string) => void;
}

/** v2 错误码全集（顺序即真源 JSON 键序；改动须与 contracts/v2/errors.v2.json 同步评审）。 */
export const XD_V2_ERROR_CODES: string[] = [
  'E_STATE', 'E_NOT_FOUND', 'E_INVALID',
  'E_STORAGE_PERMISSION', 'E_STORAGE_CAPABILITY', 'E_STORAGE_COMMIT', 'E_STORAGE_EXPORT',
  'E_DISK_FULL', 'E_NETWORK', 'E_LIMIT', 'E_CANCELLED', 'E_UNSUPPORTED',
  'E_CONFLICT', 'E_INTERNAL', 'E_PAYLOAD_TOO_LARGE', 'E_BAD_RESPONSE', 'E_TIMEOUT',
  'E_VERSION', 'E_CHECKSUM_MISMATCH', 'E_PROBE_FAILED',
];

/** 各码默认 retryable（逐码对照 errors.v2.json；实例以响应 error.retryable 为准）。 */
const ERROR_RETRYABLE: Record<string, boolean> = {
  'E_STATE': false,
  'E_NOT_FOUND': false,
  'E_INVALID': false,
  'E_STORAGE_PERMISSION': false,
  'E_STORAGE_CAPABILITY': false,
  'E_STORAGE_COMMIT': true,
  'E_STORAGE_EXPORT': true,
  'E_DISK_FULL': false,
  'E_NETWORK': true,
  'E_LIMIT': false,
  'E_CANCELLED': false,
  'E_UNSUPPORTED': false,
  'E_CONFLICT': true,
  'E_INTERNAL': true,
  'E_PAYLOAD_TOO_LARGE': false,
  'E_BAD_RESPONSE': false,
  'E_TIMEOUT': true,
  'E_VERSION': false,
  'E_CHECKSUM_MISMATCH': false,
  'E_PROBE_FAILED': true,
};

/** 码是否属于 v2 20 码全集。 */
export function isKnownErrorCode(code: string): boolean {
  return ERROR_RETRYABLE[code] !== undefined;
}

/** 码 → 四语言词条键（err.E_*，与 errors.v2.json keyPrefix 一致）。未知码回落 E_INTERNAL 键。 */
export function errorI18nKey(code: string): string {
  const c: string = isKnownErrorCode(code) ? code : 'E_INTERNAL';
  return `err.${c}`;
}

/** 码 → 归一化 NxdError（未知/缺失码统一回落 E_INTERNAL，retryable=true）。 */
export function mapErrorCode(code: string, detail?: string): NxdError {
  if (isKnownErrorCode(code)) {
    const e: NxdError = { code: code, retryable: ERROR_RETRYABLE[code], i18nKey: `err.${code}` };
    e.detail = detail;
    return e;
  }
  const e: NxdError = { code: 'E_INTERNAL', retryable: true, i18nKey: 'err.E_INTERNAL' };
  e.detail = detail;
  return e;
}

/**
 * URL/kind 判定（纯函数，无 IO）。
 * 规则：magnet:?xt=urn:btih: → magnet；.torrent 结尾（含 query 前路径）→ torrent；
 * .m3u8 结尾 → m3u8；http(s):// → 对应 scheme；其余 → unknown。
 * 末尾分断口（Android ShareReceiver 与 Harmony sharebridge 共用同语义）。
 */
export function classifyUrl(raw: string): TaskKind {
  const s: string = raw.trim();
  if (s.length === 0) {
    return 'unknown';
  }
  const lower: string = s.toLowerCase();
  if (lower.startsWith('magnet:?xt=urn:btih:')) {
    return 'magnet';
  }
  // 剥离 query/fragment 后取路径段判后缀（引擎 BT 分支同理只认裸路径 or magnet）。
  const path: string = lower.split('?')[0].split('#')[0];
  if (path.endsWith('.torrent')) {
    return 'torrent';
  }
  if (path.endsWith('.m3u8')) {
    return 'm3u8';
  }
  if (lower.startsWith('https://')) {
    return 'https';
  }
  if (lower.startsWith('http://')) {
    return 'http';
  }
  return 'unknown';
}

/** 该 kind 是否可作为新建任务直接提交（unknown/magnet 前的 torrent 需转 magnet 走壳侧 hash）。 */
export function isDirectlyAddableKind(kind: TaskKind): boolean {
  return kind === 'http' || kind === 'https' || kind === 'magnet' || kind === 'm3u8';
}

/** 四语言全集（与 i18n.ets Lang 同型；err.E_* ×20 四语言齐套为单测断言面）。 */
export const XD_LANGS: string[] = ['zh-CN', 'zh-TW', 'en', 'ko'];

/** 生成 err.E_* 词条键全集（供 i18n.ets 与 resources/string.json 三源同步校验）。 */
export function errorI18nKeyMatrix(): Record<string, string[]> {
  const m: Record<string, string[]> = {};
  for (let i = 0; i < XD_V2_ERROR_CODES.length; i++) {
    const code: string = XD_V2_ERROR_CODES[i];
    const keys: string[] = [];
    for (let j = 0; j < XD_LANGS.length; j++) {
      keys.push(`err.${code}`);
    }
    m[code] = keys;
  }
  return m;
}

// ─── R1-SHELL-20261222：网关回退壳可测纯函数面（Index.ets 接线 + test-gatewaybridge.cjs 断言） ───

/**
 * 回传文件名清洗（对齐 Android DownloadStore 语义：剥路径分隔符防目录穿越）。
 * 空串/全分隔符 → 'download.bin' 兜底名。
 */
export function sanitizeFileName(raw: string): string {
  const s: string = (raw ?? '').trim();
  if (s.length === 0) {
    return 'download.bin';
  }
  const cleaned: string = s.replace(/[\/\\]/g, '_');
  return cleaned.length > 0 ? cleaned : 'download.bin';
}

/**
 * 网关基址归一化（Index.normalizeGwBase/deriveGwBase 的单源实现）：
 * 剥尾部 ui/、无 scheme 补 https、补尾斜杠（https://x.cn/gw/ui/ → https://x.cn/gw/）。
 */
export function normalizeGatewayBase(raw: string): string {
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

/**
 * 分享/剪贴板文本 → URL 列表（openNewTask 桥参数校验共用）：
 * 按空白切词，逐词 classifyUrl 过滤（unknown 丢弃）、去重、上限 cap（默认 50）。
 */
export function parseShareUrls(text: string, cap: number = 50): string[] {
  const seen: Set<string> = new Set<string>();
  const out: string[] = [];
  const words: string[] = (text ?? '').split(/\s+/);
  for (let i = 0; i < words.length && out.length < cap; i++) {
    const s: string = words[i].trim();
    if (s.length === 0 || s === 'http' || s === 'https') {
      continue;
    }
    if (classifyUrl(s) === 'unknown') {
      continue;
    }
    if (seen.has(s)) {
      continue;
    }
    seen.add(s);
    out.push(s);
  }
  return out;
}

/** 旧壳导出/回传链路遗留码 → v2 20 码（同码直通；未知回落 E_INTERNAL）。 */
const LEGACY_CODE_MAP: Record<string, string> = {
  'E_BUSY': 'E_CONFLICT',
  'E_NO_GATEWAY': 'E_INVALID',
  'E_EMPTY': 'E_NOT_FOUND',
  'E_WRITE': 'E_STORAGE_COMMIT',
};

export function mapLegacyExportCode(legacyCode: string): string {
  const mapped: string = LEGACY_CODE_MAP[legacyCode] ?? '';
  if (mapped.length > 0 && isKnownErrorCode(mapped)) {
    return mapped;
  }
  if (isKnownErrorCode(legacyCode)) {
    return legacyCode;
  }
  return 'E_INTERNAL';
}

/** engineStatus()/nxdOnEngineState 的快照载荷（v2 预留面：字段与 EngineSnapshot 同名同义）。 */
export interface EngineStatusPayload {
  /** 活动任务数 */
  active: number;
  /** 整体速度 bytes/s */
  speed: number;
  /** 当前任务名 */
  name: string;
  /** 进度 0-100；-1=未知 */
  pct: number;
}

/** 快照 → JSON 字符串（nxd.engineStatus() 返回值 / nxdOnEngineState 回推体）。 */
export function engineStatusJson(active: number, speed: number, pct: number, name: string): string {
  const p: EngineStatusPayload = { active: active, speed: speed, pct: pct, name: name ?? '' };
  return JSON.stringify(p);
}

/** nxdOnTaskUpsert v2 预留载荷（终态直推；taskV2 全量字段待 XdModelsV2 RPC 接入后替换）。 */
export interface TaskUpsertPayload {
  /** 任务显示名 */
  name: string;
  /** 终态：completed | failed */
  status: string;
  /** 终态进度：完成 100 / 失败 -1 */
  pct: number;
}

/** 终态 → JSON 字符串（壳侧 pushTaskUpsert 回推体）。 */
export function taskUpsertJson(name: string, ok: boolean): string {
  const p: TaskUpsertPayload = { name: name ?? '', status: ok ? 'completed' : 'failed', pct: ok ? 100 : -1 };
  return JSON.stringify(p);
}

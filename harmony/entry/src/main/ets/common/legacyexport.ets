// W-19（1.4.21 热修）：旧壳导出纯映射/构造（无 UI 依赖，仅被 Index.ets 调用）。
// 契约与 Android 侧 LegacyExport.kt / internal/migrate/export.go 解析端一致：
// 顶层 schema=xdownload-legacy-export@1（白名单重建）；manifest=xdownload-legacy-export-manifest@1
// （LEAD 2026-12-20 22:56 裁定⑤：网关 host 仅入 manifest；敏感键整批排除照 W-14）。
// 依据：mobile/docs/p4/w19-execution-plan.md §3/§4/§8、w19-compat-matrix.md §4/§6。

/** tasks.json 顶层 schema（冻结 xdownload-legacy-export@1）。 */
export const SCHEMA_TASKS: string = 'xdownload-legacy-export@1';
/** manifest.json 独立文件 schema（W-19 定稿，W-14 inc1 不消费）。 */
export const SCHEMA_MANIFEST: string = 'xdownload-legacy-export-manifest@1';

/** 单条导出任务（仅冻结白名单字段；无 id/state/out/total/done/headers/proxy）。 */
export interface LegacyTask {
  kind: string;
  urls: string[];
  name: string;
  status: string;
  totalBytes: number;
  completedBytes: number;
  savePathHint: string;
  sha256: string;
  createdAt: number;
}

/** manifest.files[] 条目（size+SHA 实算；taskIndex 关联任务下标）。 */
export interface ManifestFile {
  path: string;
  size: number;
  sha256: string;
  taskIndex: number;
}

/** 引擎 RPC 状态 → 导出 status 映射（缺省 paused；未知原值由调用方记 warnings）。 */
export function statusOf(state: string): string {
  switch (state) {
    case 'complete':
      return 'completed';
    case 'active':
    case 'probing':
    case 'running':
    case 'merging':
      return 'downloading';
    case 'paused':
    case 'waiting':
      return 'paused';
    case 'error':
      return 'error';
    default:
      return 'paused';
  }
}

/** URL 敏感性简判：userinfo（@）或敏感 query 参数名 → 条目级 fail（url-sensitive，不静默丢弃）。 */
export function isUrlSensitive(url: string): boolean {
  if (url.indexOf('@') >= 0) {
    return true;
  }
  const q: number = url.indexOf('?');
  if (q >= 0) {
    const low: string = url.substring(q).toLowerCase();
    if (low.indexOf('token=') >= 0 || low.indexOf('password=') >= 0
      || low.indexOf('passwd=') >= 0 || low.indexOf('auth=') >= 0
      || low.indexOf('key=') >= 0 || low.indexOf('secret=') >= 0) {
      return true;
    }
  }
  return false;
}

/** kind 推断（冻结枚举 http/https/hls/magnet/bittorrent；非法返回空串=条目 fail）。 */
export function kindOf(url: string, isBT: boolean): string {
  const low: string = url.toLowerCase();
  if (low.startsWith('magnet:')) {
    return 'magnet';
  }
  if (isBT) {
    return 'bittorrent';
  }
  const noQ: string = url.split('?')[0].toLowerCase();
  if (noQ.endsWith('.m3u8')) {
    return 'hls';
  }
  if (low.startsWith('https://')) {
    return 'https';
  }
  if (low.startsWith('http://')) {
    return 'http';
  }
  return '';
}

function uriOf(u: Object): string {
  const s: string = typeof u === 'string' ? (u as string) : '';
  if (s.length > 0) {
    return s;
  }
  const rec = u as Record<string, string>;
  if (rec && rec['uri']) {
    return rec['uri'];
  }
  return '';
}

function basenameOf(url: string): string {
  const noQ: string = url.split('?')[0];
  const segs: string[] = noQ.split('/');
  if (segs.length === 0 || segs[segs.length - 1].length === 0) {
    return 'task';
  }
  return segs[segs.length - 1];
}

function num(v: Object | undefined): number {
  if (v === undefined || v === null) {
    return 0;
  }
  const n: number = Number(String(v));
  return Number.isFinite(n) && n >= 0 ? n : 0;
}

/**
 * xdownload.getTaskDetail 行 → LegacyTask（白名单重建，逐条映射）。
 * 不合法/敏感条目回调 warn(url-sensitive|kind-unsupported|no-valid-url) 并返回 null（不入 tasks.json）。
 */
export function mapDetailToTask(detail: Record<string, Object>, warn: (w: string) => void): LegacyTask | null {
  const urls: string[] = [];
  const urisRaw = detail['uris'] as Array<Object> as Object;
  if (urisRaw instanceof Array) {
    for (const u of (urisRaw as Array<Object>)) {
      const s: string = uriOf(u);
      if (s.length === 0) {
        continue;
      }
      if (isUrlSensitive(s)) {
        warn('url-sensitive');
        continue;
      }
      urls.push(s);
    }
  }
  if (urls.length === 0) {
    warn('no-valid-url');
    return null;
  }
  const kind: string = kindOf(urls[0], (detail['isBT'] as Object as boolean) === true);
  if (kind === '') {
    warn('kind-unsupported');
    return null;
  }
  const outRaw: Object | undefined = detail['out'];
  const out: string = (outRaw !== undefined && outRaw !== null && String(outRaw).length > 0)
    ? String(outRaw).replace(/[\/\\]/g, '_') : basenameOf(urls[0]);
  let sha: string = '';
  const shaRaw: Object | undefined = detail['sha256'];
  if (shaRaw !== undefined && shaRaw !== null && /^[0-9a-fA-F]{64}$/.test(String(shaRaw))) {
    sha = String(shaRaw);
  }
  const t: LegacyTask = {
    kind: kind,
    urls: urls,
    name: out,
    status: statusOf(detail['status'] !== undefined ? String(detail['status']) : ''),
    totalBytes: num(detail['totalLength']),
    completedBytes: num(detail['completedLength']),
    savePathHint: `downloads/${out}`,
    sha256: sha,
    createdAt: num(detail['created']),
  };
  return t;
}

/** tasks.json 全文（UTF-8 无 BOM 由写入口保证；键集=冻结白名单）。 */
export function buildTasksJson(tasks: LegacyTask[], exportedAt: number, appVersion: string, mode: string): string {
  const top: Record<string, Object> = {
    'schema': SCHEMA_TASKS,
    'exportedAt': exportedAt as Object as number,
    'appVersion': appVersion as Object as string,
    'platform': 'harmony' as Object as string,
    'mode': mode as Object as string,
    'tasks': tasks as Object as Array<LegacyTask>
  };
  return JSON.stringify(top);
}

/** manifest.json 全文（网关仅 host、不含 token；complete=true 表示 tasks.json 已转正）。 */
export function buildManifestJson(exportedAt: number, appVersion: string, mode: string,
  gatewayHost: string, files: ManifestFile[], warnings: string[]): string {
  const top: Record<string, Object> = {
    'schema': SCHEMA_MANIFEST,
    'exportedAt': exportedAt as Object as number,
    'appVersion': appVersion as Object as string,
    'platform': 'harmony' as Object as string,
    'mode': mode as Object as string,
    'files': files as Object as Array<ManifestFile>,
    'warnings': warnings as Object as Array<string>,
    'complete': true as Object as boolean,
    'gatewayHost': gatewayHost as Object as string
  };
  return JSON.stringify(top);
}

/** 网关基址 → 仅 host（manifest.gatewayHost；解析失败返回空串，不臆造）。 */
export function hostOnly(gwBase: string): string {
  const m: RegExpMatchArray | null = gwBase.trim().match(/^[a-zA-Z][a-zA-Z0-9+.\-]*:\/\/([^\/?#]+)/);
  if (!m) {
    return '';
  }
  let authority: string = m[1];
  const at: number = authority.indexOf('@');
  if (at >= 0) {
    authority = authority.substring(at + 1);
  }
  const slash: number = authority.indexOf('/');
  if (slash >= 0) {
    authority = authority.substring(0, slash);
  }
  return authority.toLowerCase();
}

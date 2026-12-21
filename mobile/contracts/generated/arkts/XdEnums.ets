// GENERATED — 勿手改，源：engine-api.schema.json
// 源 SHA-256: engine-api.schema.json 5415f0070b43b214ce325ba52bd9491942acad6d8c3a06e64cd9cb60e3721144
// 源 SHA-256: errors.json 1acfef51b45ca4b688d0b46916c7932f5094cd2bd4e0772c1d921562595a0a68
// 生成器: mobile/tools/codegen/generate.mjs (v1.0.0)
// 契约版本: 1
// 可空性约定: required 字段无 ?；required + nullable 使用 T | null；optional 字段使用 ?。
// 缺席 vs null: 可选字段缺席表示默认语义；显式 null 仅在该字段类型含 null 时合法。

// ---------- 枚举 ----------
/** ErrorCode。默认 retryable 见 errorRetryableDefault。 */
export enum ErrorCode {
  E_STATE = "E_STATE",
  E_NOT_FOUND = "E_NOT_FOUND",
  E_INVALID = "E_INVALID",
  E_STORAGE_PERMISSION = "E_STORAGE_PERMISSION",
  E_STORAGE_CAPABILITY = "E_STORAGE_CAPABILITY",
  E_STORAGE_COMMIT = "E_STORAGE_COMMIT",
  E_STORAGE_EXPORT = "E_STORAGE_EXPORT",
  E_DISK_FULL = "E_DISK_FULL",
  E_NETWORK = "E_NETWORK",
  E_LIMIT = "E_LIMIT",
  E_CANCELLED = "E_CANCELLED",
  E_UNSUPPORTED = "E_UNSUPPORTED",
  E_CONFLICT = "E_CONFLICT",
  E_INTERNAL = "E_INTERNAL",
  E_PAYLOAD_TOO_LARGE = "E_PAYLOAD_TOO_LARGE",
  E_BAD_RESPONSE = "E_BAD_RESPONSE",
  E_TIMEOUT = "E_TIMEOUT",
  E_VERSION = "E_VERSION",
}

/** EngineState。 */
export enum EngineState {
  STARTING = "starting",
  RUNNING = "running",
  DEGRADED = "degraded",
  STOPPING = "stopping",
  STOPPED = "stopped",
}

/** TaskKind。 */
export enum TaskKind {
  HTTP = "http",
  FTP = "ftp",
  HLS = "hls",
  BT = "bt",
  MAGNET = "magnet",
}

/** TaskState。 */
export enum TaskState {
  WAITING = "waiting",
  CONNECTING = "connecting",
  DOWNLOADING = "downloading",
  PAUSED = "paused",
  VERIFYING = "verifying",
  COMPLETED = "completed",
  FAILED = "failed",
}

/** ConflictPolicy。 */
export enum ConflictPolicy {
  ASK = "ask",
  OVERWRITE = "overwrite",
  RENAME = "rename",
  SKIP = "skip",
}

/** TaskField。 */
export enum TaskField {
  ID = "id",
  REV = "rev",
  KIND = "kind",
  STATE = "state",
  NAME = "name",
  TOTAL_BYTES = "totalBytes",
  COMPLETED_BYTES = "completedBytes",
  SPEED_BPS = "speedBps",
  ETA_SEC = "etaSec",
  CONNECTIONS = "connections",
  TARGET_REF = "targetRef",
  REL_PATH = "relPath",
  ERROR = "error",
  CREATED_AT = "createdAt",
  STARTED_AT = "startedAt",
  COMPLETED_AT = "completedAt",
}

/** SettingKey。 */
export enum SettingKey {
  DEFAULT_TARGET_REF = "defaultTargetRef",
  DEFAULT_REL_DIR = "defaultRelDir",
  CONFLICT = "conflict",
  MAX_CONCURRENT = "maxConcurrent",
  CONNECTIONS_PER_TASK = "connectionsPerTask",
  GLOBAL_LIMIT_BPS = "globalLimitBps",
}

/** ChecksumSpec.algo。 */
export enum ChecksumAlgo {
  MD5 = "md5",
  SHA1 = "sha1",
  SHA256 = "sha256",
  SHA512 = "sha512",
}

/** TaskListParams.filter。 */
export enum TaskFilter {
  ALL = "all",
  ACTIVE = "active",
  WAITING = "waiting",
  PAUSED = "paused",
  COMPLETED = "completed",
  FAILED = "failed",
}

/** TaskListParams.sort.key。 */
export enum TaskSortKey {
  CREATED_AT = "createdAt",
  NAME = "name",
  STATE = "state",
  COMPLETED_BYTES = "completedBytes",
  SPEED_BPS = "speedBps",
}

/** TaskGetParams.include[]。 */
export enum TaskInclude {
  FILES = "files",
  PEERS = "peers",
  CONNECTIONS = "connections",
  SEGMENTS = "segments",
  TRACKERS = "trackers",
}

/** TaskActionParams.action。 */
export enum TaskAction {
  PAUSE = "pause",
  RESUME = "resume",
  REMOVE = "remove",
}

/** EngineStartParams.logLevel。 */
export enum LogLevel {
  DEBUG = "debug",
  INFO = "info",
  WARN = "warn",
  ERROR = "error",
}

/** TaskNotifyEventData.kind。 */
export enum TaskNotifyKind {
  COMPLETED = "completed",
  FAILED = "failed",
  ATTENTION = "attention",
}

/** Request.method。 */
export enum RequestMethod {
  ENGINE_START = "engine.start",
  ENGINE_INFO = "engine.info",
  ENGINE_STOP = "engine.stop",
  TASK_ADD = "task.add",
  TASK_LIST = "task.list",
  TASK_GET = "task.get",
  TASK_ACTION = "task.action",
  SETTINGS_GET = "settings.get",
  SETTINGS_PATCH = "settings.patch",
  QUEUE_STATS = "queue.stats",
  EVENTS_RESYNC = "events.resync",
}

/** Event.type。 */
export enum EventType {
  ENGINE_STATE = "engine.state",
  QUEUE_STATS = "queue.stats",
  TASK_UPSERT = "task.upsert",
  TASK_REMOVED = "task.removed",
  TASK_NOTIFY = "task.notify",
  SETTINGS_CHANGED = "settings.changed",
  ENGINE_WARNING = "engine.warning",
}

export function errorRetryableDefault(code: ErrorCode): boolean {
  switch (code) {
    case ErrorCode.E_STORAGE_COMMIT:
    case ErrorCode.E_STORAGE_EXPORT:
    case ErrorCode.E_NETWORK:
    case ErrorCode.E_CONFLICT:
    case ErrorCode.E_INTERNAL:
    case ErrorCode.E_TIMEOUT:
      return true;
    default:
      return false;
  }
}

// GENERATED — 勿手改，源：engine-api.v2.schema.json
// 源 SHA-256: engine-api.v2.schema.json bb314b4452a1f5c6a6e4f71bf6ca2a5a461241ffe799fdd81a5066735d774eb0
// 源 SHA-256: errors.v2.json 5b87708da9a27c377e79bfa5ef59be52f7b239494b2e5ca6609805a2afecc132
// 生成器: mobile/tools/codegen/generate.mjs (v1.0.0)
// 契约版本: 2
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
  E_CHECKSUM_MISMATCH = "E_CHECKSUM_MISMATCH",
  E_PROBE_FAILED = "E_PROBE_FAILED",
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
  LIMIT_BPS = "limitBps",
  EFFECTIVE_LIMIT_BPS = "effectiveLimitBps",
  CHECKSUM = "checksum",
  METADATA_STATE = "metadataState",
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

/** TaskActionParams.action。 */
export enum TaskAction {
  PAUSE = "pause",
  RESUME = "resume",
  REMOVE = "remove",
  RETRY = "retry",
  RETRIGGER_PUBLISH = "retrigger_publish",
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
  TASK_SELECT_FILES = "task.selectFiles",
  TASK_UPDATE = "task.update",
  TASK_REORDER = "task.reorder",
  SETTINGS_GET = "settings.get",
  SETTINGS_PATCH = "settings.patch",
  QUEUE_STATS = "queue.stats",
  EVENTS_RESYNC = "events.resync",
  URL_PROBE = "url.probe",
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

/** ChecksumAlgo。 */
export enum ChecksumAlgo {
  MD5 = "md5",
  SHA1 = "sha1",
  SHA256 = "sha256",
  SHA512 = "sha512",
}

/** ChecksumStatusKind。 */
export enum ChecksumStatusKind {
  PENDING = "pending",
  VERIFYING = "verifying",
  VERIFIED = "verified",
  MISMATCH = "mismatch",
  SKIPPED = "skipped",
}

/** MetadataState。 */
export enum MetadataState {
  FETCHING = "fetching",
  READY = "ready",
  FAILED = "failed",
}

/** ConnectionState。 */
export enum ConnectionState {
  CONNECTING = "connecting",
  ACTIVE = "active",
  IDLE = "idle",
  ERROR = "error",
}

/** SegmentState。 */
export enum SegmentState {
  PENDING = "pending",
  ACTIVE = "active",
  DONE = "done",
}

/** TrackerState。 */
export enum TrackerState {
  IDLE = "idle",
  WORKING = "working",
  ERROR = "error",
  DISABLED = "disabled",
}

/** ProbeKind。 */
export enum ProbeKind {
  HTTP = "http",
  HLS = "hls",
  UNKNOWN = "unknown",
}

/** SettingsGroup。 */
export enum SettingsGroup {
  ALL = "all",
}

/** TaskInclude。 */
export enum TaskInclude {
  FILES = "files",
  PEERS = "peers",
  CONNECTIONS = "connections",
  SEGMENTS = "segments",
  TRACKERS = "trackers",
}

export function errorRetryableDefault(code: ErrorCode): boolean {
  switch (code) {
    case ErrorCode.E_STORAGE_COMMIT:
    case ErrorCode.E_STORAGE_EXPORT:
    case ErrorCode.E_NETWORK:
    case ErrorCode.E_CONFLICT:
    case ErrorCode.E_INTERNAL:
    case ErrorCode.E_TIMEOUT:
    case ErrorCode.E_PROBE_FAILED:
      return true;
    default:
      return false;
  }
}

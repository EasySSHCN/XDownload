// GENERATED — 勿手改，源：engine-api.v2.schema.json
// 源 SHA-256: engine-api.v2.schema.json bb314b4452a1f5c6a6e4f71bf6ca2a5a461241ffe799fdd81a5066735d774eb0
// 源 SHA-256: errors.v2.json 5b87708da9a27c377e79bfa5ef59be52f7b239494b2e5ca6609805a2afecc132
// 生成器: mobile/tools/codegen/generate.mjs (v1.0.0)
// 契约版本: 2
// 可空性约定: required 字段无 ?；required + nullable 使用 T | null；optional 字段使用 ?。
// 缺席 vs null: 可选字段缺席表示默认语义；显式 null 仅在该字段类型含 null 时合法。
import {
  ErrorCode,
  EngineState,
  TaskKind,
  TaskState,
  ConflictPolicy,
  TaskField,
  SettingKey,
  TaskFilter,
  TaskSortKey,
  TaskAction,
  LogLevel,
  TaskNotifyKind,
  RequestMethod,
  EventType,
  ChecksumAlgo,
  ChecksumStatusKind,
  MetadataState,
  ConnectionState,
  SegmentState,
  TrackerState,
  ProbeKind,
  SettingsGroup,
  TaskInclude
} from './XdEnums';
import {
  ErrorObject,
  TaskSummary,
  QueueStats,
  SettingsValues,
  SettingsPatch,
  ChecksumSpec,
  TaskAddOptions,
  TaskAddParams,
  TaskAddUrl,
  TaskAddResult,
  TaskAddTaskResult,
  TaskListParams,
  TaskSort,
  TaskListResult,
  TaskGetParams,
  TaskActionParams,
  TaskActionItemResult,
  TaskActionResult,
  SettingsGetParams,
  SettingsGetResult,
  SettingsPatchParams,
  SettingsPatchResult,
  QueueStatsParams,
  EventsResyncParams,
  EventsResyncResult,
  EngineStartParams,
  EngineStartResult,
  EngineInfoParams,
  EngineInfoResult,
  EngineStopParams,
  EngineStopResult,
  EngineStateEventData,
  TaskUpsertEventData,
  TaskRemovedEventData,
  TaskNotifyEventData,
  SettingsChangedEventData,
  EngineWarningEventData,
  Request,
  Response,
  Event,
  ChecksumStatus,
  TaskDetail,
  FileEntry,
  PeerEntry,
  ConnectionEntry,
  SegmentEntry,
  TrackerEntry,
  TaskMutationResult,
  TaskSelectFilesParams,
  TaskUpdatePatch,
  TaskUpdateParams,
  TaskReorderParams,
  TaskReorderResult,
  UrlProbeParams,
  ProbeResult
} from './XdModels';

// ---------- 类型守卫 ----------
// 守卫覆盖生成的枚举与对象字段形状；Request.params 按 method、Event.data 按 type 的细分绑定由 schema allOf 表达，调用点按 XD_METHODS / XD_EVENT_TYPES 分派到对应模型。

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function hasOwn(value: Record<string, unknown>, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(value, key);
}

function isIntegerNumber(value: unknown, minimum?: number, maximum?: number): value is number {
  if (typeof value !== "number" || !Number.isInteger(value)) {
    return false;
  }
  if (minimum !== undefined && value < minimum) {
    return false;
  }
  if (maximum !== undefined && value > maximum) {
    return false;
  }
  return true;
}

/** ErrorCode。 */
export function isErrorCode(value: unknown): value is ErrorCode {
  return (
    value === ErrorCode.E_STATE ||
    value === ErrorCode.E_NOT_FOUND ||
    value === ErrorCode.E_INVALID ||
    value === ErrorCode.E_STORAGE_PERMISSION ||
    value === ErrorCode.E_STORAGE_CAPABILITY ||
    value === ErrorCode.E_STORAGE_COMMIT ||
    value === ErrorCode.E_STORAGE_EXPORT ||
    value === ErrorCode.E_DISK_FULL ||
    value === ErrorCode.E_NETWORK ||
    value === ErrorCode.E_LIMIT ||
    value === ErrorCode.E_CANCELLED ||
    value === ErrorCode.E_UNSUPPORTED ||
    value === ErrorCode.E_CONFLICT ||
    value === ErrorCode.E_INTERNAL ||
    value === ErrorCode.E_PAYLOAD_TOO_LARGE ||
    value === ErrorCode.E_BAD_RESPONSE ||
    value === ErrorCode.E_TIMEOUT ||
    value === ErrorCode.E_VERSION ||
    value === ErrorCode.E_CHECKSUM_MISMATCH ||
    value === ErrorCode.E_PROBE_FAILED
  );
}

/** EngineState。 */
export function isEngineState(value: unknown): value is EngineState {
  return (
    value === EngineState.STARTING ||
    value === EngineState.RUNNING ||
    value === EngineState.DEGRADED ||
    value === EngineState.STOPPING ||
    value === EngineState.STOPPED
  );
}

/** TaskKind。 */
export function isTaskKind(value: unknown): value is TaskKind {
  return (
    value === TaskKind.HTTP ||
    value === TaskKind.FTP ||
    value === TaskKind.HLS ||
    value === TaskKind.BT ||
    value === TaskKind.MAGNET
  );
}

/** TaskState。 */
export function isTaskState(value: unknown): value is TaskState {
  return (
    value === TaskState.WAITING ||
    value === TaskState.CONNECTING ||
    value === TaskState.DOWNLOADING ||
    value === TaskState.PAUSED ||
    value === TaskState.VERIFYING ||
    value === TaskState.COMPLETED ||
    value === TaskState.FAILED
  );
}

/** ConflictPolicy。 */
export function isConflictPolicy(value: unknown): value is ConflictPolicy {
  return (
    value === ConflictPolicy.ASK ||
    value === ConflictPolicy.OVERWRITE ||
    value === ConflictPolicy.RENAME ||
    value === ConflictPolicy.SKIP
  );
}

/** TaskField。 */
export function isTaskField(value: unknown): value is TaskField {
  return (
    value === TaskField.ID ||
    value === TaskField.REV ||
    value === TaskField.KIND ||
    value === TaskField.STATE ||
    value === TaskField.NAME ||
    value === TaskField.TOTAL_BYTES ||
    value === TaskField.COMPLETED_BYTES ||
    value === TaskField.SPEED_BPS ||
    value === TaskField.ETA_SEC ||
    value === TaskField.CONNECTIONS ||
    value === TaskField.TARGET_REF ||
    value === TaskField.REL_PATH ||
    value === TaskField.ERROR ||
    value === TaskField.CREATED_AT ||
    value === TaskField.STARTED_AT ||
    value === TaskField.COMPLETED_AT ||
    value === TaskField.LIMIT_BPS ||
    value === TaskField.EFFECTIVE_LIMIT_BPS ||
    value === TaskField.CHECKSUM ||
    value === TaskField.METADATA_STATE
  );
}

/** SettingKey。 */
export function isSettingKey(value: unknown): value is SettingKey {
  return (
    value === SettingKey.DEFAULT_TARGET_REF ||
    value === SettingKey.DEFAULT_REL_DIR ||
    value === SettingKey.CONFLICT ||
    value === SettingKey.MAX_CONCURRENT ||
    value === SettingKey.CONNECTIONS_PER_TASK ||
    value === SettingKey.GLOBAL_LIMIT_BPS
  );
}

/** TaskListParams.filter。 */
export function isTaskFilter(value: unknown): value is TaskFilter {
  return (
    value === TaskFilter.ALL ||
    value === TaskFilter.ACTIVE ||
    value === TaskFilter.WAITING ||
    value === TaskFilter.PAUSED ||
    value === TaskFilter.COMPLETED ||
    value === TaskFilter.FAILED
  );
}

/** TaskListParams.sort.key。 */
export function isTaskSortKey(value: unknown): value is TaskSortKey {
  return (
    value === TaskSortKey.CREATED_AT ||
    value === TaskSortKey.NAME ||
    value === TaskSortKey.STATE ||
    value === TaskSortKey.COMPLETED_BYTES ||
    value === TaskSortKey.SPEED_BPS
  );
}

/** TaskActionParams.action。 */
export function isTaskAction(value: unknown): value is TaskAction {
  return (
    value === TaskAction.PAUSE ||
    value === TaskAction.RESUME ||
    value === TaskAction.REMOVE ||
    value === TaskAction.RETRY ||
    value === TaskAction.RETRIGGER_PUBLISH
  );
}

/** EngineStartParams.logLevel。 */
export function isLogLevel(value: unknown): value is LogLevel {
  return (
    value === LogLevel.DEBUG ||
    value === LogLevel.INFO ||
    value === LogLevel.WARN ||
    value === LogLevel.ERROR
  );
}

/** TaskNotifyEventData.kind。 */
export function isTaskNotifyKind(value: unknown): value is TaskNotifyKind {
  return value === TaskNotifyKind.COMPLETED || value === TaskNotifyKind.FAILED || value === TaskNotifyKind.ATTENTION;
}

/** Request.method。 */
export function isRequestMethod(value: unknown): value is RequestMethod {
  return (
    value === RequestMethod.ENGINE_START ||
    value === RequestMethod.ENGINE_INFO ||
    value === RequestMethod.ENGINE_STOP ||
    value === RequestMethod.TASK_ADD ||
    value === RequestMethod.TASK_LIST ||
    value === RequestMethod.TASK_GET ||
    value === RequestMethod.TASK_ACTION ||
    value === RequestMethod.TASK_SELECT_FILES ||
    value === RequestMethod.TASK_UPDATE ||
    value === RequestMethod.TASK_REORDER ||
    value === RequestMethod.SETTINGS_GET ||
    value === RequestMethod.SETTINGS_PATCH ||
    value === RequestMethod.QUEUE_STATS ||
    value === RequestMethod.EVENTS_RESYNC ||
    value === RequestMethod.URL_PROBE
  );
}

/** Event.type。 */
export function isEventType(value: unknown): value is EventType {
  return (
    value === EventType.ENGINE_STATE ||
    value === EventType.QUEUE_STATS ||
    value === EventType.TASK_UPSERT ||
    value === EventType.TASK_REMOVED ||
    value === EventType.TASK_NOTIFY ||
    value === EventType.SETTINGS_CHANGED ||
    value === EventType.ENGINE_WARNING
  );
}

/** ChecksumAlgo。 */
export function isChecksumAlgo(value: unknown): value is ChecksumAlgo {
  return (
    value === ChecksumAlgo.MD5 ||
    value === ChecksumAlgo.SHA1 ||
    value === ChecksumAlgo.SHA256 ||
    value === ChecksumAlgo.SHA512
  );
}

/** ChecksumStatusKind。 */
export function isChecksumStatusKind(value: unknown): value is ChecksumStatusKind {
  return (
    value === ChecksumStatusKind.PENDING ||
    value === ChecksumStatusKind.VERIFYING ||
    value === ChecksumStatusKind.VERIFIED ||
    value === ChecksumStatusKind.MISMATCH ||
    value === ChecksumStatusKind.SKIPPED
  );
}

/** MetadataState。 */
export function isMetadataState(value: unknown): value is MetadataState {
  return value === MetadataState.FETCHING || value === MetadataState.READY || value === MetadataState.FAILED;
}

/** ConnectionState。 */
export function isConnectionState(value: unknown): value is ConnectionState {
  return (
    value === ConnectionState.CONNECTING ||
    value === ConnectionState.ACTIVE ||
    value === ConnectionState.IDLE ||
    value === ConnectionState.ERROR
  );
}

/** SegmentState。 */
export function isSegmentState(value: unknown): value is SegmentState {
  return value === SegmentState.PENDING || value === SegmentState.ACTIVE || value === SegmentState.DONE;
}

/** TrackerState。 */
export function isTrackerState(value: unknown): value is TrackerState {
  return (
    value === TrackerState.IDLE ||
    value === TrackerState.WORKING ||
    value === TrackerState.ERROR ||
    value === TrackerState.DISABLED
  );
}

/** ProbeKind。 */
export function isProbeKind(value: unknown): value is ProbeKind {
  return value === ProbeKind.HTTP || value === ProbeKind.HLS || value === ProbeKind.UNKNOWN;
}

/** SettingsGroup。 */
export function isSettingsGroup(value: unknown): value is SettingsGroup {
  return value === SettingsGroup.ALL;
}

/** TaskInclude。 */
export function isTaskInclude(value: unknown): value is TaskInclude {
  return (
    value === TaskInclude.FILES ||
    value === TaskInclude.PEERS ||
    value === TaskInclude.CONNECTIONS ||
    value === TaskInclude.SEGMENTS ||
    value === TaskInclude.TRACKERS
  );
}

/** Error。 */
export function isErrorObject(value: unknown): value is ErrorObject {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "code")) {
    return false;
  }
  if (!(isErrorCode(value.code))) {
    return false;
  }
  if (!hasOwn(value, "retryable")) {
    return false;
  }
  if (!(typeof value.retryable === "boolean")) {
    return false;
  }
  if (value.detail !== undefined && !(typeof value.detail === "string")) {
    return false;
  }
  return true;
}

/** TaskSummary。 */
export function isTaskSummary(value: unknown): value is TaskSummary {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "id")) {
    return false;
  }
  if (!((typeof value.id === "string" && value.id.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "rev")) {
    return false;
  }
  if (!(isIntegerNumber(value.rev, 1, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "kind")) {
    return false;
  }
  if (!(isTaskKind(value.kind))) {
    return false;
  }
  if (!hasOwn(value, "state")) {
    return false;
  }
  if (!(isTaskState(value.state))) {
    return false;
  }
  if (!hasOwn(value, "name")) {
    return false;
  }
  if (!((typeof value.name === "string" && value.name.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "totalBytes")) {
    return false;
  }
  if (!((value.totalBytes === null || (isIntegerNumber(value.totalBytes, 0))))) {
    return false;
  }
  if (!hasOwn(value, "completedBytes")) {
    return false;
  }
  if (!(isIntegerNumber(value.completedBytes, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "speedBps")) {
    return false;
  }
  if (!(isIntegerNumber(value.speedBps, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "etaSec")) {
    return false;
  }
  if (!((value.etaSec === null || (isIntegerNumber(value.etaSec, 0))))) {
    return false;
  }
  if (!hasOwn(value, "connections")) {
    return false;
  }
  if (!(isIntegerNumber(value.connections, 0))) {
    return false;
  }
  if (!hasOwn(value, "targetRef")) {
    return false;
  }
  if (!((typeof value.targetRef === "string" && value.targetRef.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "relPath")) {
    return false;
  }
  if (!(typeof value.relPath === "string")) {
    return false;
  }
  if (!hasOwn(value, "error")) {
    return false;
  }
  if (!((value.error === null || (isErrorObject(value.error))))) {
    return false;
  }
  if (!hasOwn(value, "createdAt")) {
    return false;
  }
  if (!(isIntegerNumber(value.createdAt, 0, 4102444800))) {
    return false;
  }
  if (!hasOwn(value, "startedAt")) {
    return false;
  }
  if (!((value.startedAt === null || (isIntegerNumber(value.startedAt, 0, 4102444800))))) {
    return false;
  }
  if (!hasOwn(value, "completedAt")) {
    return false;
  }
  if (!((value.completedAt === null || (isIntegerNumber(value.completedAt, 0, 4102444800))))) {
    return false;
  }
  if (value.limitBps !== undefined && !(isIntegerNumber(value.limitBps, 0, 9007199254740991))) {
    return false;
  }
  if (value.effectiveLimitBps !== undefined && !(isIntegerNumber(value.effectiveLimitBps, 0, 9007199254740991))) {
    return false;
  }
  if (value.checksum !== undefined && !(isChecksumStatus(value.checksum))) {
    return false;
  }
  if (value.metadataState !== undefined && !(isMetadataState(value.metadataState))) {
    return false;
  }
  return true;
}

/** QueueStats。 */
export function isQueueStats(value: unknown): value is QueueStats {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "active")) {
    return false;
  }
  if (!(isIntegerNumber(value.active, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "waiting")) {
    return false;
  }
  if (!(isIntegerNumber(value.waiting, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "paused")) {
    return false;
  }
  if (!(isIntegerNumber(value.paused, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "speedBps")) {
    return false;
  }
  if (!(isIntegerNumber(value.speedBps, 0, 9007199254740991))) {
    return false;
  }
  if (value.sessionDown !== undefined && !(isIntegerNumber(value.sessionDown, 0, 9007199254740991))) {
    return false;
  }
  if (value.sessionUp !== undefined && !(isIntegerNumber(value.sessionUp, 0, 9007199254740991))) {
    return false;
  }
  if (value.upBps !== undefined && !(isIntegerNumber(value.upBps, 0, 9007199254740991))) {
    return false;
  }
  return true;
}

/** SettingsValues。 */
export function isSettingsValues(value: unknown): value is SettingsValues {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "defaultTargetRef")) {
    return false;
  }
  if (!((typeof value.defaultTargetRef === "string" && value.defaultTargetRef.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "defaultRelDir")) {
    return false;
  }
  if (!(typeof value.defaultRelDir === "string")) {
    return false;
  }
  if (!hasOwn(value, "conflict")) {
    return false;
  }
  if (!(isConflictPolicy(value.conflict))) {
    return false;
  }
  if (!hasOwn(value, "maxConcurrent")) {
    return false;
  }
  if (!(isIntegerNumber(value.maxConcurrent, 1, 16))) {
    return false;
  }
  if (!hasOwn(value, "connectionsPerTask")) {
    return false;
  }
  if (!(isIntegerNumber(value.connectionsPerTask, 1, 64))) {
    return false;
  }
  if (!hasOwn(value, "globalLimitBps")) {
    return false;
  }
  if (!(isIntegerNumber(value.globalLimitBps, 0, 9007199254740991))) {
    return false;
  }
  return true;
}

/** SettingsPatch。 */
export function isSettingsPatch(value: unknown): value is SettingsPatch {
  if (!isRecord(value)) {
    return false;
  }
  if (Object.keys(value).length < 1) {
    return false;
  }
  if (value.defaultTargetRef !== undefined && !((typeof value.defaultTargetRef === "string" && value.defaultTargetRef.length >= 1))) {
    return false;
  }
  if (value.defaultRelDir !== undefined && !(typeof value.defaultRelDir === "string")) {
    return false;
  }
  if (value.conflict !== undefined && !(isConflictPolicy(value.conflict))) {
    return false;
  }
  if (value.maxConcurrent !== undefined && !(isIntegerNumber(value.maxConcurrent, 1, 16))) {
    return false;
  }
  if (value.connectionsPerTask !== undefined && !(isIntegerNumber(value.connectionsPerTask, 1, 64))) {
    return false;
  }
  if (value.globalLimitBps !== undefined && !(isIntegerNumber(value.globalLimitBps, 0, 9007199254740991))) {
    return false;
  }
  return true;
}

/** ChecksumSpec。 */
export function isChecksumSpec(value: unknown): value is ChecksumSpec {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "algo")) {
    return false;
  }
  if (!(isChecksumAlgo(value.algo))) {
    return false;
  }
  if (!hasOwn(value, "expected")) {
    return false;
  }
  if (!((typeof value.expected === "string" && value.expected.length >= 1))) {
    return false;
  }
  return true;
}

/** TaskAddOptions。 */
export function isTaskAddOptions(value: unknown): value is TaskAddOptions {
  if (!isRecord(value)) {
    return false;
  }
  if (value.targetRef !== undefined && !((typeof value.targetRef === "string" && value.targetRef.length >= 1))) {
    return false;
  }
  if (value.relDir !== undefined && !(typeof value.relDir === "string")) {
    return false;
  }
  if (value.fileName !== undefined && !((typeof value.fileName === "string" && value.fileName.length >= 1))) {
    return false;
  }
  if (value.headersRef !== undefined && !((typeof value.headersRef === "string" && value.headersRef.length >= 1))) {
    return false;
  }
  if (value.proxyRef !== undefined && !((typeof value.proxyRef === "string" && value.proxyRef.length >= 1))) {
    return false;
  }
  if (value.checksum !== undefined && !(isChecksumSpec(value.checksum))) {
    return false;
  }
  if (value.conflict !== undefined && !(isConflictPolicy(value.conflict))) {
    return false;
  }
  if (value.startPaused !== undefined && !(typeof value.startPaused === "boolean")) {
    return false;
  }
  if (value.connections !== undefined && !(isIntegerNumber(value.connections, 1, 64))) {
    return false;
  }
  if (value.limitBps !== undefined && !(isIntegerNumber(value.limitBps, 0, 9007199254740991))) {
    return false;
  }
  if (value.selectedFiles !== undefined && !((Array.isArray(value.selectedFiles) && value.selectedFiles.length >= 1 && new Set(value.selectedFiles).size === value.selectedFiles.length && value.selectedFiles.every((item: unknown) => (isIntegerNumber(item, 0, 9007199254740991)))))) {
    return false;
  }
  return true;
}

/** TaskAddParams。 */
export function isTaskAddParams(value: unknown): value is TaskAddParams {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "urls")) {
    return false;
  }
  if (!((Array.isArray(value.urls) && value.urls.length >= 1 && value.urls.every((item: unknown) => (isTaskAddUrl(item)))))) {
    return false;
  }
  if (value.options !== undefined && !(isTaskAddOptions(value.options))) {
    return false;
  }
  return true;
}

/** TaskAddParams.urls[]。 */
export function isTaskAddUrl(value: unknown): value is TaskAddUrl {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "url")) {
    return false;
  }
  if (!((typeof value.url === "string" && value.url.length >= 1))) {
    return false;
  }
  if (value.kind !== undefined && !(isTaskKind(value.kind))) {
    return false;
  }
  return true;
}

/** TaskAddResult。 */
export function isTaskAddResult(value: unknown): value is TaskAddResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "tasks")) {
    return false;
  }
  if (!((Array.isArray(value.tasks) && value.tasks.every((item: unknown) => (isTaskAddTaskResult(item)))))) {
    return false;
  }
  return true;
}

/** TaskAddResult.tasks[]。 */
export function isTaskAddTaskResult(value: unknown): value is TaskAddTaskResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "id")) {
    return false;
  }
  if (!((typeof value.id === "string" && value.id.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "state")) {
    return false;
  }
  if (!(isTaskState(value.state))) {
    return false;
  }
  if (value.name !== undefined && !((typeof value.name === "string" && value.name.length >= 1))) {
    return false;
  }
  if (value.kind !== undefined && !(isTaskKind(value.kind))) {
    return false;
  }
  return true;
}

/** TaskListParams。 */
export function isTaskListParams(value: unknown): value is TaskListParams {
  if (!isRecord(value)) {
    return false;
  }
  if (value.filter !== undefined && !(isTaskFilter(value.filter))) {
    return false;
  }
  if (value.sort !== undefined && !(isTaskSort(value.sort))) {
    return false;
  }
  if (value.cursor !== undefined && !((value.cursor === null || (typeof value.cursor === "string")))) {
    return false;
  }
  if (value.limit !== undefined && !(isIntegerNumber(value.limit, 1, 200))) {
    return false;
  }
  return true;
}

/** TaskListParams.sort。 */
export function isTaskSort(value: unknown): value is TaskSort {
  if (!isRecord(value)) {
    return false;
  }
  if (value.key !== undefined && !(isTaskSortKey(value.key))) {
    return false;
  }
  if (value.desc !== undefined && !(typeof value.desc === "boolean")) {
    return false;
  }
  return true;
}

/** TaskListResult。 */
export function isTaskListResult(value: unknown): value is TaskListResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "items")) {
    return false;
  }
  if (!((Array.isArray(value.items) && value.items.every((item: unknown) => (isTaskSummary(item)))))) {
    return false;
  }
  if (!hasOwn(value, "total")) {
    return false;
  }
  if (!(isIntegerNumber(value.total, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "rev")) {
    return false;
  }
  if (!(isIntegerNumber(value.rev, 0, 9007199254740991))) {
    return false;
  }
  if (value.nextCursor !== undefined && !((typeof value.nextCursor === "string" && value.nextCursor.length >= 1))) {
    return false;
  }
  return true;
}

/** TaskGetParams。 */
export function isTaskGetParams(value: unknown): value is TaskGetParams {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "id")) {
    return false;
  }
  if (!((typeof value.id === "string" && value.id.length >= 1))) {
    return false;
  }
  if (value.include !== undefined && !((value.include === null || ((Array.isArray(value.include) && new Set(value.include).size === value.include.length && value.include.every((item: unknown) => (isTaskInclude(item)))))))) {
    return false;
  }
  return true;
}

/** TaskActionParams。 */
export function isTaskActionParams(value: unknown): value is TaskActionParams {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "ids")) {
    return false;
  }
  if (!((Array.isArray(value.ids) && value.ids.length >= 1 && new Set(value.ids).size === value.ids.length && value.ids.every((item: unknown) => ((typeof item === "string" && item.length >= 1)))))) {
    return false;
  }
  if (!hasOwn(value, "action")) {
    return false;
  }
  if (!(isTaskAction(value.action))) {
    return false;
  }
  if (value.deleteFiles !== undefined && !(typeof value.deleteFiles === "boolean")) {
    return false;
  }
  return true;
}

/** TaskActionItemResult。 */
export function isTaskActionItemResult(value: unknown): value is TaskActionItemResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "id")) {
    return false;
  }
  if (!((typeof value.id === "string" && value.id.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "ok")) {
    return false;
  }
  if (!(typeof value.ok === "boolean")) {
    return false;
  }
  if (value.error !== undefined && !((value.error === null || (isErrorObject(value.error))))) {
    return false;
  }
  return true;
}

/** TaskActionResult。 */
export function isTaskActionResult(value: unknown): value is TaskActionResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "results")) {
    return false;
  }
  if (!((Array.isArray(value.results) && value.results.every((item: unknown) => (isTaskActionItemResult(item)))))) {
    return false;
  }
  return true;
}

/** SettingsGetParams。 */
export function isSettingsGetParams(value: unknown): value is SettingsGetParams {
  if (!isRecord(value)) {
    return false;
  }
  if (value.group !== undefined && !((value.group === null || (isSettingsGroup(value.group))))) {
    return false;
  }
  return true;
}

/** SettingsGetResult。 */
export function isSettingsGetResult(value: unknown): value is SettingsGetResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "rev")) {
    return false;
  }
  if (!(isIntegerNumber(value.rev, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "values")) {
    return false;
  }
  if (!(isSettingsValues(value.values))) {
    return false;
  }
  return true;
}

/** SettingsPatchParams。 */
export function isSettingsPatchParams(value: unknown): value is SettingsPatchParams {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "rev")) {
    return false;
  }
  if (!(isIntegerNumber(value.rev, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "patch")) {
    return false;
  }
  if (!(isSettingsPatch(value.patch))) {
    return false;
  }
  return true;
}

/** SettingsPatchResult。 */
export function isSettingsPatchResult(value: unknown): value is SettingsPatchResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "rev")) {
    return false;
  }
  if (!(isIntegerNumber(value.rev, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "values")) {
    return false;
  }
  if (!(isSettingsValues(value.values))) {
    return false;
  }
  return true;
}

/** QueueStatsParams。 */
export function isQueueStatsParams(value: unknown): value is QueueStatsParams {
  if (!isRecord(value)) {
    return false;
  }
  return true;
}

/** EventsResyncParams。 */
export function isEventsResyncParams(value: unknown): value is EventsResyncParams {
  if (!isRecord(value)) {
    return false;
  }
  if (value.sinceSeq !== undefined && !((value.sinceSeq === null || (isIntegerNumber(value.sinceSeq, 0, 9007199254740991))))) {
    return false;
  }
  if (value.cursor !== undefined && !((value.cursor === null || (typeof value.cursor === "string")))) {
    return false;
  }
  return true;
}

/** EventsResyncResult。 */
export function isEventsResyncResult(value: unknown): value is EventsResyncResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "sessionSeq")) {
    return false;
  }
  if (!(isIntegerNumber(value.sessionSeq, 1, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "seq")) {
    return false;
  }
  if (!(isIntegerNumber(value.seq, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "tasks")) {
    return false;
  }
  if (!((Array.isArray(value.tasks) && value.tasks.every((item: unknown) => (isTaskSummary(item)))))) {
    return false;
  }
  if (!hasOwn(value, "stats")) {
    return false;
  }
  if (!(isQueueStats(value.stats))) {
    return false;
  }
  if (!hasOwn(value, "settingsRev")) {
    return false;
  }
  if (!(isIntegerNumber(value.settingsRev, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "reset")) {
    return false;
  }
  if (!(typeof value.reset === "boolean")) {
    return false;
  }
  return true;
}

/** EngineStartParams。 */
export function isEngineStartParams(value: unknown): value is EngineStartParams {
  if (!isRecord(value)) {
    return false;
  }
  if (value.dataDir !== undefined && !((typeof value.dataDir === "string" && value.dataDir.length >= 1))) {
    return false;
  }
  if (value.workDir !== undefined && !((typeof value.workDir === "string" && value.workDir.length >= 1))) {
    return false;
  }
  if (value.logLevel !== undefined && !(isLogLevel(value.logLevel))) {
    return false;
  }
  if (value.flags !== undefined && !(isRecord(value.flags))) {
    return false;
  }
  return true;
}

/** EngineStartResult。 */
export function isEngineStartResult(value: unknown): value is EngineStartResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "state")) {
    return false;
  }
  if (!(value.state === "running")) {
    return false;
  }
  return true;
}

/** EngineInfoParams。 */
export function isEngineInfoParams(value: unknown): value is EngineInfoParams {
  if (!isRecord(value)) {
    return false;
  }
  return true;
}

/** EngineInfoResult。 */
export function isEngineInfoResult(value: unknown): value is EngineInfoResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "version")) {
    return false;
  }
  if (!((typeof value.version === "string" && value.version.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "abi")) {
    return false;
  }
  if (!(value.abi === 1)) {
    return false;
  }
  if (!hasOwn(value, "caps")) {
    return false;
  }
  if (!((Array.isArray(value.caps) && value.caps.every((item: unknown) => ((typeof item === "string" && item.length >= 1)))))) {
    return false;
  }
  if (!hasOwn(value, "sessionSeq")) {
    return false;
  }
  if (!(isIntegerNumber(value.sessionSeq, 1, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "contractVersion")) {
    return false;
  }
  if (!(value.contractVersion === 2)) {
    return false;
  }
  if (!hasOwn(value, "minClientVersion")) {
    return false;
  }
  if (!(value.minClientVersion === 2)) {
    return false;
  }
  return true;
}

/** EngineStopParams。 */
export function isEngineStopParams(value: unknown): value is EngineStopParams {
  if (!isRecord(value)) {
    return false;
  }
  if (value.flush !== undefined && !(typeof value.flush === "boolean")) {
    return false;
  }
  return true;
}

/** EngineStopResult。 */
export function isEngineStopResult(value: unknown): value is EngineStopResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "state")) {
    return false;
  }
  if (!(value.state === "stopped")) {
    return false;
  }
  return true;
}

/** EngineStateEventData。 */
export function isEngineStateEventData(value: unknown): value is EngineStateEventData {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "state")) {
    return false;
  }
  if (!(isEngineState(value.state))) {
    return false;
  }
  return true;
}

/** TaskUpsertEventData。 */
export function isTaskUpsertEventData(value: unknown): value is TaskUpsertEventData {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "task")) {
    return false;
  }
  if (!(isTaskSummary(value.task))) {
    return false;
  }
  if (!hasOwn(value, "changed")) {
    return false;
  }
  if (!((Array.isArray(value.changed) && value.changed.length >= 1 && new Set(value.changed).size === value.changed.length && value.changed.every((item: unknown) => (isTaskField(item)))))) {
    return false;
  }
  return true;
}

/** TaskRemovedEventData。 */
export function isTaskRemovedEventData(value: unknown): value is TaskRemovedEventData {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "id")) {
    return false;
  }
  if (!((typeof value.id === "string" && value.id.length >= 1))) {
    return false;
  }
  return true;
}

/** TaskNotifyEventData。 */
export function isTaskNotifyEventData(value: unknown): value is TaskNotifyEventData {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "id")) {
    return false;
  }
  if (!((typeof value.id === "string" && value.id.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "kind")) {
    return false;
  }
  if (!(isTaskNotifyKind(value.kind))) {
    return false;
  }
  if (value.code !== undefined && !((value.code === null || (isErrorCode(value.code))))) {
    return false;
  }
  return true;
}

/** SettingsChangedEventData。 */
export function isSettingsChangedEventData(value: unknown): value is SettingsChangedEventData {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "rev")) {
    return false;
  }
  if (!(isIntegerNumber(value.rev, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "changed")) {
    return false;
  }
  if (!((Array.isArray(value.changed) && value.changed.length >= 1 && new Set(value.changed).size === value.changed.length && value.changed.every((item: unknown) => (isSettingKey(item)))))) {
    return false;
  }
  return true;
}

/** EngineWarningEventData。 */
export function isEngineWarningEventData(value: unknown): value is EngineWarningEventData {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "code")) {
    return false;
  }
  if (!((typeof value.code === "string" && /^W_[A-Z][A-Z0-9_]*$/.test(value.code)))) {
    return false;
  }
  if (value.detail !== undefined && !(typeof value.detail === "string")) {
    return false;
  }
  return true;
}

/** Request。 */
export function isRequest(value: unknown): value is Request {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "v")) {
    return false;
  }
  if (!(value.v === 2)) {
    return false;
  }
  if (!hasOwn(value, "method")) {
    return false;
  }
  if (!(isRequestMethod(value.method))) {
    return false;
  }
  if (!hasOwn(value, "params")) {
    return false;
  }
  if (!(isRecord(value.params))) {
    return false;
  }
  if (value.id !== undefined && !((typeof value.id === "string" && value.id.length >= 1))) {
    return false;
  }
  if (value.timeoutMs !== undefined && !(isIntegerNumber(value.timeoutMs, 1, 30000))) {
    return false;
  }
  return true;
}

/** Response。 */
export function isResponse(value: unknown): value is Response {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "v")) {
    return false;
  }
  if (!(value.v === 2)) {
    return false;
  }
  if (!hasOwn(value, "ok")) {
    return false;
  }
  if (!(typeof value.ok === "boolean")) {
    return false;
  }
  if (value.result !== undefined && !(isRecord(value.result))) {
    return false;
  }
  if (value.error !== undefined && !(isErrorObject(value.error))) {
    return false;
  }
  if (value.ok === true) {
    if (!hasOwn(value, "result") || !isRecord(value.result) || hasOwn(value, "error")) {
      return false;
    }
  } else if (value.ok === false) {
    if (!hasOwn(value, "error") || !isErrorObject(value.error) || hasOwn(value, "result")) {
      return false;
    }
  }
  return true;
}

/** Event。 */
export function isEvent(value: unknown): value is Event {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "v")) {
    return false;
  }
  if (!(value.v === 2)) {
    return false;
  }
  if (!hasOwn(value, "seq")) {
    return false;
  }
  if (!(isIntegerNumber(value.seq, 1, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "ts")) {
    return false;
  }
  if (!(isIntegerNumber(value.ts, 0, 4102444800))) {
    return false;
  }
  if (!hasOwn(value, "type")) {
    return false;
  }
  if (!(isEventType(value.type))) {
    return false;
  }
  if (!hasOwn(value, "data")) {
    return false;
  }
  if (!(isRecord(value.data))) {
    return false;
  }
  if (value.coalesced !== undefined && !(typeof value.coalesced === "boolean")) {
    return false;
  }
  return true;
}

/** ChecksumStatus。 */
export function isChecksumStatus(value: unknown): value is ChecksumStatus {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "algo")) {
    return false;
  }
  if (!(isChecksumAlgo(value.algo))) {
    return false;
  }
  if (!hasOwn(value, "expected")) {
    return false;
  }
  if (!((typeof value.expected === "string" && value.expected.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "actual")) {
    return false;
  }
  if (!((value.actual === null || (typeof value.actual === "string")))) {
    return false;
  }
  if (!hasOwn(value, "status")) {
    return false;
  }
  if (!(isChecksumStatusKind(value.status))) {
    return false;
  }
  if (value.reason !== undefined && !((typeof value.reason === "string" && value.reason.length >= 1))) {
    return false;
  }
  return true;
}

/** TaskDetail。 */
export function isTaskDetail(value: unknown): value is TaskDetail {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "id")) {
    return false;
  }
  if (!((typeof value.id === "string" && value.id.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "rev")) {
    return false;
  }
  if (!(isIntegerNumber(value.rev, 1, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "kind")) {
    return false;
  }
  if (!(isTaskKind(value.kind))) {
    return false;
  }
  if (!hasOwn(value, "state")) {
    return false;
  }
  if (!(isTaskState(value.state))) {
    return false;
  }
  if (!hasOwn(value, "name")) {
    return false;
  }
  if (!((typeof value.name === "string" && value.name.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "totalBytes")) {
    return false;
  }
  if (!((value.totalBytes === null || (isIntegerNumber(value.totalBytes, 0))))) {
    return false;
  }
  if (!hasOwn(value, "completedBytes")) {
    return false;
  }
  if (!(isIntegerNumber(value.completedBytes, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "speedBps")) {
    return false;
  }
  if (!(isIntegerNumber(value.speedBps, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "etaSec")) {
    return false;
  }
  if (!((value.etaSec === null || (isIntegerNumber(value.etaSec, 0))))) {
    return false;
  }
  if (!hasOwn(value, "connections")) {
    return false;
  }
  if (!(isIntegerNumber(value.connections, 0))) {
    return false;
  }
  if (!hasOwn(value, "targetRef")) {
    return false;
  }
  if (!((typeof value.targetRef === "string" && value.targetRef.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "relPath")) {
    return false;
  }
  if (!(typeof value.relPath === "string")) {
    return false;
  }
  if (!hasOwn(value, "error")) {
    return false;
  }
  if (!((value.error === null || (isErrorObject(value.error))))) {
    return false;
  }
  if (!hasOwn(value, "createdAt")) {
    return false;
  }
  if (!(isIntegerNumber(value.createdAt, 0, 4102444800))) {
    return false;
  }
  if (!hasOwn(value, "startedAt")) {
    return false;
  }
  if (!((value.startedAt === null || (isIntegerNumber(value.startedAt, 0, 4102444800))))) {
    return false;
  }
  if (!hasOwn(value, "completedAt")) {
    return false;
  }
  if (!((value.completedAt === null || (isIntegerNumber(value.completedAt, 0, 4102444800))))) {
    return false;
  }
  if (value.limitBps !== undefined && !(isIntegerNumber(value.limitBps, 0, 9007199254740991))) {
    return false;
  }
  if (value.effectiveLimitBps !== undefined && !(isIntegerNumber(value.effectiveLimitBps, 0, 9007199254740991))) {
    return false;
  }
  if (value.checksum !== undefined && !(isChecksumStatus(value.checksum))) {
    return false;
  }
  if (value.metadataState !== undefined && !(isMetadataState(value.metadataState))) {
    return false;
  }
  if (value.files !== undefined && !((Array.isArray(value.files) && value.files.every((item: unknown) => (isFileEntry(item)))))) {
    return false;
  }
  if (value.peers !== undefined && !((Array.isArray(value.peers) && value.peers.every((item: unknown) => (isPeerEntry(item)))))) {
    return false;
  }
  if (value.connectionList !== undefined && !((Array.isArray(value.connectionList) && value.connectionList.every((item: unknown) => (isConnectionEntry(item)))))) {
    return false;
  }
  if (value.segments !== undefined && !((Array.isArray(value.segments) && value.segments.every((item: unknown) => (isSegmentEntry(item)))))) {
    return false;
  }
  if (value.trackers !== undefined && !((Array.isArray(value.trackers) && value.trackers.every((item: unknown) => (isTrackerEntry(item)))))) {
    return false;
  }
  if (value.avgSpeedBps !== undefined && !(isIntegerNumber(value.avgSpeedBps, 0, 9007199254740991))) {
    return false;
  }
  if (value.elapsedSec !== undefined && !(isIntegerNumber(value.elapsedSec, 0, 9007199254740991))) {
    return false;
  }
  if (value.sourceUrls !== undefined && !((Array.isArray(value.sourceUrls) && value.sourceUrls.every((item: unknown) => ((typeof item === "string" && item.length >= 1)))))) {
    return false;
  }
  if (value.truncated !== undefined && !((Array.isArray(value.truncated) && new Set(value.truncated).size === value.truncated.length && value.truncated.every((item: unknown) => (isTaskInclude(item)))))) {
    return false;
  }
  if (value.publishRetryable !== undefined && !(typeof value.publishRetryable === "boolean")) {
    return false;
  }
  return true;
}

/** FileEntry。 */
export function isFileEntry(value: unknown): value is FileEntry {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "index")) {
    return false;
  }
  if (!(isIntegerNumber(value.index, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "path")) {
    return false;
  }
  if (!((typeof value.path === "string" && value.path.length >= 1 && /^(?!\/)(?!.*\.\.)(?!.*\\).+$/.test(value.path)))) {
    return false;
  }
  if (!hasOwn(value, "lengthBytes")) {
    return false;
  }
  if (!(isIntegerNumber(value.lengthBytes, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "completedBytes")) {
    return false;
  }
  if (!(isIntegerNumber(value.completedBytes, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "selected")) {
    return false;
  }
  if (!(typeof value.selected === "boolean")) {
    return false;
  }
  return true;
}

/** PeerEntry。 */
export function isPeerEntry(value: unknown): value is PeerEntry {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "address")) {
    return false;
  }
  if (!((typeof value.address === "string" && value.address.length >= 1))) {
    return false;
  }
  if (value.client !== undefined && !(typeof value.client === "string")) {
    return false;
  }
  if (!hasOwn(value, "downBps")) {
    return false;
  }
  if (!(isIntegerNumber(value.downBps, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "upBps")) {
    return false;
  }
  if (!(isIntegerNumber(value.upBps, 0, 9007199254740991))) {
    return false;
  }
  if (value.progressPermille !== undefined && !(isIntegerNumber(value.progressPermille, 0, 1000))) {
    return false;
  }
  if (value.flags !== undefined && !((Array.isArray(value.flags) && value.flags.every((item: unknown) => ((typeof item === "string" && item.length >= 1)))))) {
    return false;
  }
  return true;
}

/** ConnectionEntry。 */
export function isConnectionEntry(value: unknown): value is ConnectionEntry {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "id")) {
    return false;
  }
  if (!((typeof value.id === "string" && value.id.length >= 1))) {
    return false;
  }
  if (value.url !== undefined && !((typeof value.url === "string" && value.url.length >= 1))) {
    return false;
  }
  if (value.remote !== undefined && !((typeof value.remote === "string" && value.remote.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "state")) {
    return false;
  }
  if (!(isConnectionState(value.state))) {
    return false;
  }
  if (!hasOwn(value, "downBps")) {
    return false;
  }
  if (!(isIntegerNumber(value.downBps, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "upBps")) {
    return false;
  }
  if (!(isIntegerNumber(value.upBps, 0, 9007199254740991))) {
    return false;
  }
  if (value.source !== undefined && !(typeof value.source === "string")) {
    return false;
  }
  return true;
}

/** SegmentEntry。 */
export function isSegmentEntry(value: unknown): value is SegmentEntry {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "index")) {
    return false;
  }
  if (!(isIntegerNumber(value.index, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "startByte")) {
    return false;
  }
  if (!(isIntegerNumber(value.startByte, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "endByte")) {
    return false;
  }
  if (!(isIntegerNumber(value.endByte, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "completedBytes")) {
    return false;
  }
  if (!(isIntegerNumber(value.completedBytes, 0, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "state")) {
    return false;
  }
  if (!(isSegmentState(value.state))) {
    return false;
  }
  return true;
}

/** TrackerEntry。 */
export function isTrackerEntry(value: unknown): value is TrackerEntry {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "url")) {
    return false;
  }
  if (!((typeof value.url === "string" && value.url.length >= 1 && /^(?:udp|https?):\/\/[^\s]+$/.test(value.url)))) {
    return false;
  }
  if (!hasOwn(value, "state")) {
    return false;
  }
  if (!(isTrackerState(value.state))) {
    return false;
  }
  if (value.peers !== undefined && !(isIntegerNumber(value.peers, 0, 9007199254740991))) {
    return false;
  }
  if (value.seeds !== undefined && !(isIntegerNumber(value.seeds, 0, 9007199254740991))) {
    return false;
  }
  if (value.lastError !== undefined && !(typeof value.lastError === "string")) {
    return false;
  }
  return true;
}

/** TaskMutationResult。 */
export function isTaskMutationResult(value: unknown): value is TaskMutationResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "task")) {
    return false;
  }
  if (!(isTaskSummary(value.task))) {
    return false;
  }
  return true;
}

/** TaskSelectFilesParams。 */
export function isTaskSelectFilesParams(value: unknown): value is TaskSelectFilesParams {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "id")) {
    return false;
  }
  if (!((typeof value.id === "string" && value.id.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "selected")) {
    return false;
  }
  if (!((Array.isArray(value.selected) && value.selected.length >= 1 && new Set(value.selected).size === value.selected.length && value.selected.every((item: unknown) => (isIntegerNumber(item, 0, 9007199254740991)))))) {
    return false;
  }
  return true;
}

/** TaskUpdatePatch。 */
export function isTaskUpdatePatch(value: unknown): value is TaskUpdatePatch {
  if (!isRecord(value)) {
    return false;
  }
  if (Object.keys(value).length < 1) {
    return false;
  }
  if (value.limitBps !== undefined && !(isIntegerNumber(value.limitBps, 0, 9007199254740991))) {
    return false;
  }
  if (value.connections !== undefined && !(isIntegerNumber(value.connections, 1, 64))) {
    return false;
  }
  if (value.checksum !== undefined && !(isChecksumSpec(value.checksum))) {
    return false;
  }
  if (value.headersRef !== undefined && !((typeof value.headersRef === "string" && value.headersRef.length >= 1))) {
    return false;
  }
  if (value.proxyRef !== undefined && !((typeof value.proxyRef === "string" && value.proxyRef.length >= 1))) {
    return false;
  }
  if (value.sourceUrls !== undefined && !((Array.isArray(value.sourceUrls) && value.sourceUrls.length >= 1 && value.sourceUrls.every((item: unknown) => ((typeof item === "string" && item.length >= 1)))))) {
    return false;
  }
  if (value.fileName !== undefined && !((typeof value.fileName === "string" && value.fileName.length >= 1))) {
    return false;
  }
  return true;
}

/** TaskUpdateParams。 */
export function isTaskUpdateParams(value: unknown): value is TaskUpdateParams {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "id")) {
    return false;
  }
  if (!((typeof value.id === "string" && value.id.length >= 1))) {
    return false;
  }
  if (value.rev !== undefined && !(isIntegerNumber(value.rev, 1, 9007199254740991))) {
    return false;
  }
  if (!hasOwn(value, "patch")) {
    return false;
  }
  if (!(isTaskUpdatePatch(value.patch))) {
    return false;
  }
  return true;
}

/** TaskReorderParams。 */
export function isTaskReorderParams(value: unknown): value is TaskReorderParams {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "id")) {
    return false;
  }
  if (!((typeof value.id === "string" && value.id.length >= 1))) {
    return false;
  }
  if (!hasOwn(value, "toIndex")) {
    return false;
  }
  if (!(isIntegerNumber(value.toIndex, 0, 9007199254740991))) {
    return false;
  }
  return true;
}

/** TaskReorderResult。 */
export function isTaskReorderResult(value: unknown): value is TaskReorderResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "ok")) {
    return false;
  }
  if (!(typeof value.ok === "boolean")) {
    return false;
  }
  return true;
}

/** UrlProbeParams。 */
export function isUrlProbeParams(value: unknown): value is UrlProbeParams {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "url")) {
    return false;
  }
  if (!((typeof value.url === "string" && value.url.length >= 1))) {
    return false;
  }
  if (value.headersRef !== undefined && !((typeof value.headersRef === "string" && value.headersRef.length >= 1))) {
    return false;
  }
  if (value.proxyRef !== undefined && !((typeof value.proxyRef === "string" && value.proxyRef.length >= 1))) {
    return false;
  }
  return true;
}

/** ProbeResult。 */
export function isProbeResult(value: unknown): value is ProbeResult {
  if (!isRecord(value)) {
    return false;
  }
  if (!hasOwn(value, "kind")) {
    return false;
  }
  if (!(isProbeKind(value.kind))) {
    return false;
  }
  if (!hasOwn(value, "contentType")) {
    return false;
  }
  if (!((value.contentType === null || (typeof value.contentType === "string")))) {
    return false;
  }
  if (!hasOwn(value, "statusCode")) {
    return false;
  }
  if (!((value.statusCode === null || (isIntegerNumber(value.statusCode, 100, 599))))) {
    return false;
  }
  if (!hasOwn(value, "finalUrl")) {
    return false;
  }
  if (!((value.finalUrl === null || (typeof value.finalUrl === "string")))) {
    return false;
  }
  if (!hasOwn(value, "totalBytes")) {
    return false;
  }
  if (!((value.totalBytes === null || (isIntegerNumber(value.totalBytes, 0, 9007199254740991))))) {
    return false;
  }
  if (!hasOwn(value, "fileNameHint")) {
    return false;
  }
  if (!((value.fileNameHint === null || (typeof value.fileNameHint === "string")))) {
    return false;
  }
  if (!hasOwn(value, "probedAt")) {
    return false;
  }
  if (!(isIntegerNumber(value.probedAt, 0, 4102444800))) {
    return false;
  }
  return true;
}

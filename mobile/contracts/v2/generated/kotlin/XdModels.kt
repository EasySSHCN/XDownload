// GENERATED — 勿手改，源：engine-api.v2.schema.json
// 源 SHA-256: engine-api.v2.schema.json bb314b4452a1f5c6a6e4f71bf6ca2a5a461241ffe799fdd81a5066735d774eb0
// 源 SHA-256: errors.v2.json 5b87708da9a27c377e79bfa5ef59be52f7b239494b2e5ca6609805a2afecc132
// 生成器: mobile/tools/codegen/generate.mjs (v1.0.0)
// 契约版本: 2
// 可空性约定: required 字段无默认值；required + nullable 使用 T?；optional 字段统一使用 T? = null。
// 缺席 vs null: 生成类型仅表达可空性；解析层须先判断字段是否存在（present + null 才是 null；缺席按默认语义）。
package cn.xdownload.mobile.contract

// ---------- 数据模型 ----------
/** Error。 */
data class ErrorObject(
    val code: ErrorCode,
    val retryable: Boolean,
    val detail: String? = null
)

/** TaskSummary。 */
data class TaskSummary(
    val id: String,
    val rev: Long,
    val kind: TaskKind,
    val state: TaskState,
    val name: String,
    val totalBytes: Long?,
    val completedBytes: ByteCount,
    val speedBps: BytesPerSec,
    val etaSec: Long?,
    val connections: Long,
    val targetRef: String,
    val relPath: String,
    val error: ErrorObject?,
    val createdAt: EpochSec,
    val startedAt: EpochSec?,
    val completedAt: EpochSec?,
    val limitBps: BytesPerSec? = null,
    val effectiveLimitBps: BytesPerSec? = null,
    val checksum: ChecksumStatus? = null,
    val metadataState: MetadataState? = null
)

/** QueueStats。 */
data class QueueStats(
    val active: Long,
    val waiting: Long,
    val paused: Long,
    val speedBps: BytesPerSec,
    val sessionDown: ByteCount? = null,
    val sessionUp: ByteCount? = null,
    val upBps: BytesPerSec? = null
)

/** SettingsValues。 */
data class SettingsValues(
    val defaultTargetRef: String,
    val defaultRelDir: String,
    val conflict: ConflictPolicy,
    val maxConcurrent: Long,
    val connectionsPerTask: Long,
    val globalLimitBps: BytesPerSec
)

/** SettingsPatch（minProperties=1）。 */
data class SettingsPatch(
    val defaultTargetRef: String? = null,
    val defaultRelDir: String? = null,
    val conflict: ConflictPolicy? = null,
    val maxConcurrent: Long? = null,
    val connectionsPerTask: Long? = null,
    val globalLimitBps: BytesPerSec? = null
)

/** ChecksumSpec。 */
data class ChecksumSpec(
    val algo: ChecksumAlgo,
    val expected: String
)

/** TaskAddOptions。 */
data class TaskAddOptions(
    val targetRef: String? = null,
    val relDir: String? = null,
    val fileName: String? = null,
    val headersRef: String? = null,
    val proxyRef: String? = null,
    val checksum: ChecksumSpec? = null,
    val conflict: ConflictPolicy? = null,
    val startPaused: Boolean? = null,
    val connections: Long? = null,
    val limitBps: BytesPerSec? = null,
    val selectedFiles: List<Long>? = null
)

/** TaskAddParams。 */
data class TaskAddParams(
    val urls: List<TaskAddUrl>,
    val options: TaskAddOptions? = null
)

/** TaskAddParams.urls[]。 */
data class TaskAddUrl(
    val url: String,
    val kind: TaskKind? = null
)

/** TaskAddResult。 */
data class TaskAddResult(
    val tasks: List<TaskAddTaskResult>
)

/** TaskAddResult.tasks[]。 */
data class TaskAddTaskResult(
    val id: String,
    val state: TaskState,
    val name: String? = null,
    val kind: TaskKind? = null
)

/** TaskListParams。 */
data class TaskListParams(
    val filter: TaskFilter? = null,
    val sort: TaskSort? = null,
    val cursor: String? = null,
    val limit: Long? = null
)

/** TaskListParams.sort。 */
data class TaskSort(
    val key: TaskSortKey? = null,
    val desc: Boolean? = null
)

/** TaskListResult。 */
data class TaskListResult(
    val items: List<TaskSummary>,
    val total: Long,
    val rev: Long,
    val nextCursor: String? = null
)

/** TaskGetParams。 */
data class TaskGetParams(
    val id: String,
    val include: List<TaskInclude>? = null
)

/** TaskActionParams。 */
data class TaskActionParams(
    val ids: List<String>,
    val action: TaskAction,
    val deleteFiles: Boolean? = null
)

/** TaskActionItemResult。 */
data class TaskActionItemResult(
    val id: String,
    val ok: Boolean,
    val error: ErrorObject? = null
)

/** TaskActionResult。 */
data class TaskActionResult(
    val results: List<TaskActionItemResult>
)

/** SettingsGetParams。 */
data class SettingsGetParams(
    val group: SettingsGroup? = null
)

/** SettingsGetResult。 */
data class SettingsGetResult(
    val rev: Long,
    val values: SettingsValues
)

/** SettingsPatchParams。 */
data class SettingsPatchParams(
    val rev: Long,
    val patch: SettingsPatch
)

/** SettingsPatchResult。 */
data class SettingsPatchResult(
    val rev: Long,
    val values: SettingsValues
)

/** QueueStatsParams。 */
class QueueStatsParams

/** EventsResyncParams。 */
data class EventsResyncParams(
    val sinceSeq: Long? = null,
    val cursor: String? = null
)

/** EventsResyncResult。 */
data class EventsResyncResult(
    val sessionSeq: Long,
    val seq: Long,
    val tasks: List<TaskSummary>,
    val stats: QueueStats,
    val settingsRev: Long,
    val reset: Boolean
)

/** EngineStartParams。 */
data class EngineStartParams(
    val dataDir: String? = null,
    val workDir: String? = null,
    val logLevel: LogLevel? = null,
    val flags: Map<String, Any?>? = null
)

/** EngineStartResult。 */
data class EngineStartResult(
    val state: String // const: "running"
)

/** EngineInfoParams。 */
class EngineInfoParams

/** EngineInfoResult。 */
data class EngineInfoResult(
    val version: String,
    val abi: Long, // const: 1
    val caps: List<String>,
    val sessionSeq: Long,
    val contractVersion: Long, // const: 2
    val minClientVersion: Long // const: 2
)

/** EngineStopParams。 */
data class EngineStopParams(
    val flush: Boolean? = null
)

/** EngineStopResult。 */
data class EngineStopResult(
    val state: String // const: "stopped"
)

/** EngineStateEventData。 */
data class EngineStateEventData(
    val state: EngineState
)

/** TaskUpsertEventData。 */
data class TaskUpsertEventData(
    val task: TaskSummary,
    val changed: List<TaskField>
)

/** TaskRemovedEventData。 */
data class TaskRemovedEventData(
    val id: String
)

/** TaskNotifyEventData。 */
data class TaskNotifyEventData(
    val id: String,
    val kind: TaskNotifyKind,
    val code: ErrorCode? = null
)

/** SettingsChangedEventData。 */
data class SettingsChangedEventData(
    val rev: Long,
    val changed: List<SettingKey>
)

/** EngineWarningEventData。 */
data class EngineWarningEventData(
    val code: WarningCode,
    val detail: String? = null
)

/** Request。 */
data class Request(
    val v: ContractVersion,
    val method: RequestMethod,
    val params: Map<String, Any?>,
    val id: String? = null,
    val timeoutMs: Long? = null
)

/** Response。 */
data class Response(
    val v: ContractVersion,
    val ok: Boolean,
    val result: Map<String, Any?>? = null,
    val error: ErrorObject? = null
)

/** Event。 */
data class Event(
    val v: ContractVersion,
    val seq: Long,
    val ts: EpochSec,
    val type: EventType,
    val data: Map<String, Any?>,
    val coalesced: Boolean? = null
)

/** ChecksumStatus。 */
data class ChecksumStatus(
    val algo: ChecksumAlgo,
    val expected: String,
    val actual: String?,
    val status: ChecksumStatusKind,
    val reason: String? = null
)

/** TaskDetail。 */
data class TaskDetail(
    val id: String,
    val rev: Long,
    val kind: TaskKind,
    val state: TaskState,
    val name: String,
    val totalBytes: Long?,
    val completedBytes: ByteCount,
    val speedBps: BytesPerSec,
    val etaSec: Long?,
    val connections: Long,
    val targetRef: String,
    val relPath: String,
    val error: ErrorObject?,
    val createdAt: EpochSec,
    val startedAt: EpochSec?,
    val completedAt: EpochSec?,
    val limitBps: BytesPerSec? = null,
    val effectiveLimitBps: BytesPerSec? = null,
    val checksum: ChecksumStatus? = null,
    val metadataState: MetadataState? = null,
    val files: List<FileEntry>? = null,
    val peers: List<PeerEntry>? = null,
    val connectionList: List<ConnectionEntry>? = null,
    val segments: List<SegmentEntry>? = null,
    val trackers: List<TrackerEntry>? = null,
    val avgSpeedBps: BytesPerSec? = null,
    val elapsedSec: Long? = null,
    val sourceUrls: List<String>? = null,
    val truncated: List<TaskInclude>? = null,
    val publishRetryable: Boolean? = null
)

/** FileEntry。 */
data class FileEntry(
    val index: Long,
    val path: String,
    val lengthBytes: ByteCount,
    val completedBytes: ByteCount,
    val selected: Boolean
)

/** PeerEntry。 */
data class PeerEntry(
    val address: String,
    val client: String? = null,
    val downBps: BytesPerSec,
    val upBps: BytesPerSec,
    val progressPermille: Long? = null,
    val flags: List<String>? = null
)

/** ConnectionEntry。 */
data class ConnectionEntry(
    val id: String,
    val url: String? = null,
    val remote: String? = null,
    val state: ConnectionState,
    val downBps: BytesPerSec,
    val upBps: BytesPerSec,
    val source: String? = null
)

/** SegmentEntry。 */
data class SegmentEntry(
    val index: Long,
    val startByte: ByteCount,
    val endByte: ByteCount,
    val completedBytes: ByteCount,
    val state: SegmentState
)

/** TrackerEntry。 */
data class TrackerEntry(
    val url: String,
    val state: TrackerState,
    val peers: Long? = null,
    val seeds: Long? = null,
    val lastError: String? = null
)

/** TaskMutationResult。 */
data class TaskMutationResult(
    val task: TaskSummary
)

/** TaskSelectFilesParams。 */
data class TaskSelectFilesParams(
    val id: String,
    val selected: List<Long>
)

/** TaskUpdatePatch（minProperties=1）。 */
data class TaskUpdatePatch(
    val limitBps: BytesPerSec? = null,
    val connections: Long? = null,
    val checksum: ChecksumSpec? = null,
    val headersRef: String? = null,
    val proxyRef: String? = null,
    val sourceUrls: List<String>? = null,
    val fileName: String? = null
)

/** TaskUpdateParams。 */
data class TaskUpdateParams(
    val id: String,
    val rev: Long? = null,
    val patch: TaskUpdatePatch
)

/** TaskReorderParams。 */
data class TaskReorderParams(
    val id: String,
    val toIndex: Long
)

/** TaskReorderResult。 */
data class TaskReorderResult(
    val ok: Boolean
)

/** UrlProbeParams。 */
data class UrlProbeParams(
    val url: String,
    val headersRef: String? = null,
    val proxyRef: String? = null
)

/** ProbeResult。 */
data class ProbeResult(
    val kind: ProbeKind,
    val contentType: String?,
    val statusCode: Long?,
    val finalUrl: String?,
    val totalBytes: ByteCount?,
    val fileNameHint: String?,
    val probedAt: EpochSec
)

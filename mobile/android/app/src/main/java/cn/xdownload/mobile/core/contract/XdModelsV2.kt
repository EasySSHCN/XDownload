// XdModelsV2.kt — W-13 schema v2 专属模型（2026-12-21 S4 同步）
// 源：mobile/contracts/v2/engine-api.v2.schema.json（对齐 contracts/v2/generated/kotlin/XdModels.kt）。
// v1 冻结模型（XdModels.kt）不动；本文件只承载 v2 追加字段/详情块，
// 可空性约定与 v1 一致：optional 字段 T? = null；present+null 才是 null，缺席按默认语义。
package cn.xdownload.mobile.contract

/**
 * TaskSummary v2 追加可选字段（仅 v2 引擎下发；缺席=默认语义）：
 * limitBps=0 表示仅受全局；effectiveLimitBps=min(任务, 全局)（仅对 >0 一侧取小，0=不限速）；
 * checksum 缺席=无期望校验；metadataState 仅 bt/magnet。
 */
data class TaskSummaryV2Extras(
    val limitBps: BytesPerSec?,
    val effectiveLimitBps: BytesPerSec?,
    val checksum: ChecksumStatus?,
    val metadataState: String?,
)

/** ChecksumStatus：校验状态随任务摘要下发（列表/事件/详情复用）；skipped 必带 reason。 */
data class ChecksumStatus(
    val algo: ChecksumAlgo,
    val expected: String,
    val actual: String?,
    val status: ChecksumStatusKind,
    val reason: String? = null,
)

/** ConnectionEntry：HTTP/HLS 活跃连接明细（BT 走 peers，不入此表）。 */
data class ConnectionEntry(
    val id: String,
    val url: String? = null,
    val remote: String? = null,
    val state: ConnectionState,
    val downBps: BytesPerSec,
    val upBps: BytesPerSec,
    val source: String? = null,
)

/**
 * TaskDetail（task.get v2 结果）：TaskSummary 全部必填字段 + v2 追加可选字段 +
 * 详情块（仅 include 请求时返回；缺席=未请求）。
 * connectionList（活跃连接明细）与 connections（配置上限整数）并列不同义，不得混用（LEAD 裁定③）。
 */
data class TaskDetail(
    val id: String,
    val rev: Long,
    val kind: TaskKind,
    val state: TaskState,
    val name: String,
    val totalBytes: Long?,
    val completedBytes: Long,
    val speedBps: Long,
    val etaSec: Long?,
    val connections: Long,
    val targetRef: String,
    val relPath: String,
    val error: ErrorObject?,
    val createdAt: Long,
    val startedAt: Long?,
    val completedAt: Long?,
    val limitBps: Long? = null,
    val effectiveLimitBps: Long? = null,
    val checksum: ChecksumStatus? = null,
    val metadataState: String? = null,
    val files: List<FileEntryV2>? = null,
    val peers: List<PeerEntryV2>? = null,
    val connectionList: List<ConnectionEntry>? = null,
    val segments: List<SegmentEntryV2>? = null,
    val trackers: List<TrackerEntryV2>? = null,
    val avgSpeedBps: Long? = null,
    val elapsedSec: Long? = null,
    val sourceUrls: List<String>? = null,
    val truncated: List<String>? = null,
    /** S2b2 遗留项：目录发布失败且私有 staging 完整时 true（retrigger_publish 资格面）；缺席=不适用。 */
    val publishRetryable: Boolean? = null,
)

data class FileEntryV2(
    val index: Long,
    val path: String,
    val lengthBytes: Long,
    val completedBytes: Long,
    val selected: Boolean,
)

data class PeerEntryV2(
    val address: String,
    val client: String? = null,
    val downBps: Long = 0,
    val upBps: Long = 0,
    val progressPermille: Long? = null,
    val flags: List<String>? = null,
)

data class SegmentEntryV2(
    val index: Long,
    val startByte: Long,
    val endByte: Long,
    val completedBytes: Long,
    val state: String,
)

data class TrackerEntryV2(
    val url: String,
    val state: String,
    val peers: Long? = null,
    val seeds: Long? = null,
    val lastError: String? = null,
)

/** task.update（三态 patch：省略=不变 / 显式 null=清除 / 对象=设置替换；minProperties=1）。 */
data class TaskUpdatePatch(
    val limitBps: Long? = null,
    val connections: Long? = null,
    val checksum: ChecksumSpec? = null,
    val headersRef: String? = null,
    val proxyRef: String? = null,
    val sourceUrls: List<String>? = null,
    val fileName: String? = null,
)

/** url.probe 参数（只读探查；仅 http/https；headersRef/proxyRef 解析值不落日志不回显）。 */
data class UrlProbeParams(
    val url: String,
    val headersRef: String? = null,
    val proxyRef: String? = null,
)

/**
 * url.probe 结果；kind 仅作建议值（Content-Type + #EXTM3U 判定 HLS，用户可改）；
 * 无凭据回显，不含敏感请求头。
 */
data class ProbeResult(
    val kind: ProbeKind,
    val contentType: String?,
    val statusCode: Long?,
    val finalUrl: String?,
    val totalBytes: Long?,
    val fileNameHint: String?,
    val probedAt: Long,
)

/** task.selectFiles / task.update 结果：变更后的任务摘要。 */
data class TaskMutationResult(
    val task: TaskSummary,
)

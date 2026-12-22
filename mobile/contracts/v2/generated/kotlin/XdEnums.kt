// GENERATED — 勿手改，源：engine-api.v2.schema.json
// 源 SHA-256: engine-api.v2.schema.json bb314b4452a1f5c6a6e4f71bf6ca2a5a461241ffe799fdd81a5066735d774eb0
// 源 SHA-256: errors.v2.json 5b87708da9a27c377e79bfa5ef59be52f7b239494b2e5ca6609805a2afecc132
// 生成器: mobile/tools/codegen/generate.mjs (v1.0.0)
// 契约版本: 2
// 可空性约定: required 字段无默认值；required + nullable 使用 T?；optional 字段统一使用 T? = null。
// 缺席 vs null: 生成类型仅表达可空性；解析层须先判断字段是否存在（present + null 才是 null；缺席按默认语义）。
package cn.xdownload.mobile.contract

// ---------- 枚举 ----------
/** ErrorCode。defaultRetryable 取自 errors.json。 */
enum class ErrorCode(val wire: String, val defaultRetryable: Boolean) {
    E_STATE("E_STATE", false),
    E_NOT_FOUND("E_NOT_FOUND", false),
    E_INVALID("E_INVALID", false),
    E_STORAGE_PERMISSION("E_STORAGE_PERMISSION", false),
    E_STORAGE_CAPABILITY("E_STORAGE_CAPABILITY", false),
    E_STORAGE_COMMIT("E_STORAGE_COMMIT", true),
    E_STORAGE_EXPORT("E_STORAGE_EXPORT", true),
    E_DISK_FULL("E_DISK_FULL", false),
    E_NETWORK("E_NETWORK", true),
    E_LIMIT("E_LIMIT", false),
    E_CANCELLED("E_CANCELLED", false),
    E_UNSUPPORTED("E_UNSUPPORTED", false),
    E_CONFLICT("E_CONFLICT", true),
    E_INTERNAL("E_INTERNAL", true),
    E_PAYLOAD_TOO_LARGE("E_PAYLOAD_TOO_LARGE", false),
    E_BAD_RESPONSE("E_BAD_RESPONSE", false),
    E_TIMEOUT("E_TIMEOUT", true),
    E_VERSION("E_VERSION", false),
    E_CHECKSUM_MISMATCH("E_CHECKSUM_MISMATCH", false),
    E_PROBE_FAILED("E_PROBE_FAILED", true),
    ;

    companion object {
        fun fromWire(value: String): ErrorCode? = values().firstOrNull { it.wire == value }
    }
}

/** EngineState。 */
enum class EngineState(val wire: String) {
    STARTING("starting"),
    RUNNING("running"),
    DEGRADED("degraded"),
    STOPPING("stopping"),
    STOPPED("stopped"),
    ;

    companion object {
        fun fromWire(value: String): EngineState? = values().firstOrNull { it.wire == value }
    }
}

/** TaskKind。 */
enum class TaskKind(val wire: String) {
    HTTP("http"),
    FTP("ftp"),
    HLS("hls"),
    BT("bt"),
    MAGNET("magnet"),
    ;

    companion object {
        fun fromWire(value: String): TaskKind? = values().firstOrNull { it.wire == value }
    }
}

/** TaskState。 */
enum class TaskState(val wire: String) {
    WAITING("waiting"),
    CONNECTING("connecting"),
    DOWNLOADING("downloading"),
    PAUSED("paused"),
    VERIFYING("verifying"),
    COMPLETED("completed"),
    FAILED("failed"),
    ;

    companion object {
        fun fromWire(value: String): TaskState? = values().firstOrNull { it.wire == value }
    }
}

/** ConflictPolicy。 */
enum class ConflictPolicy(val wire: String) {
    ASK("ask"),
    OVERWRITE("overwrite"),
    RENAME("rename"),
    SKIP("skip"),
    ;

    companion object {
        fun fromWire(value: String): ConflictPolicy? = values().firstOrNull { it.wire == value }
    }
}

/** TaskField。 */
enum class TaskField(val wire: String) {
    ID("id"),
    REV("rev"),
    KIND("kind"),
    STATE("state"),
    NAME("name"),
    TOTAL_BYTES("totalBytes"),
    COMPLETED_BYTES("completedBytes"),
    SPEED_BPS("speedBps"),
    ETA_SEC("etaSec"),
    CONNECTIONS("connections"),
    TARGET_REF("targetRef"),
    REL_PATH("relPath"),
    ERROR("error"),
    CREATED_AT("createdAt"),
    STARTED_AT("startedAt"),
    COMPLETED_AT("completedAt"),
    LIMIT_BPS("limitBps"),
    EFFECTIVE_LIMIT_BPS("effectiveLimitBps"),
    CHECKSUM("checksum"),
    METADATA_STATE("metadataState"),
    ;

    companion object {
        fun fromWire(value: String): TaskField? = values().firstOrNull { it.wire == value }
    }
}

/** SettingKey。 */
enum class SettingKey(val wire: String) {
    DEFAULT_TARGET_REF("defaultTargetRef"),
    DEFAULT_REL_DIR("defaultRelDir"),
    CONFLICT("conflict"),
    MAX_CONCURRENT("maxConcurrent"),
    CONNECTIONS_PER_TASK("connectionsPerTask"),
    GLOBAL_LIMIT_BPS("globalLimitBps"),
    ;

    companion object {
        fun fromWire(value: String): SettingKey? = values().firstOrNull { it.wire == value }
    }
}

/** TaskListParams.filter。 */
enum class TaskFilter(val wire: String) {
    ALL("all"),
    ACTIVE("active"),
    WAITING("waiting"),
    PAUSED("paused"),
    COMPLETED("completed"),
    FAILED("failed"),
    ;

    companion object {
        fun fromWire(value: String): TaskFilter? = values().firstOrNull { it.wire == value }
    }
}

/** TaskListParams.sort.key。 */
enum class TaskSortKey(val wire: String) {
    CREATED_AT("createdAt"),
    NAME("name"),
    STATE("state"),
    COMPLETED_BYTES("completedBytes"),
    SPEED_BPS("speedBps"),
    ;

    companion object {
        fun fromWire(value: String): TaskSortKey? = values().firstOrNull { it.wire == value }
    }
}

/** TaskActionParams.action。 */
enum class TaskAction(val wire: String) {
    PAUSE("pause"),
    RESUME("resume"),
    REMOVE("remove"),
    RETRY("retry"),
    RETRIGGER_PUBLISH("retrigger_publish"),
    ;

    companion object {
        fun fromWire(value: String): TaskAction? = values().firstOrNull { it.wire == value }
    }
}

/** EngineStartParams.logLevel。 */
enum class LogLevel(val wire: String) {
    DEBUG("debug"),
    INFO("info"),
    WARN("warn"),
    ERROR("error"),
    ;

    companion object {
        fun fromWire(value: String): LogLevel? = values().firstOrNull { it.wire == value }
    }
}

/** TaskNotifyEventData.kind。 */
enum class TaskNotifyKind(val wire: String) {
    COMPLETED("completed"),
    FAILED("failed"),
    ATTENTION("attention"),
    ;

    companion object {
        fun fromWire(value: String): TaskNotifyKind? = values().firstOrNull { it.wire == value }
    }
}

/** Request.method。 */
enum class RequestMethod(val wire: String) {
    ENGINE_START("engine.start"),
    ENGINE_INFO("engine.info"),
    ENGINE_STOP("engine.stop"),
    TASK_ADD("task.add"),
    TASK_LIST("task.list"),
    TASK_GET("task.get"),
    TASK_ACTION("task.action"),
    TASK_SELECT_FILES("task.selectFiles"),
    TASK_UPDATE("task.update"),
    TASK_REORDER("task.reorder"),
    SETTINGS_GET("settings.get"),
    SETTINGS_PATCH("settings.patch"),
    QUEUE_STATS("queue.stats"),
    EVENTS_RESYNC("events.resync"),
    URL_PROBE("url.probe"),
    ;

    companion object {
        fun fromWire(value: String): RequestMethod? = values().firstOrNull { it.wire == value }
    }
}

/** Event.type。 */
enum class EventType(val wire: String) {
    ENGINE_STATE("engine.state"),
    QUEUE_STATS("queue.stats"),
    TASK_UPSERT("task.upsert"),
    TASK_REMOVED("task.removed"),
    TASK_NOTIFY("task.notify"),
    SETTINGS_CHANGED("settings.changed"),
    ENGINE_WARNING("engine.warning"),
    ;

    companion object {
        fun fromWire(value: String): EventType? = values().firstOrNull { it.wire == value }
    }
}

/** ChecksumAlgo。 */
enum class ChecksumAlgo(val wire: String) {
    MD5("md5"),
    SHA1("sha1"),
    SHA256("sha256"),
    SHA512("sha512"),
    ;

    companion object {
        fun fromWire(value: String): ChecksumAlgo? = values().firstOrNull { it.wire == value }
    }
}

/** ChecksumStatusKind。 */
enum class ChecksumStatusKind(val wire: String) {
    PENDING("pending"),
    VERIFYING("verifying"),
    VERIFIED("verified"),
    MISMATCH("mismatch"),
    SKIPPED("skipped"),
    ;

    companion object {
        fun fromWire(value: String): ChecksumStatusKind? = values().firstOrNull { it.wire == value }
    }
}

/** MetadataState。 */
enum class MetadataState(val wire: String) {
    FETCHING("fetching"),
    READY("ready"),
    FAILED("failed"),
    ;

    companion object {
        fun fromWire(value: String): MetadataState? = values().firstOrNull { it.wire == value }
    }
}

/** ConnectionState。 */
enum class ConnectionState(val wire: String) {
    CONNECTING("connecting"),
    ACTIVE("active"),
    IDLE("idle"),
    ERROR("error"),
    ;

    companion object {
        fun fromWire(value: String): ConnectionState? = values().firstOrNull { it.wire == value }
    }
}

/** SegmentState。 */
enum class SegmentState(val wire: String) {
    PENDING("pending"),
    ACTIVE("active"),
    DONE("done"),
    ;

    companion object {
        fun fromWire(value: String): SegmentState? = values().firstOrNull { it.wire == value }
    }
}

/** TrackerState。 */
enum class TrackerState(val wire: String) {
    IDLE("idle"),
    WORKING("working"),
    ERROR("error"),
    DISABLED("disabled"),
    ;

    companion object {
        fun fromWire(value: String): TrackerState? = values().firstOrNull { it.wire == value }
    }
}

/** ProbeKind。 */
enum class ProbeKind(val wire: String) {
    HTTP("http"),
    HLS("hls"),
    UNKNOWN("unknown"),
    ;

    companion object {
        fun fromWire(value: String): ProbeKind? = values().firstOrNull { it.wire == value }
    }
}

/** SettingsGroup。 */
enum class SettingsGroup(val wire: String) {
    ALL("all"),
    ;

    companion object {
        fun fromWire(value: String): SettingsGroup? = values().firstOrNull { it.wire == value }
    }
}

/** TaskInclude。 */
enum class TaskInclude(val wire: String) {
    FILES("files"),
    PEERS("peers"),
    CONNECTIONS("connections"),
    SEGMENTS("segments"),
    TRACKERS("trackers"),
    ;

    companion object {
        fun fromWire(value: String): TaskInclude? = values().firstOrNull { it.wire == value }
    }
}

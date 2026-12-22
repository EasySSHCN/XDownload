// GENERATED — 勿手改，源：engine-api.v2.schema.json
// 源 SHA-256: engine-api.v2.schema.json 452fa8b12cb579efda4eab07eaeb9f6ed75faf3c73b8a6ce8b55eb113eface3e
// 源 SHA-256: errors.v2.json 5b87708da9a27c377e79bfa5ef59be52f7b239494b2e5ca6609805a2afecc132
// 生成器: mobile/tools/codegen/generate.mjs (v1.0.0)
// 契约版本: 2
// 可空性约定: required 字段无默认值；required + nullable 使用 T?；optional 字段统一使用 T? = null。
// 缺席 vs null: 生成类型仅表达可空性；解析层须先判断字段是否存在（present + null 才是 null；缺席按默认语义）。
package cn.xdownload.mobile.contract

// ---------- 契约常量 ----------
const val XD_CONTRACT_VERSION: Long = 2L

object XdMethods {
    const val ENGINE_START: String = "engine.start"
    const val ENGINE_INFO: String = "engine.info"
    const val ENGINE_STOP: String = "engine.stop"
    const val TASK_ADD: String = "task.add"
    const val TASK_LIST: String = "task.list"
    const val TASK_GET: String = "task.get"
    const val TASK_ACTION: String = "task.action"
    const val TASK_SELECT_FILES: String = "task.selectFiles"
    const val TASK_UPDATE: String = "task.update"
    const val TASK_REORDER: String = "task.reorder"
    const val SETTINGS_GET: String = "settings.get"
    const val SETTINGS_PATCH: String = "settings.patch"
    const val QUEUE_STATS: String = "queue.stats"
    const val EVENTS_RESYNC: String = "events.resync"
    const val URL_PROBE: String = "url.probe"

    val all: List<String> = listOf(ENGINE_START, ENGINE_INFO, ENGINE_STOP, TASK_ADD, TASK_LIST, TASK_GET, TASK_ACTION, TASK_SELECT_FILES, TASK_UPDATE, TASK_REORDER, SETTINGS_GET, SETTINGS_PATCH, QUEUE_STATS, EVENTS_RESYNC, URL_PROBE)
}

object XdEvents {
    const val ENGINE_STATE: String = "engine.state"
    const val QUEUE_STATS: String = "queue.stats"
    const val TASK_UPSERT: String = "task.upsert"
    const val TASK_REMOVED: String = "task.removed"
    const val TASK_NOTIFY: String = "task.notify"
    const val SETTINGS_CHANGED: String = "settings.changed"
    const val ENGINE_WARNING: String = "engine.warning"

    val all: List<String> = listOf(ENGINE_STATE, QUEUE_STATS, TASK_UPSERT, TASK_REMOVED, TASK_NOTIFY, SETTINGS_CHANGED, ENGINE_WARNING)
}

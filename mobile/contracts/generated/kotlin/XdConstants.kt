// GENERATED — 勿手改，源：engine-api.schema.json
// 源 SHA-256: engine-api.schema.json 5415f0070b43b214ce325ba52bd9491942acad6d8c3a06e64cd9cb60e3721144
// 源 SHA-256: errors.json 1acfef51b45ca4b688d0b46916c7932f5094cd2bd4e0772c1d921562595a0a68
// 生成器: mobile/tools/codegen/generate.mjs (v1.0.0)
// 契约版本: 1
// 可空性约定: required 字段无默认值；required + nullable 使用 T?；optional 字段统一使用 T? = null。
// 缺席 vs null: 生成类型仅表达可空性；解析层须先判断字段是否存在（present + null 才是 null；缺席按默认语义）。
package cn.xdownload.mobile.contract

// ---------- 契约常量 ----------
const val XD_CONTRACT_VERSION: Long = 1L

object XdMethods {
    const val ENGINE_START: String = "engine.start"
    const val ENGINE_INFO: String = "engine.info"
    const val ENGINE_STOP: String = "engine.stop"
    const val TASK_ADD: String = "task.add"
    const val TASK_LIST: String = "task.list"
    const val TASK_GET: String = "task.get"
    const val TASK_ACTION: String = "task.action"
    const val SETTINGS_GET: String = "settings.get"
    const val SETTINGS_PATCH: String = "settings.patch"
    const val QUEUE_STATS: String = "queue.stats"
    const val EVENTS_RESYNC: String = "events.resync"

    val all: List<String> = listOf(ENGINE_START, ENGINE_INFO, ENGINE_STOP, TASK_ADD, TASK_LIST, TASK_GET, TASK_ACTION, SETTINGS_GET, SETTINGS_PATCH, QUEUE_STATS, EVENTS_RESYNC)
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

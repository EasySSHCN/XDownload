// GENERATED — 勿手改，源：engine-api.v2.schema.json
// 源 SHA-256: engine-api.v2.schema.json 452fa8b12cb579efda4eab07eaeb9f6ed75faf3c73b8a6ce8b55eb113eface3e
// 源 SHA-256: errors.v2.json 5b87708da9a27c377e79bfa5ef59be52f7b239494b2e5ca6609805a2afecc132
// 生成器: mobile/tools/codegen/generate.mjs (v1.0.0)
// 契约版本: 2
// 可空性约定: required 字段无默认值；required + nullable 使用 T?；optional 字段统一使用 T? = null。
// 缺席 vs null: 生成类型仅表达可空性；解析层须先判断字段是否存在（present + null 才是 null；缺席按默认语义）。
package cn.xdownload.mobile.contract

// ---------- 类型别名 ----------
/** ContractVersion 的常量类型（const = 2）。 */
typealias ContractVersion = Long

/** EpochSec 的整数别名（最小 0，最大 4102444800）。 */
typealias EpochSec = Long

/** ByteCount 的整数别名（最小 0，最大 9007199254740991）。 */
typealias ByteCount = Long

/** BytesPerSec 的整数别名（最小 0，最大 9007199254740991）。 */
typealias BytesPerSec = Long

/** WarningCode 的字符串别名（pattern ^W_[A-Z][A-Z0-9_]*$）。 */
typealias WarningCode = String

/** QueueStatsResult 的别名（指向 QueueStats）。 */
typealias QueueStatsResult = QueueStats

/** TaskSelectFilesResult 的别名（指向 TaskMutationResult）。 */
typealias TaskSelectFilesResult = TaskMutationResult

/** TaskUpdateResult 的别名（指向 TaskMutationResult）。 */
typealias TaskUpdateResult = TaskMutationResult

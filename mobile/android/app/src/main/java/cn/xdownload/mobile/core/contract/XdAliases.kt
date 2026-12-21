// GENERATED — 勿手改，源：engine-api.schema.json
// 源 SHA-256: engine-api.schema.json 5415f0070b43b214ce325ba52bd9491942acad6d8c3a06e64cd9cb60e3721144
// 源 SHA-256: errors.json 1acfef51b45ca4b688d0b46916c7932f5094cd2bd4e0772c1d921562595a0a68
// 生成器: mobile/tools/codegen/generate.mjs (v1.0.0)
// 契约版本: 1
// 可空性约定: required 字段无默认值；required + nullable 使用 T?；optional 字段统一使用 T? = null。
// 缺席 vs null: 生成类型仅表达可空性；解析层须先判断字段是否存在（present + null 才是 null；缺席按默认语义）。
package cn.xdownload.mobile.contract

// ---------- 类型别名 ----------
/** ContractVersion 的常量类型（const = 1）。 */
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

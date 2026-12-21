# core/contract（契约生成物拷贝，勿手改）

- 来源：`XDownload/mobile/contracts/generated/kotlin/`（由 `mobile/tools/codegen/generate.mjs` 依据 `engine-api.schema.json` 与 `errors.json` 生成，契约版本 v1，W-05 冻结）。
- 本目录 4 个文件是**逐字节拷贝**（SHA-256 与真源一致，见 `mobile/docs/p1/w09-increment1.md`）：
  - `XdConstants.kt`、`XdAliases.kt`、`XdEnums.kt`、`XdModels.kt`
- 包名保持 `cn.xdownload.mobile.contract`（生成器固定输出，目录名与包名不同不影响 Kotlin 编译）。
- **请勿手改**：修改 schema → 在仓库根执行 `node mobile/tools/codegen/generate.mjs` 重生成 → 重新拷贝到本目录；
  `node mobile/tools/codegen/generate.mjs --check` 校验生成物不陈旧。
- 更新时机：契约升级（v2）或 W-05 解冻后；本增量未改任何契约真源文件。

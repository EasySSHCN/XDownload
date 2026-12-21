# P2-5 设计 Token / 四语言词条源与校验（2026-12-20，非真机）

> 角色：p2-tokens-locales（执行子代理）。范围：`mobile/design/**`、`mobile/tools/{i18n-lint.mjs,design-tokens-check.mjs,lib/strict-json.mjs}`、`mobile/docs/p2/**`、`mobile/tools/ci/run-mobile-ci.ps1`。
> 依据：`XDownload/AGENTS.md`、`docs/手机端重构-P2-P6执行计划.md`（P2-4/P2-5）、主方案 §10.1/§11.1、`mobile/docs/p2/{p2-android-alpha-inc1,p2-android-close-inc1,p2-ci}.md`。
> 本轮未开真机/模拟器、未执行 adb/hdc、未启动 Gradle/Go 构建、未提交 git；契约 v1/v2、生成物、Android 源、既有脚本保持原字节。

## 1. 盘点（开工前实测）

- Android 词条：`res/values{,-zh-rTW,-en,-ko}/strings.xml` 各 **233 键**（每语言键集全等；14 键含 `%1$s`/`%2$s`/`%1$d` 占位符；无重复键）。`check-i18n.ps1` 覆盖面 = 四语言 key 集、占位符签名、空值（`I18N result=OK keys=233 locales=4`）；重复键、编码、长度、与设计源对照未覆盖。
- Compose 主题：`core/design/XdTheme.kt` 手写常量——`XdPalette` 26 色、Light/Dark 语义色各 16、`XdSpacing` 6 档（4/8/12/16/24/32dp）、`XdRadius` 4 项（8/12/16/pill=50）、`XdShapes` 5 档（extraSmall 8…extraLarge 24）、触控下限 48dp、`XdTypography` 10 样式（12–22sp，SemiBold/Medium/Normal）、`XdNumericTextStyle`=`tnum`；`colors.xml`/`values-night/colors.xml` 启动背景 `#F6F7F9`/`#0F1115`。此前无 `tokens.json`。
- codegen：`generate.mjs --check` 仅覆盖契约生成物（v1 9 文件 / v2 9 文件，均 PASS）；未覆盖 tokens/locales。
- CI：原 16 步（`p2-ci.md`）；并行 P4 CI 工作新增 `p4-adapter-cases` 后当前 21 步，本轮追加 4 步在末尾。

## 2. 新增源文件（P2 侧真源；`mobile/design/`，未触碰 `mobile/contracts/`）

| 文件 | 内容 |
|---|---|
| `mobile/design/tokens.json` | `schemaVersion=1`；`color.palette` 26（键名同 `XdPalette`，`#AARRGGBB`）、`color.light/dark` 语义色 16、`spacing` 6、`radius` 4、`shapes` 5、`touchTarget.minDp=48`、`typography.styles` 10 + `minFontSizeSp=12` + `numericFeature=tnum` |
| `mobile/design/locales/{zh-CN,zh-TW,en,ko}.json` | 各 `schemaVersion=1, locale, androidResourceDir, source, messages{233 键}`；值 = Android 运行时解码后的展示文本（XML 实体 + `\"` 等反转义）；占位符沿用 `%(n$)?[sd]` |
| `mobile/tools/lib/strict-json.mjs` | 严格 UTF-8（剔除 BOM/非法字节）与递归下降 JSON 解析（报告重复键路径）；两校验器共用 |

- 目录映射：`zh-CN→values`、`zh-TW→values-zh-rTW`、`en→values-en`、`ko→values-ko`。
- 源/派生关系：`mobile/design/tokens.json` 与 `mobile/design/locales/` 为 P2 设计源；当前 Android `strings.xml` 与 `XdTheme.kt` 是**已冻结的手写落点**，由检查器做零差异对照；`i18n-lint.mjs --export-from-android` 可从现有 Android 资源重建源（本轮据此初始化，之后以源为准）。S4 再接入生成器写入 Android 资源/主题，避免本轮改冻结源。
- 与计划路径的差异：P2-5 文字提 `mobile/contracts/tokens.json`、`locales/`；按本轮冻结要求（不动 `mobile/contracts` 及其 v1/v2 生成物）落在 `mobile/design/`，由本文件与 CI 固定口径。

## 3. 检查器

### 3.1 `mobile/tools/i18n-lint.mjs`
- 规则：四语言 key 集全等（`missing_key`/`extra_key`）；占位符签名一致；位置参数从 1 连续、索引-类型冲突、位置/非位置混用、裸 `%`；空值/纯空白；值长度 >240 字符；27 个按钮/标签键 >16 字符（en 实测 16 上限起步）；重复键（源 JSON 与 Android XML）；UTF-8 非法/BOM/U+FFFD/控制字符；键名 `[A-Za-z][A-Za-z0-9_]*`；与 Android XML 逐键逐值一致（含 XML 重复键与编码）。
- 选项：`--design-dir`、`--res-dir`、`--json-out <file>`、`--export-from-android`、`--self-test`。退出码：0 通过 / 1 失败 / 2 参数错。
- 自测 13 项：合法、缺键、占位符不一致、空值、重复键、非法 UTF-8、U+FFFD、超长值、标签超长、Android 值漂移、Android 重复键、畸形占位符、位置/非位置混用。

### 3.2 `mobile/tools/design-tokens-check.mjs`
- 规则：解析 `XdTheme.kt`（palette、Light/Dark 语义映射、Spacing、Radius、Shapes、MinTouchTarget、Typography、tnum）与两份 `colors.xml`，与 `tokens.json` 逐项比对；校验 `#AARRGGBB` 格式、重复键、BOM。
- 选项：`--tokens`、`--theme`、`--res-dir`、`--json-out`、`--self-test`。自测 11 项（合法、调色板/语义色/间距/圆角/形状/字号/触控/启动背景/重复键/多余 token）。
- `codegen --check` 扩展取舍：`generate.mjs` 保持原样，由独立校验器覆盖 tokens/locales；理由 = 契约生成器绑定 schema 生成路径与 `files=9` 语义，混入设计源会扩大冻结面；CI 同时跑 `codegen-check` 与两校验器，陈旧即红。

## 4. CI 变更与实测

- `mobile/tools/ci/run-mobile-ci.ps1`：原 16 步顺序保留；并行 P4 步骤 `p4-adapter-cases` 保留；在 `ota-trust-gate` 后追加 `i18n-lint`、`tokens-check`、`i18n-lint-selftest`、`tokens-check-selftest`（当前共 21 步；PS 5.1 解析 0 错误、纯 ASCII、无 BOM 需求）。`-SkipGo`/`-Fast` 仍跳过 Go 与 `cha-*` 自测，新增 4 步不跳过。
- 并发前置：运行前扫描 `java/javaw/gradle/kotlinc/go/compile/link/node` 且命令行含 `XDownload` 或 `mobile/tools` 的进程 = **0**；`BASELINE fixture-server pids` 空。
- 命令（仓库根 `XDownload/`，`-SkipGo` 以遵守本轮不启动 Go/Android 构建）：
  `powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File mobile/tools/ci/run-mobile-ci.ps1 -SkipGo -OutDir build/ci/20261220-223730-p2tokens`
- 结果：exit 0；`RESULT: PASS run=18 pass=18 fail=0 skip=3 notrun=0 elapsed=67s`；归档 `build/ci/20261220-223730-p2tokens/`（`ci.log`、`summary.json`、各步 out/err、`mock-runner.json`、`i18n-lint-report.json`、`tokens-check-report.json`）。skip 3 = `real-adapter-selftest`、`real-adapter-cases`、`p4-adapter-cases`（`-SkipGo`）。
- 单跑结果（均 exit 0）：
  - `node mobile/tools/i18n-lint.mjs` → `I18N-LINT PASS locales=4 keys=233 placeholderKeys=14 labelKeys=27 androidParity=OK(4/4) maxLength=220`
  - `node mobile/tools/design-tokens-check.mjs` → `TOKENS-CHECK PASS palette=26 light=16 dark=16 spacing=6 radius=4 shapes=5 typography=10 windowBackground=OK`
  - `node mobile/tools/i18n-lint.mjs --self-test` → `I18N-LINT-SELFTEST PASS checks=13 failures=0 total=13`
  - `node mobile/tools/design-tokens-check.mjs --self-test` → `TOKENS-SELFTEST PASS checks=11 failures=0 total=11`
  - `powershell ... mobile/android/scripts/check-i18n.ps1` → `I18N result=OK keys=233 locales=4`（既有脚本原样保留）
  - `node mobile/tools/codegen/generate.mjs --check` → `CODEGEN-CHECK PASS files=9 out=mobile/contracts/generated`；`--contract v2 --check` → `CODEGEN-CHECK PASS files=9 out=mobile/contracts/v2/generated`
- 差异说明：四语言源与 Android `strings.xml` 逐键逐值一致（4/4，零差异）；Android 资源字节未改。未跑默认含 Go 的全量 CI（会触发 `go build`），本轮以 `-SkipGo` 覆盖全部主机 Node/PS 校验；后续无冲突窗口可直接跑默认全量。

## 5. 未纳入 / 受限项

- 未生成 Android 资源：`strings.xml`、`XdColors.kt`、`XdTokens.ets` 仍为手写落点，仅做零差异门禁；生成器写入 Android 需 S4 解冻与 Gradle 串行验证。
- 占位符语法沿用 Android printf；主方案 §11.1 的 `{name}` 统一语法与复数 `plurals` 未迁移（迁移会改 Android 源语义与运行时格式化，留 S4）。
- 长度规则为起步阈值（全局 240、27 个标签键 16）；主方案“en 标题 ≤32/按钮 ≤16”的逐类预算需结合截图矩阵实测后收紧；长文案 WARN 未单列。
- tokens 未覆盖动效（200–300ms）与图标资源；对比度自动核验未纳入本检查器（后续 a11y 脚本）。
- `check-i18n.ps1` 原样保留，其规则集小于 `i18n-lint.mjs`；两者在 CI 并行执行，以新检查器补齐维度。

## 6. 下一增量建议

1. S4 增加 `tokens → XdColors.kt` 与 `locales → strings.xml/string.json` 生成器，CI 以 `--check` 验零差异后再替换手写落点。
2. 将 `errors.json` 四语言键与 `locales` 源对齐检查（`err.*` 前缀），补错误码文案覆盖面。
3. 结合 200% 字号与 4×2×3 截图矩阵，收紧标题/按钮/单行标签长度预算并加入 `-Warn` 级别报告。
4. CI 默认全量（含 Go adapter）在下一可用窗口复跑并归档日志；把 `--json-out` 报告纳入 `OutDir/summary.json` 汇总。

# 复审前短窗脚本修复 2（pre-review-fix2）

- 日期：2026-12-20
- 角色：`pre-review-fix2` 短任务子代理
- 范围：仅修改 `mobile/android/scripts/cha-pre-review-test.ps1` 与 `mobile/docs/p1/pre-review-window-execution.md`，新增本文件；APK、探针、其它脚本、既有 fixture 零改动；未开真机、未执行 adb 设备命令。
- 本窗证据：`mobile/docs/p1/evidence/cha-pre-review-20261220-1608/`（`result.json`、`run.log`、`dump-settings-download-0.xml`、`e04ui-probe-e04ui_segment.log`、`p1-chain-readd.log`、`fixture.log`、`tasks-readd.json`、`legacy-probe.log`）。

## 1. 根因（旧脚本 SHA `E7401B38…`）

### A 段：A1 初始选中态检查依赖 checkable/checked

1. 旧脚本第 981–1024 行 `Get-UiOptionState` 只把 `checkable=true` 的节点当作选中态来源；找不到就返回 `Checked='unknown'`。
2. 旧脚本第 1925–1929 行 A1 把 `Checked` 当硬门槛：要求「应用私有」`true`、「公共下载目录」`false`，否则抛 `ui_initial_selection_mismatch_private=unknown_public=unknown`。
3. 本窗 dump（`dump-settings-download-0.xml`）：两个选项 TextView 存在且文本 bounds 有效（应用私有 `[192,605][384,662]`、公共目录 `[192,720][1056,849]`），点击行 `clickable=true`；华为 uiautomator 的 Compose 节点 `RadioButton` 与行均为 `checkable=false checked=false`，故 `Checked=unknown`，脚本在 A1 直接 FAIL、未执行点击，A2 从未执行。
4. 同源问题：旧脚本第 1977、2052 行用 `Wait-UiOptionChecked` 等待「询问」chip 选中，同样依赖 checkable，属于同一类缺陷；本轮一并移除该依赖。
5. 基线探针（`e04ui-probe-e04ui_segment.log`）实际读到 `default_target_ref=private`，说明初始选中态可判，只是旧脚本用错了数据源。

### reAdd：URL 未加引号，设备 sh 在 `&` 截断

1. 旧脚本第 2279 行：`Invoke-Adb @('shell','am','start',...,'--es','xdP1Url',$ReAddUrl)`，URL 未做设备 shell 引用；adb shell 把参数拼成命令交给设备 sh，`&` 被当作后台分隔符，`am` 仅收到 `...p1-chain.bin?size=6291456`，`seed=7&throttleBps=524288` 丢失。
2. 证据链：`tasks-readd.json` 中 uris 仅为 `...p1-chain.bin?size=6291456`、etag `"xd-v1-6291456-seed0"`；`fixture.log` 只有一次无限速 GET（`etag="xd-v1-6291456-seed0" rate=-`）；`p1-chain-readd.log` 显示 `completed 6291456` 在 257ms 内完成，harness 等不到 `downloading` 且有字节的暂停点，25s 后 `FAIL ... reason=no_downloading_with_bytes`，脚本判 `readd_chain_invalid_fail_phase_present`。
3. 排除项：`legacy-probe.log` 与 `run.log` 显示 `legacyScrub`、`legacyBackupClean`、`legacyRowPreserved`、`legacyResumeEState` 均已 PASS；问题不在 B 的 legacy 判据或 harness 链路逻辑，而在传入 URL 被 sh 截断。A2 未执行的原因是 A1 先抛，非 A2 判据本身。

## 2. 改动摘要（新脚本 163,083 bytes / 2,590 行 / SHA-256 `3A5A5A523E312E8A2807837CA8C16238C28512E7D24BE971D4EFA7424C51FE31`）

### 统一设备 shell 参数引用

- 第 445 行新增 `Quote-DeviceShellArg`：POSIX 单引号包裹，内部单引号按 `'\''` 转义；空值返回 `''`。
- 以下 `adb shell am start` 的 `--es` 值统一引用：
  - 第 1235 行 `xdE04ProbeTag`；
  - 1258 行 `xdLegacyResume`；
  - 1263 与 1280 行 `xdUiPrefillUrl`（冲突 URL）；
  - 第 2445 行 `xdP1Url`（reAdd URL，`size=6291456&seed=7&throttleBps=524288`）。

### A1：去掉 checkable 门槛，改为文本中心点击 + 探针回读硬判据

- 第 988 行 `Get-UiOptionState`：点击坐标改用「选项文本节点」bounds 中心（`TapSource=text_center`，无文本 bounds 时才退到可点击祖先）；`Checked` 仅作为辅助信息返回，允许 `unknown`。
- 第 1043 行新增 `Get-UiOptionClickDecision`：只校验节点存在、文本 bounds 有效、中心点在 bounds 内且坐标为正；不再检查 `checkable/checked`。
- 第 1072 行新增 `Get-UiTargetSwitchResult`：从 `xdE04UiProbe` 的 `settings.get` 快照读取 `default_target_ref` 并与期望值比较，作为硬判据。
- 第 1139 行新增 `Wait-E04ProbeTargetRef`：点击后轮询探针（每次独立 tag，只认本次新写入的 settings 行），直到回读值等于期望或超时。
- 第 2064–2114 行 A1 流程：
  - 初始态以基线探针 `default_target_ref=private` 为准（上方已有校验），dump 的 checked 仅记录进 `UI_DEFAULT_TARGET_INITIAL ..._checked_aux=...`，不因 `unknown` 判 FAIL；
  - 公共目录：点文本中心 → 等 `default_target_ref=mediastore:downloads`；未变/不符即 FAIL；
  - 切回私有：点文本中心 → 等 `default_target_ref=private`；未变/不符即 FAIL；
  - 判据字段 `settingsTargetUiPublic` / `settingsTargetUiPrivate` 名称保持不变，理由文本改为记录探针实际回读值与 UI 辅助 checked。

### A2：移除 chip 对 checkable 的依赖，按实际 dump 文本结构定位

- 移除 `Wait-UiOptionChecked`；「询问」chip 改为按文本节点中心点击（第 2118–2129、2195–2206 行），选中结果由后续真实点击「添加任务」后出现冲突对话框验证，dump 的 checked 仅记录为 `uiCheckedAux`。
- 第 1122 行新增 `Wait-UiDumpContainsAll`：sheet 打开改为等待 dump 同时包含「添加任务」按钮文本与预填 URL 文件名，避免底部 FAB 的 content-desc「新建下载」造成误判。
- 冲突对话框校验改为：标题、消息，以及「重命名 / 覆盖 / 跳过 / 取消」四类文本节点均须在弹窗 dump 中出现且 bounds 不在弹窗出现前记录的 sheet 控件 bounds 集合内（第 2135–2160 行）；随后「重命名」「取消」仍按差集定位点击，不依赖 checkable 属性、不硬编码坐标。

### reAdd：fixture 限速请求证据

- 第 1515 行新增 `Test-FixtureReAddLog`：断言 fixture.log 存在 `REQ ... method=GET path=/files/p1-chain.bin?size=6291456&seed=7&throttleBps=524288 ... status=206 ... rate=524288`。
- 第 2482–2487 行在 `reAddPass=true` 后读取共享 fixture.log 并输出 `READD_FIXTURE_REQ throttled_206=...`（辅助证据，不新增/改变 B 的硬判据）。
- `p1-chain.log` 的 8 列、completed 单调、paused-frozen（stableMs≥2000）、resumed、completed、PASS all_checks_ok 判据保持原样；B 的 `legacyScrub` / `legacyBackupClean` / `legacyRowPreserved` / `legacyResumeEState` 判据保持原样。

## 3. 判据变化

| 项 | 旧 | 新 |
|---|---|---|
| A1 初始态 | 要求 dump 中「应用私有」checked=true、「公共目录」checked=false | 以基线探针 `default_target_ref=private` 为准；dump checked 仅辅助记录，`unknown` 不判 FAIL |
| A1 公共切换 | UI checked=true 且探针回读 `mediastore:downloads` | 点击文本节点中心后，探针回读 `default_target_ref=mediastore:downloads` 即 PASS；探针未变/不符 FAIL |
| A1 切回私有 | UI checked=true 且探针回读 `private` | 点击文本节点中心后，探针回读 `default_target_ref=private` 即 PASS；探针未变/不符 FAIL |
| A2 chip | 等 `Wait-UiOptionChecked` 选中 | 点文本中心后直接走真实「添加任务」，由冲突对话框出现验证；另以 dump 文本+bounds 差集校验弹窗四类按钮 |
| B legacy 四项 | 原判据 | 保持原样（本轮未触及） |
| reAdd 链路 | 8 列/单调/冻结/续传/完成/PASS（原判据） | 保持原样；另输出 fixture.log 的 seed/throttle/206 辅助证据 |

## 4. 自检输出

| 项 | 命令/范围 | 结果 |
|---|---|---|
| SelfTest | `powershell.exe -NoProfile -ExecutionPolicy Bypass -File mobile/android/scripts/cha-pre-review-test.ps1 -SelfTest -OutDir <temp>` | `SELFTEST result=PASS pass=46 fail=0 total=46`，exit 0；新增用例 42（checked=unknown 仍可点、文本中心坐标 288,633 / 624,784）、43（缺状态/缺 bounds 时返回不可点击）、44（A1 probe 成功/失败组合：初始 private、点公共 mediastore、点私有 private、未变 FAIL、错误值 FAIL）、45（shell 引用含 `& ? 括号 单引号` 与空值）、46（fixture 日志 seed/throttle/206 正反例） |
| Parser | PS 5.1 `[Parser]::ParseFile` | `PS51_PARSER_ERRORS=0` |
| BOM | 脚本前 3 字节 | `EF BB BF` |
| WhatIf | `-WhatIf -Adb <adb> -OutDir <temp>` | exit 0，`RESULT=WHATIF REASON=plan_only EXIT=0`，无设备/fixture 动作 |
| HostPreflightOnly | `-HostPreflightOnly -Adb no-such-adb-should-not-be-called -OutDir <temp>` | exit 0，`RESULT=HOSTPREFLIGHT REASON=fixture_health_ok EXIT=0`；`script wiring ok commands=678 defined=80 dynamic=2`；`fixture_server_stopped ... verified_cmdline=true`；fixture.log 出现 `HEAD /files/p1-chain.bin?size=6291456&seed=7&throttleBps=524288 ... rate=524288` |
| `--remove-all` | 脚本全文 | 0 命中 |
| 禁用词 | 脚本与本文件 | 0 命中 |

- 运行环境：本机 PowerShell 5.1 与工作区 Node；未调用 adb 设备命令；HostPreflightOnly 的 fixture 已在结束后停止。

## 5. 未决项

- 设备侧仍待验：新脚本 SHA `3A5A5A523E312E8A2807837CA8C16238C28512E7D24BE971D4EFA7424C51FE31` 需在下一 CH-A 短窗重跑；当前设备判据保持上窗状态（A FAIL、reAdd FAIL、B legacy 四项 PASS），不将任何设备判据记为 PASS。
- 需在窗口确认：公共/私有文本中心点击后探针回读在两段内及时翻转；A2 冲突对话框与按钮的实际 dump 结构；reAdd 后 `READD_FIXTURE_REQ throttled_206=true` 及 `p1-chain.log` 出现 downloading/paused-frozen/resumed/completed/PASS。
- APK SHA `FFAE2F8D…`（69,013,246 bytes）与探针未改，窗口沿用同一候选 APK。

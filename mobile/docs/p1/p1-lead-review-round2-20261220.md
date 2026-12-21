# XDownload 重构 P1 第二轮独立复审报告（整改材料）

**结论：FAIL（RETURN；不建议 LEAD 在现状下批准 P1 完成）**

- 复审日期：2026-12-20（Asia/Shanghai）
- 复审身份：LEAD 派出的独立第三方复审子代理（agent-2，第二轮）
- 复审范围：整改后的 `mobile/docs/p1/p1-review-criteria.md`、`p1-evidence-index.md`、新增证据 `cha-safops-20261220-1747/`、`cha-d06-20261220-1752/`、`cha-safops-20261220-1737/`、新 APK/脚本/清单、相关文档
- 只读约束：未修改源码、候选 APK、清单、既有证据与其它文档；仅新增本报告。未开设备窗口、未执行 adb/hdc、未申请/占用/释放任何通道。**无新设备窗口**。
- 结论摘要：整改材料把首轮 H-04 的 deleteEntry/abort/错误码和 D-06 的脚本自记补齐，H-04 的 17 项判据与 52/52 探针断言成立；但 `h04-saf-probe-increment.md` §5 仍明确保留两个未构造分支（provider `UnsupportedOperationException→-3`、`deleteDocument=false` 复查），P1 判据 §5 未列且 H-04 仍写 PASS，G-03 继续 FAIL；H-04 也应记 **UNVERIFIED**（部分证据）。故仍为 **RETURN**。

---

## 1. 复审基线（哈希复算，exit 0）

| 对象 | 声明/实测 | 复核 |
|---|---|---|
| `p1-review-criteria.md` | 137 行 / 41,593B / `5CC97CF23BD2EA8584A6E603DC45ED09D27425382F06ADF7A5941961185E41F7` | 137 行 / 41,593B / 同 SHA，**一致** |
| `p1-evidence-index.md` | 127 行 / 33,789B / `D5B608E2BB75B672C1061C136F82E06A878B369B97A3C2AFFC26423FDA43DA64` | 127 行 / 33,789B / 同 SHA，**一致** |
| `build/apk/XDownload-Mobile-P2-safops-debug.apk` | 69,068,570B / `4D6F0047C19ABCE5B6B065D0E397AC8942A579AE91B9BD056D7FBB5B1FD4D4D3` | 实测同 size/SHA；`build/safops/SHA256SUMS.txt` 128B `B739C6F3…C44C` 一行一致 |
| `build/apk/XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk` | 69,013,246B / `FFAE2F8D…B3EB58AA` | 实测同 size/SHA；`build/e04ui-fix/SHA256SUMS.txt` `672CB5D9…472C` 一致 |
| `scripts/cha-saf-ops-test.ps1` | 2,149 行 / 135,334B / `2CAF8FDFFB42D2453A8886D1B91B2FC39DA12D5FAE10B04604FB36529C1F7C59` | 实测同 size/SHA/行数；mtime 17:43:50 ≤ 窗口 17:47:14 |
| `scripts/cha-d06-test.ps1`（当前） | 3,638 行 / 242,955B / `F53376255C7F15F29A163CB14B5031729420ABC07AD282766FC66795A34591A6` | 实测同 size/SHA/行数；mtime 17:59:30（1752 窗后修复版） |
| `scripts/cha-d06-test.ps1`（1752 窗内） | 3,508 行 / 232,854B / `4DEDE67C7871C040B1D95F44F40E2DBFD80238C62170E714454AA8015F0013F6` | 窗内文件已被当前 F533 覆盖，仓库内无 4DED 实体；仅 `run.log` 首行 + `result.json` 自记可核 |
| 其它既有脚本 | chain `687ABD8D…`、hostops `446A9B9C…`、w1 `6ED3EE50…`、w2 `0166A698…`、w3 `384E9769…`、pre-review `07B9DDE7…` | 与上轮及索引一致 |
| 主清单 `build/SHA256SUMS.txt` | 892B / `EF338182…3490` | 一致；native 三行与当前 jniLibs/symbols 一致 |
| safops APK 内 native | `libxdengine.so` 28,757,832B `0642f8d2…f05d`；`libxdhost.so` 254,848B `4b5a38fa…1d2a` | 与主清单一致 |

注：基线行数按 `read` 工具逐行读取口径；size 与 SHA-256 已复算一致。

---

## 2. 本轮复算命令与 exit code

1. 契约/工具链重跑（当前工作树）：
   - `node mobile/tools/contract-check.mjs` → `CONTRACT-CHECK PASS checks=39 examples=9 files (6 valid, 3 invalid expected)`，**exit 0**。
   - `node mobile/tools/codegen/generate.mjs --check` → `CODEGEN-CHECK PASS files=9`，**exit 0**。
   - `node mobile/tools/fixture-server/selftest.mjs` → `FIXTURE-SELFTEST PASS checks=29 failures=0`，**exit 0**。
   - `node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock` → `RUNNER PASS … steps=11/11 validations=45 …`，**exit 0**。
2. Go（`CGO_ENABLED=0`）：
   - `go test -count=1 ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine-adapter/...` → 三包 `ok`，**exit 0**。
   - `go vet …`、`go build … ./cmd/xdengine` → 无输出，**exit 0**。
3. Android 隔离构建（当前树，`%TEMP%\xd-p1-review2-a6391ff1`）：
   - `gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain --no-daemon` → `BUILD SUCCESSFUL in 2m 13s`，**exit 0**；测试 `total=46 failures=0 errors=0 skipped=0`。
   - 产物：`app-debug.apk` 69,068,590B / `A763CCF7894F1D2449B5C313B46371869768DB4B81F38F3AC43C36359BFBE4FF`。**与已登记 safops APK `4D6F0047…` 字节不同（+20B）**。
   - 逐条目比对：两者均 120 条目；仅 `classes3.dex`、`classes6.dex`、`classes8.dex`、`classes9.dex` 的布局/长度不同；对这四个 dex 做 `dexdump -d` 后用类/方法/字段/字符串标识集合归一化比对，**差异 0 行**（repo/built 均为 4517/214/790/1734 项）。判定为 dex 布局/构建缓存非字节确定性，不是类/方法集变化；详见 §10 风险。
4. 脚本自检：
   - `powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\cha-saf-ops-test.ps1 -SelfTest` → `SELFTEST result=PASS pass=32 fail=0 total=32`，**exit 0**。
   - `…\cha-d06-test.ps1 -SelfTest` → `SELFTEST result=PASS pass=66 fail=0 total=66`，**exit 0**；脚本无 `--remove-all`；BOM `EF BB BF`。
5. 证据 JSON（8 个窗口 `result.json` 逐个 `JSON.parse`，**exit 0**）：
   - 1132→`F21CF5C3…`（script 未自记）；1155→`8B7AB257…`（未自记）；1230→`8B7AB257…`（未自记）；1503→`1F4B6A2C…`（未自记）；1528→`1F4B6A2C…`（未自记）；1647→`FFAE2F8D…` script `07B9DDE7…`；1747→`4D6F0047…` script `2CAF8FDF…`；1752→`FFAE2F8D…` script `4DEDE67C…`。
   - 1747 `result=PASS`、`failures=[]`、`cleanupIssues=[]`、`safops.status=PASS`、17 项判据字段均 `PASS`。
   - 1752 `result=PASS`、`failures=[]`、`cleanupIssues=[]`、`scriptSha256=4DEDE67C…/232,854B/3,508 行`、`deviceOffline=true`、`cleanupDeviceSkipped=true`。
6. 1747 探针日志（`saf-ops-probe.log`）：
   - 53 行；每行 `ok=true`（52 条断言 + finish）；末行 `time=1797760079175 op=finish ok=true passed=52 failed=0`；两处 `item_ok=false` 为预期的重复 remove `E_NOT_FOUND`。`saf-tree.txt` `result=ok`、`persisted_flags=3`；`p1-chain.log` 19 行末行 `PASS 2ee703d2bbf1d516 completed 6291456 all_checks_ok`。
7. 1737 过程窗复核：`result=FAIL`、`failures=["probeFinish:ok","not_passed:probeFinish",…]`；探针 53 行末行 `finish ok=true passed=52 failed=0`；仅脚本旧正则 `^\d+ op=finish` 未匹配 `time=<ms>` 前缀。**整窗 FAIL 保留、未计入 PASS**；1747 复跑 PASS 成立。

---

## 3. 30 条逐项复核表

| ID | 原状态 | 复算状态 | 证据与关键字段 | 备注 |
|---|---|---|---|---|
| C-01 | PASS | **PASS** | `CONTRACT-CHECK PASS checks=39 examples=9` | 重跑 exit 0 |
| C-02 | PASS | **PASS** | `CODEGEN-CHECK PASS files=9` | 重跑 exit 0 |
| C-03 | PASS | **PASS** | 18 错误码、四语言 key、retryable | 契约检查覆盖 |
| C-04 | PASS | **PASS** | 4 个 Kotlin 生成物与 Android 拷贝哈希一致（上轮复算） | 本轮源码未改契约 |
| C-05 | PASS | **PASS** | 冻结 D-01..D-10、缺席/null、64KB、P4 边界 | 文档核对 |
| E-01 | PASS | **PASS** | Go facade/ffi/adapter `ok`；vet/build exit 0 | 本轮重跑 exit 0 |
| E-02 | PASS | **PASS** | 8 个 `xd_*` 符号；`xd_host_ops` 四回调 | 上轮复算+头文件 |
| E-03 | PASS | **PASS** | fixture 29/29、MOCK 11/11、adapter 12/12 | 本轮重跑 |
| E-04 | PASS | **PASS** | Go E-04 5 项 PASS；R2 14/0；1647 A1/A2 实点 PASS | 无新反证 |
| H-01 | PASS | **PASS** | 1155 公共 6,291,456B、`is_pending=0`、SHA `D65B…B7BB`、私有无文件；1752 重证同一结果 | 1752 当前候选 FFAE 上重跑 |
| H-02 | PASS | **PASS（残余 UNVERIFIED）** | 1528 put/get/restart/delete；prefs 337B 两 `v1:` 密文；JVM 10/10 | 坏信封/密钥失效仍 UNVERIFIED，§5 已列 |
| H-03 | PASS | **PASS** | 1528 tasks.json 无明文/ref/头 SHA 4 次；1647 legacy scrub/E_STATE/reAdd；TestH03 4/4 | 无新反证 |
| H-04 | PASS | **UNVERIFIED（部分：17 项覆盖，未覆盖 2 类错误分支）** | 1747：pick/flags、chainPass 19 行、probe 52/0、deleteEntry 完成/重复/内存+树、abort close/commit=0、direct abort、-2/-4/-3 返回、H2 幂等、物理 absent；**但 `h04-saf-probe-increment.md` §5 第 3/5 项明确**：provider `UnsupportedOperationException→-3` 分支未构造、`deleteDocument=false` 复查分支未构造（UNVERIFIED）。1747 的 -3 来自 `bogus:foo` 未知 targetRef 分类，-4 来自输入校验，不是对应异常 catch 分支。 | 详见 §5 |
| A-01 | PASS | **PASS** | Android 实现+46 单测（本轮隔离构建 46/0/0/0） | 一致 |
| A-02 | PASS | **PASS** | FFAE 69,013,246B/`FFAE2F8D…`（上轮隔离复现）；本轮当前树 46/0/0/0 | 当前树 safops 构建见 §10 |
| A-03 | PASS | **PASS** | 1230 完成通知 `id=1697802464`、进度 `id=1480851457`、`allowed`；1752 完成通知 posted=47/blocked=7 | 一致 |
| A-04 | DEFERRED | **DEFERRED** | LEAD 2026-12-20 12:53 书面接受；子项未变 | 不计 PASS |
| D-01 | PASS | **PASS** | 1132 `D65B…B7BB`、206、通知、dev 卸载 | 历史窗口 F21 |
| D-02 | PASS | **PASS** | 1155 公共三证、私有无文件、清理 0；1752 在 FFAE 重证 | 一致 |
| D-03 | PASS | **PASS** | 1230 pending rows=0/visible=false、同名两行同 SHA、进度通知 hit；1752 R5/R6 重证 | 一致 |
| D-04 | PASS | **PASS** | 1230 stableMs=2023、delta=694674、206、最终 SHA；652734+5638722=6291456 | 一致；1752 主链 19 行 |
| D-05 | PASS | **PASS** | 1230 收尾 force-stop/HOME/pm clear/uninstall dev/only real package/rows 0/仅删本端口 | 1752 收尾为 runner 手工补做，见 §6 |
| D-06 | PASS | **PASS（附注记）** | APK 分栏全部正确（1132→F21、1155/1230→8B7、1503/1528→1F4B、1647/1752→FFAE、1747→4D6F）；1647/1747/1752 自记脚本 SHA；1132/1503/1528 附录注明来源=回执；1155/1230 仅历史参考 | 1752 窗内脚本 4DED 实体未保留；`cleanupIssues=[]` 不代表脚本已收尾；详见 §6 |
| B-01 | PASS | **PASS** | 冻结 APK、主清单、cha-chain 哈希一致；新候选另清单一致 | 一致 |
| B-02 | PASS | **PASS** | 主清单 native 三行=当前 jniLibs/symbols；safops APK 内 so 同哈希 | 一致 |
| S-01 | PASS | **PASS（附注）** | Manifest allowBackup=false、EngineService exported=false、仅 launcher/share、debug 探针 BuildConfig.DEBUG 守卫；引擎无 `net.Listen`/`http.ListenAndServe` | 当前候选 no-listen 设备快照仍未做；§5 把它标成“非 MUST”不准确（S-01 本身是 MUST） |
| R-01 | UNVERIFIED | **UNVERIFIED** | 设备并发/长稳/资源曲线未补 | 非 MUST |
| G-01 | PASS | **PASS** | P0 NO-GO/R1 文档齐备 | 一致 |
| G-02 | N/A | **N/A** | 本轮不建 Harmony UI | 一致 |
| G-03 | FAIL（首轮） | **FAIL（整改未闭环）** | §5 已补 H-04 三条旧缺口，但 `h04-saf-probe-increment.md` §5 第 3/5 项仍为 UNVERIFIED，未进入 §5；criteria 仍宣称 H-04 错误分支“均有设备证据”、§8 三条“均已清”。另 §5 把 S-01 的 no-listen 子项标成“非 MUST”；criteria D-06 的“窗内执行文件三者一致”在 4DED 已被覆盖后不可复核（当前是 F533） | 缺口未如实单列；**必须继续 FAIL** |

---

## 4. 计数与权重

| 统计口径 | 独立复核结果 |
|---|---|
| MUST 总条数 | 28 |
| MUST 复核 | **25 PASS、1 UNVERIFIED（H-04）、1 FAIL（G-03）、1 DEFERRED（A-04）** |
| 非 MUST | R-01 UNVERIFIED（1）、G-02 N/A（1） |
| 合计 | 25 PASS、2 UNVERIFIED（H-04、R-01）、1 FAIL、1 DEFERRED、1 N/A |
| MUST 权重 | 满分 72；通过 **66/72**（未计入 H-04 2、G-03 2、A-04 2） |
| 全部权重 | 满分 74；通过 **66/74** |
| 实现方申报 | 26 PASS / 0 UNVERIFIED / 1 FAIL / 1 DEFERRED；68/72、68/74——**不成立**（多算了 H-04 的 2 分） |

---

## 5. H-04 专项核查（1747 是否覆盖全部子项）

**已由 1747 真机证实的部分（17 项判据，53 行探针日志）：**

- pick/flags：`saf-tree.txt result=ok`、`requested_flags=3`、`persisted_flags=3`、`docId=primary:Download/XDownload`、选树 3054ms。
- chainPass：`p1-chain.log` 19 行、stableMs=2020、末行 `PASS 2ee703d2bbf1d516 completed 6291456 all_checks_ok`（target=saf:…）。
- 主链写入/close(commit=1)：任务完成 + 探针 `engine_completed_doc_before exists=true`。
- `deleteEntry`：引擎 completed remove（`item_ok=true`、`doc_after exists=false`、repeat `E_NOT_FOUND`）；慢速下载中 remove（`engine_abort_active state=downloading completed=1006596/8388608`、`item_ok=true`、`doc_after exists=false`、repeat `E_NOT_FOUND`）；直接调用 memory 路径与 tree 路径（`exists_after=false`、repeat 0）；absent delete 返回 0。
- close/abort：直接 `closeFile(commit=false)` → code 0、文档存在→消失、重复 0；引擎下载中 remove 走 abort/close，文档消失。
- H2 幂等：absent abort=0、absent commit=-1、repeat delete=0。
- 错误码返回：`openWrite_unauth`/`deleteEntry_unauth` code -2；7 个非法 rel + 非法 target code -4；`bogus:foo` 的 openWrite/deleteEntry/closeFile(commit/abort) code -3。
- 物理残留：`ls -l` `total 0`；cleanup 卸载 dev、真实包零操作、reverse 清、桌面。

**仍未覆盖（`h04-saf-probe-increment.md` §5 原文）：**

1. 第 3 项（行 79）：`-3` 只覆盖未知 targetRef 分类；`AndroidHostOps` 的 SAF `UnsupportedOperationException` 分支（provider 对某操作抛出该异常）**未构造**。1747 的 `errorMinus3` 是 `bogus:foo` 在 `HostTargetRouting.classify` 的 UNSUPPORTED 分支（AndroidHostOps.kt 99-101/323-325/421-422），未经过 `openWriteSaf` 的 `catch (UnsupportedOperationException)`（280-283）或 `deleteEntrySaf` 的同类 catch（577-579）。
2. 第 5 项（行 81）：`deleteDocument` 返回 `false` 的复查分支（内存匹配 `!ok && documentExists` / 树遍历 `!ok` 再查）**未构造，保持 UNVERIFIED**。对应 AndroidHostOps.kt 513-519 与 553-566；1747 的 delete 成功/absent/重复路径均未让 provider 返回 false。
3. 同理 `-4` 的 7 个非法 rel + 非法 target 在输入校验层返回 -4，未触发 `openWriteSaf`/`deleteEntrySaf` 的 `catch (IllegalArgumentException)`（276-279/574-576）；`-2` 的未授权 tree 分支确实触发 `SecurityException`，该项已证。

**判定：** H-04 的主体（pick/create/open/write/close commit=1/abort commit=0/delete、持久授权、跨进程、-2/-4/-3 返回值、幂等）已由 1747 真机证实，足以关闭首轮“delete/abort 无证据”的主要缺口；但 H-04 期望明确列出“错误分支均有设备证据”，而 `UnsupportedOperationException→-3` 与 `deleteDocument=false` 复查仍为文档自认的 UNVERIFIED。按 §2 口径，**H-04 记 UNVERIFIED，不记 PASS**；若 LEAD 认为这两类 provider 异常分支可接受延期，需书面接受并单列 DEFERRED，当前材料未见该接受记录。

---

## 6. D-06 专项核查（1752 脚本绑定与异常注记）

**绑定关系（成立）：**

- APK 分栏：1132→`F21…`；1155/1230→`8B7…`；1503/1528→`1F4B6A2C…`；1647/1752→`FFAE2F8D…`；1747→`4D6F0047…`。各 `result.json` 与当前 APK 哈希一致；**未把旧 PASS 挪到 FFAE/4D6F**。
- 脚本版本：
  - 1647：`result.scriptSha256=07B9DDE7…`，当前脚本一致。
  - 1747：`result.scriptSha256=2CAF8FDF…`，当前脚本一致，mtime 17:43:50 ≤ 窗口。
  - 1752：`run.log` 首行 `SCRIPT_SHA256=4DEDE67C… SCRIPT_BYTES=232854 SCRIPT_LINES=3508`，`result.json` 顶层同值/同字节/同行数；当前脚本 `F5337625…`/3,638 行/242,955B 为**窗后 cleanup 修复版**，文档明确“仅后续窗口用、不反推 1752”。自记机制真实存在（`Get-ScriptSelfIdentity` 读 `$PSCommandPath` 计算哈希并写入 run 首行/result 顶层）；1752 窗内文件已被 F533 覆盖，仓库无 4DED 实体，**只能复核两处自记一致，未能独立重算 4DED 字节**。
  - 1132/1503/1528：各证据目录新增 `script-sha256-addendum.md`，明确来源为 runner 回执/台账（非自动落盘）；当前脚本同哈希且 mtime ≤ 窗口（687ABD8D/0166A698/384E9769）。
  - 1155/1230：回执记录当时 `6A8E89E2…`/`3FF62E24…`，当前文件 `446A9B9C…`/`6ED3EE50…` 晚于窗口，文档标“仅历史参考，不计当前 D-06 证据”。
- `d06-script-sha-addendum.md` 的 inbox 行号引用与当前 `Get-Content` 行号存在口径差（文件 393 行 vs 附录引用 940/950/957），但对应文本/哈希在 `coord/inbox/XDownload-重构.md` 可检索到；属引用口径小瑕疵，不影响绑定。

**1752 异常注记（基本合规，附三处瑕疵）：**

- 事实透明：`cleanup.log` 记录 `DEVICE_OFFLINE serial=… devices=… device` 与 `device_cleanup_not_executed reason=DEVICE_OFFLINE`；`result.json` 记录 `deviceOffline=true`、`cleanupDeviceSkipped=true`；`cleanup-manual.log` 记录 runner 事后补做（force-stop/HOME/pm clear、reverse 移除、dev uninstall Success、仅真实包 1.4.17、MediaStore 0、目录空、xd-perm 清除、无进程、桌面）。文档 `d06-cleanup-fix.md`/§5 对根因与版本差异有说明，当前脚本 SelfTest 66/66。
- 瑕疵 1：`result.json.cleanupIssues=[]` 是旧脚本离线分支返回空数组所致，与“设备收尾未由脚本执行”并存；引用 1752 时不得把该空数组当作脚本收尾证据，只能引用 `cleanup-manual.log`。
- 瑕疵 2：`cleanup-manual.log` 本身含 `sdcard_xd_files exit=127`（命令引号错误）与 `media_rows exit=1`，文档摘要未提这两个非零探针；最终状态由其他行回读（pkg list 仅真实包、目录 total 0、xd-perm removed、桌面），核心收尾成立。
- 瑕疵 3：criteria D-06 写“run.log 首行、result.json、窗内执行文件三者一致”，但窗内 4DED 文件已不存在，实际可核为“run/result 两处自记一致 + 当前 F533 为窗后修复版”。建议改为“两处自记一致；窗内文件已被窗后修复版覆盖”。

**判定：** D-06 **PASS（附上述注记）**。脚本自记是 LEAD 2026-12-20 17:13 选定的 A 方案，证据链满足“自记优先、回执附录注明来源、晚于窗口的当前文件不反推窗内版本”；1752 的清理异常已如实披露并完成手工收尾。但 `cleanupIssues=[]` 与“三者一致”的表述应更正。

---

## 7. G-03 判定

**G-03 继续 FAIL（整改未完全闭环）。**

已整改部分：
- criteria §5 增列 W2 SAF 原三条 UNVERIFIED（close/abort、deleteEntry 幂等/权限、错误码）并挂 1747/1503 证据；H-02 坏信封、R-01、A-04、W-11/W-12 等仍在 §5；1737 过程窗未计入 PASS；失败窗清单完整；S-01 no-listen 已新增一行说明。

仍未闭环：
1. `h04-saf-probe-increment.md` §5 第 3、5 项仍白纸黑字写 UNVERIFIED（provider `UnsupportedOperationException` 分支、`deleteDocument=false` 复查分支），但 criteria §5 未列，H-04 仍记 PASS 且称“错误分支均有设备证据”“§8 三条 UNVERIFIED 均已清”。这正是 G-03 要防的“未验证项被 PASS 覆盖且未单列”。
2. §5 将 S-01 的 no-listen 子项标为“未单列（非 MUST，建议补）”，但 S-01 本身是 MUST/2；分类错误，且当前候选设备侧 LISTEN 端口快照确实缺失。
3. D-06 的“窗内执行文件三者一致”在 4DED 已被 F533 覆盖后不可复核，属表述过强（虽有 §5 说明修正）。

因此 G-03 本轮仍未转 PASS。若仅修正这三处（尤其把 provider 异常分支列入 §5 并把 H-04 降为 UNVERIFIED 或补设备证据），G-03 可望通过。

---

## 8. DEFERRED 清单（不计入 PASS）

| ID | 延期子项 | 原因 | LEAD 接受记录 | 日期 |
|---|---|---|---|---|
| A-04 | API29/30/33/35 MediaStore 差异；API35 dataSync 6h/24h 与 `onTimeout`；开机/FGS 后台限制；旧 URI 重启续写；权限撤销 | 仅 CH-A API31/EMUI，设备前提不足 | `coord/inbox/XDownload-重构.md` 2026-12-20 12:53 裁定（“设备前提不足、明确延期…不伪造 PASS”） | 2026-12-20 |

- A-04 保持 DEFERRED，未写成 PASS；已有 API31 证据（1155/1752 hostops、1132 首链、1230/1752 W1）。
- H-04 的两类 provider 异常分支**不在 A-04 延期范围**，也未见 LEAD 书面接受，故不应并入 DEFERRED。

---

## 9. 未验证/未关闭清单

| 项 | 状态 | 缺什么/补法 | 影响 |
|---|---|---|---|
| H-04：provider `UnsupportedOperationException→-3` 分支 | UNVERIFIED | 设备构造 provider 抛 UOE 的路径（或由 LEAD 书面接受延期并单列），当前仅 `bogus:foo` 分类覆盖 | H-04 不得 PASS；G-03 FAIL |
| H-04：`deleteDocument=false` 复查分支（内存/树遍历） | UNVERIFIED | 设备构造 provider 返回 false 且文档仍存在的路径（或书面接受延期） | 同上 |
| H-02：坏信封、密钥失效异常分支 | UNVERIFIED（非 MUST 子项） | 设备构造坏信封/删除 Keystore 别名后 get/put | 已列 §5，不计 MUST |
| R-01：设备并发/进程重启/长稳/资源曲线 | UNVERIFIED（非 MUST） | 设备长跑/并发窗 | 已列 §5 |
| S-01：当前候选 no-listen 设备快照 | 未单列（实际是 MUST 子项） | 下一窗口对当前候选抓 `/proc/<pid>/net/tcp` 等 | 不影响本轮核心结论，但 §5 分类错误；建议补 |
| 1752：`cleanup-manual.log` 里两个非零探针 | 说明 | 文档补注；核心收尾已有回读 | D-06 注记瑕疵 |
| 4D6F 字节可复现性 | 风险 | 隔离构建得 A763…（+20B，4 dex 布局不同，类/方法集一致） | 非哈希不符；建议记录构建缓存/增量差异原因 |

---

## 10. 风险、排除项与建议

**新发现的风险：**

1. **H-04 过标（本轮核心）**：17/17 与 52/52 成立，但“错误分支全部设备证据”不成立；`h04-saf-probe-increment.md` 自认的两类 UNVERIFIED 未进 §5。按判据 §4.4“未验证项记 PASS → RETURN”。
2. **G-03 仍 FAIL**：遗漏上述两个 UNVERIFIED 子项；S-01 no-listen 行“非 MUST”标注错误；D-06“三者一致”表述不可复核。
3. **4D6F 当前树隔离构建非字节一致**：我构建得到 `A763CCF7…`/69,068,590B（4D6F 为 69,068,570B/`4D6F0047…`），120 条目相同、4 个 dex 布局不同、类/方法/字段/字符串标识集合一致。推测为 Gradle build cache/增量 D8 布局差异；4D6F 与清单/result/探针绑定成立，但若要求“源码可逐字节重建验签”，需固定 clean build/缓存环境。该点不影响 H-04 的“功能类集”结论，但应在交付注记。
4. **1752 cleanup**：`cleanupIssues=[]` 不代表脚本执行了收尾；`cleanup-manual.log` 有两个非零探针。核心收尾由手工日志回读成立，缺陷已修（F533 66/66），但引用口径需收紧。
5. **D-06 自记文件未留档**：1752 窗内 4DED 实体缺失，仅两处自记；建议后续窗口保留窗内脚本副本或至少归档 self-identity 输出文件，便于事后字节复核。
6. **S-01 no-listen**：当前候选 no-listen 设备快照仍缺；§5 标成“非 MUST”不准确。

**排除项（复算通过/无反证）：**

- 未发现冻结 APK、主清单、native so、safops 清单的哈希不符；4D6F/FFAE 与各自 result/探针一致。
- 未发现失败/ABORT 窗（含 1737）被计入 PASS；1737 的 `probeFinish` 确为脚本正则假阴性，探针 52/0 成立。
- 未发现旧 PASS 挪到新候选：1132/1155/1230/1503/1528 仍绑原 APK；1647/1752 绑 FFAE；1747 绑 4D6F。
- H-03 无明文/legacy/reAdd、H-02 SecretStore、E-04 UI、A-02 46 单测、契约/工具链/Go 测试均保持通过。
- 1747 的 delete/abort/幂等/物理清理证据真实；1752 的 hostops/W1/通知证据真实。

**建议：**

1. **不批准 P1 完成**（RETURN）。最小整改：
   - 方案 A：补一轮短窗验证 provider `UnsupportedOperationException` 与 `deleteDocument=false` 复查分支（可在同一 1747 探针增加 2 项，APK 重建并重新绑定）；方案 B：由 LEAD 书面接受这两项为 DEFERRED/UNVERIFIED，在 criteria §5 单列，H-04 改 **UNVERIFIED**（不得记 PASS）。
   - 同步修正 G-03：§5 增列这两项；S-01 行改为“S-01 子项/当前候选未测”；D-06“三者一致”改为“run/result 自记一致 + 当前 F533 窗后修复版”。
2. 若 H-04 维持 PASS 之外的整改完成，且上述两分支获书面接受，则 MUST 为 25 PASS/1 UNVERIFIED(H-04)/1 DEFERRED(A-04) 或按接受口径；注意 G-03 的判定应基于文档与证据一致性，不自行写 PASS。
3. 建议保留 4D6F 构建环境/缓存说明；后续窗口归档窗内脚本实体与 self-identity 输出，避免“窗内文件”不可复核。
4. 本报告仅新增 `XDownload/mobile/docs/p1/p1-lead-review-round2-20261220.md`；未修改任何源码、APK、证据或其它文档。

---

## 11. 复审签名与限制

- 方式：独立复算（契约/工具链/Go/隔离 Gradle/脚本自检）+ 原始证据逐文件核对（1747/1752/1737 全量，其余沿用并复核绑定）；未开真机、未执行 adb/hdc、未对设备状态作新断言。
- 限制：无设备窗口；1747 的剩余 provider 异常分支需设备构造；1752 窗内脚本 4DED 实体未保留，只能复核两处自记；4D6F 隔离重建非字节一致（类/方法集一致）。
- 日期：2026-12-20。

# XDownload 重构 P1 第三轮独立复审报告（二轮整改定稿）

**结论：CONDITIONAL（条件通过；G-03 改判 PASS；独立复核 MUST 27 PASS / 0 UNVERIFIED / 0 FAIL / 1 DEFERRED（A-04），另 H-04 2 项 DEFERRED 子项；权重 70/72、70/74；建议 LEAD 按判据 §4.4 条件通过门槛批准 P1 条件完成）**

- 复审日期：2026-12-20（Asia/Shanghai）
- 复审身份：LEAD 派出的独立第三方复审子代理（agent-2，第三轮）
- 复审范围：定稿 `p1-review-criteria.md`、`p1-evidence-index.md`、`p1-review-round2-closure.md`；核对与第二轮意见逐条对应；未改动源码、APK、脚本、证据与真机
- 只读约束：仅新增本报告；未开设备窗口、未执行 adb/hdc、未占用通道。**无新设备窗口**。源码/APK/脚本/证据自第二轮后未变更（哈希复核一致）。
- 结论边界：本结论为“条件通过”，不是 28/28 无条件 PASS；A-04 与 H-04 两项 provider 级子项为 LEAD 书面接受的 DEFERRED，不计 PASS，条件为 P2 宿主侧测试与下一可行真机窗补证。

---

## 1. 三份文档 SHA/大小复核（exit 0）

| 文件 | 声明 | 实测 | 结论 |
|---|---|---|---|
| `p1-review-criteria.md` | 146 行 / 48,774B / `A2C22C0421031A8FA4C5A9A93D4D7E33A0846ADF9025AE4E287B96D1863B68EF` | 146 行（read）/ 48,774B / 同 SHA | 一致 |
| `p1-evidence-index.md` | 131 行 / 38,740B / `6E4EC3B4430EB6889CD68C210E8314A01C2FA745FAA558BCDBAE84E627879564` | 131 行 / 38,740B / 同 SHA | 一致 |
| `p1-review-round2-closure.md` | 53 行 / 7,587B / `CCAB99DFD2558B88FC6435BD4837EC43E0F924183610782C9980BE59E818F69A` | 53 行 / 7,587B / 同 SHA | 一致 |

冻结件复核（未变）：safops APK 69,068,570B `4D6F0047…D4D3`；FFAE APK 69,013,246B `FFAE2F8D…58AA`；`cha-saf-ops-test.ps1` 2,149 行/135,334B `2CAF8FDF…F7C59`；`cha-d06-test.ps1` 3,638 行/242,955B `F5337625…591A6`；1747/1752 `result.json` 哈希与第二轮一致（`5CFE8F31…`、`D3E0621D…`）。**未发现源码/候选/证据被改动。**

---

## 2. 第二轮意见逐条闭环核对

| 二轮意见 | 定稿位置 | 复核结论 |
|---|---|---|
| ① H-04 残项未入 §5、H-04 过标 | criteria H-04 行（line 47）、§5（line 116）、§5.1（lines 145–146）；index H-04 行（line 58）与 §5（line 127）；closure ①（line 10） | **已落实**：H-04-D1（provider `UnsupportedOperationException→-3` catch，`openWriteSaf`/`deleteEntrySaf`）与 H-04-D2（`deleteDocument=false` 且文档仍存在复查，内存/树遍历）逐条列为 DEFERRED，注明 LEAD 2026-12-20 方案 B 书面接受、P2 宿主侧 instrumented/unit 测试 + 下一可行真机窗；H-04 主项记 **PASS-with-deferral**；两子项未写成 PASS、未隐去 |
| ② G-03 三处：H-04 残项、S-01 误标非 MUST、D-06 旧表述 | criteria §5（line 116、128）、D-06 行（line 57）、G-03 行（line 64）；index lines 63/66/120；closure ②（line 11） | **已落实**：S-01 子项改标 **S-01 子项（MUST）**（criteria line 60/128、index line 66）；D-06 改为“run/result 两处自记一致（4DED…/232,854B/3,508 行）+ 当前 F533 覆盖窗内实体、不可复核 4DED 字节 + cleanup-manual 注记”，不再声称窗内文件可逐字节复核；回执附录行号快照口径已说明（以哈希搜索为准） |
| ③ D-06/1752 cleanup 两非零探针/窗内文件表述 | criteria D-06 行（line 57）、§5（line 119）；index line 21/63/129；closure ③（line 12） | **已落实**：`cleanupIssues=[]` 系旧脚本离线分支空数组、不代表脚本收尾；收尾由 runner 手工补做（`cleanup-manual.log`）；`sdcard_xd_files exit=127`（命令引号）与 `media_rows exit=1` 如实记录；最终状态由 pkg list 仅真实包 1.4.17/vc1041700、目录 total 0、xd-perm removed、桌面等回读行成立；F533 为窗后修复版 66/66、仅后续窗口用 |
| ④ 构建可复现性 | criteria §1（line 12）、B-01 行（line 58）；index §4.1（line 86）、§5（line 131）；closure ④（line 13） | **已落实**：记录隔离重建 `A763CCF7…`/69,068,590B 与冻结 `4D6F0047…`/69,068,570B 差 +20B，120 条目相同、仅 classes3/6/8/9.dex 布局不同、dexdump 归一化标识集差异 0；声明 debug 探针 APK 非逐字节可复现、以冻结哈希为准、不声称可逐字节重建验签 |
| ⑤ 统计与权重 | criteria line 66、closure lines 14/25–31；index line 5 | **与 LEAD 18:20 裁定一致**：MUST 28 = 26 PASS（含 H-04 PASS-with-deferral）/ 0 UNVERIFIED / 1 FAIL（G-03，待三轮）/ 1 DEFERRED（A-04），另列 H-04 两项 DEFERRED 子项；非 MUST 1 UNVERIFIED（R-01）/ 1 N/A（G-02）；权重 68/72、68/74（G-03 转 PASS 后为 27 PASS / 1 DEFERRED、70/72、70/74） |
| ⑥ 旧口径清理 | closure ⑥（line 15）；三文件扫描 | 旧统计（27 PASS 等）、旧 H-04 整项 PASS、旧“§8 三条已清”、旧“窗内执行文件可逐字节复核”表述未再出现（“窗内执行文件”仅出现在“已被覆盖、不可复核”的否定语境）；扫描通过 |

**LEAD 书面接受记录复核：** `coord/inbox/XDownload-重构.md` 2026-12-20 18:20 条目（“LEAD 书面裁定：批准 H-04 两 provider 分支方案 B（延期）+ 全部条件”）载明：①两子项明确列 DEFERRED（不记为 PASS、不隐去），H-04 主项按 1747 记 PASS-with-deferral；②P2 加宿主侧 instrumented/unit 测试（mock ContentResolver/DocumentsProvider 抛 UOE 或 delete 返回 false）并在下一可行真机窗补；③统计 26 PASS/0 UNVERIFIED/1 FAIL(G-03)/1 DEFERRED(A-04) 另列 H-04 两子项；④G-03 待第三轮；⑤ S-01 no-listen 标 MUST 子项、D-06 注记、构建可复现性注记写入。**定稿三文件与裁定逐条一致。**

---

## 3. G-03 判定：PASS（改判）

G-03 期望：未验证项单列；失败/ABORT 窗口不进入成功统计；复审报告保留未关闭项。

- **未验证项已单列**：H-04-D1/D2 在 §5/§5.1 逐条列出并注明 LEAD 书面接受及 P2/真机条件；H-02 坏信封/密钥失效、R-01、S-01 no-listen 子项、A-04 及 API35/FGS 子项均在 §5 保留；未发现被 PASS 覆盖的 H-04 残项（前两轮 G-03 FAIL 的直接原因已消除）。
- **失败/ABORT 窗未入成功统计**：0947/0954/1000/1031、1149/1216/1222、W2 1343/W2b 1403/W2c 1500、pre-review 1543/1602/1608/1616、safops 1737 均在 §2/§5 标过程记录；1737 保留 FAIL verdict，仅 1747 计有效窗。
- **未关闭项保留**：H-04 两子项、A-04、H-02 残项、R-01、S-01 no-listen 子项均保留为 DEFERRED/UNVERIFIED，未写成 PASS。
- **旧口径/错标清除**：S-01 不再标“非 MUST”；D-06 不再声称窗内文件可逐字节复核；H-04 不再称“错误分支均有设备证据”。

**结论：G-03 = PASS。** 残余的 S-01 no-listen 子项与 closure 自哈希回填属个别注记/流程问题（见 §6），不构成 G-03 的“未验证项漏列/错标”失败。

---

## 4. 30 条逐项复核（第三轮）

| ID | 文档状态 | 独立复核状态 | 说明 |
|---|---|---|---|
| C-01～C-05 | PASS | **PASS** | 契约/生成物/文档；第二轮复算 39 checks、codegen 9 files，本轮文档未改代码 |
| E-01～E-04 | PASS | **PASS** | Go 23+5+2、vet/build、ABI 8 符号、E-04 实现+测试+1647 UI 实点；第二轮复算通过 |
| H-01 | PASS | **PASS** | 1155 公共三证、私有无文件；1752 在 FFAE 重证 |
| H-02 | PASS（残余 UNVERIFIED 子项） | **PASS（残项已列）** | 1528 Keystore/prefs 密文/重启/删除；坏信封/密钥失效列 §5，不记 MUST |
| H-03 | PASS | **PASS** | 1528 无明文/重解析/日志 + 1647 legacy/reAdd + TestH03 4/4 |
| H-04 | PASS-with-deferral（2 子项 DEFERRED） | **PASS-with-deferral（按 LEAD 书面裁定）** | 1747 的 17/17、52/52 主体成立；D1/D2 明列 DEFERRED（LEAD 18:20 书面接受），未写成 PASS；A-04 不覆盖 |
| A-01 | PASS | **PASS** | 实现+46 单测（第二轮隔离构建 46/0/0/0） |
| A-02 | PASS | **PASS** | FFAE 哈希/清单一致；当前树 safops 构建非字节一致已注记 |
| A-03 | PASS | **PASS** | 1230 完成/进度通知、`allowed`；1752 重证 |
| A-04 | DEFERRED | **DEFERRED** | LEAD 12:53 书面接受（设备前提不足）；不计 PASS |
| D-01～D-05 | PASS | **PASS** | 1132/1155/1230 原始窗；D-04 冻结值/Range 滞后复核；1752 在 FFAE 重跑 hostops+W1 |
| D-06 | PASS（附注记） | **PASS（附注记）** | APK 分栏正确；1647/1747 自记；1752 run/result 两处自记 4DED 一致，当前 F533 为窗后修复；1752 清理手工补做及两非零探针已如实注记；1132/1503/1528 回执附录注明来源 |
| B-01 | PASS | **PASS** | 冻结 APK/清单/链脚本一致；构建可复现性注记已写入 |
| B-02 | PASS | **PASS** | 主清单 native 三行=当前 jniLibs/symbols；safops APK 内 so 同哈希 |
| S-01 | PASS（附注；no-listen 子项 MUST） | **PASS（附注；子项为 UNVERIFIED）** | Manifest/导出/入口/debug 守卫/静态无监听成立；当前候选 no-listen 设备快照未测，已按 MUST 子项列 §5（见 §6 残余） |
| R-01 | UNVERIFIED | **UNVERIFIED（非 MUST）** | 设备并发/长稳/资源曲线未补 |
| G-01 | PASS | **PASS** | Harmony NO-GO/R1 文档齐备 |
| G-02 | N/A | **N/A** | 本轮不建 Harmony UI |
| G-03 | FAIL（待三轮） | **PASS（三轮改判）** | 二轮三处更正已落实，残项单列；见 §3 |

---

## 5. 统计与权重（独立复核）

| 口径 | 结果 |
|---|---|
| MUST 28 | **27 PASS / 0 UNVERIFIED / 0 FAIL / 1 DEFERRED（A-04）**；另列 H-04 D1/D2 两项 DEFERRED 子项（H-04 主项按 LEAD 裁定记 PASS-with-deferral） |
| 非 MUST 2 | 1 UNVERIFIED（R-01）/ 1 N/A（G-02） |
| 合计 | 27 PASS / 1 UNVERIFIED / 1 DEFERRED（A-04）/ 1 N/A（另 H-04 2 子项 DEFERRED） |
| MUST 权重 | 满分 72；通过 **70/72**（仅 A-04 的 2 分未计入；H-04 按 LEAD 裁定计 PASS） |
| 全部权重 | 满分 74；通过 **70/74** |
| 无条件 PASS 门槛 | 未达（A-04 DEFERRED；H-04 两项子项 DEFERRED） |
| 条件通过门槛 | **已达**：LEAD 已书面接受 A-04（12:53）与 H-04 D1/D2（18:20）；B-02 已处置；G-03 三轮改判 PASS；D-06 PASS（附注记）；残余 H-02/R-01 为非 MUST 子项 |

---

## 6. 残余风险与个别注记（不阻断定稿，但建议 LEAD 记录）

1. **S-01 no-listen 子项为 MUST 子项但当前候选设备快照仍缺**：§5 已按 MUST 子项正确分类（不再标非 MUST），S-01 主体按 PASS 附注；LEAD 18:20 裁定要求改标 MUST 子项，但**未见对该子项延期的书面接受**。建议 LEAD 在批准条件通过时一并书面记录“S-01 no-listen 子项由下一可行真机窗补证”，或将其纳入 A-04 类设备前提延期清单；否则严格口径下该 MUST 子项仍为未关闭项。
2. **closure 文件 §5 自身哈希行仍写“待回填”**：实际文件 SHA `CCAB99DF…69A` 已由本次复算确认与任务给定一致；仅文档表格未回填，属轻微文档瑕疵，建议补齐。
3. **H-04 两子项后续**：D1/D2 已 DEFERRED，条件为 P2 宿主侧 instrumented/unit 测试（mock ContentResolver/DocumentsProvider 抛 UOE 或 delete 返回 false）+ 下一可行真机窗；未关闭前不得改为 PASS。
4. **H-02 坏信封/密钥失效、R-01 设备并发/长稳/资源曲线**：保持 UNVERIFIED（非 MUST 计数）。
5. **D-06 注记**：1752 窗内脚本 4DED 实体已覆盖、仅两处自记可核；`cleanupIssues=[]` 不代表脚本收尾，收尾依据为 `cleanup-manual.log`（含两个非零探针，最终状态由其它回读行成立）；当前 F533 仅后续窗口用。
6. **构建可复现性**：当前树隔离重建 safops 为 `A763CCF7…`/69,068,590B（较冻结 `4D6F0047…` 大 20B，4 个 dex 布局不同、类/方法/字段/字符串标识集一致），文档已注记“debug 探针 APK 非逐字节可复现，以冻结哈希为准”；后续发布若需逐字节重建验签，需固定 clean build/缓存环境。
7. **历史增量文档的旧 UNVERIFIED 描述**（如 w10-increment3 的存储权限被拒分支等）仍留在各自历史文档中；这些条目未被任何 P1 MUST 计为 PASS，A-04 已覆盖权限撤销/API 差异类，属历史文档考古信息，不影响本轮 G-03。

---

## 7. 是否建议 LEAD 批准 P1 完成

**建议：按判据 §4.4 条件通过门槛，批准 P1 条件完成（CONDITIONAL）。**

- 依据：G-03 已改判 PASS；MUST 无 FAIL/UNVERIFIED；唯一 MUST 主项 DEFERRED 为 A-04（LEAD 12:53 书面接受）；H-04 主项按 LEAD 18:20 方案 B 记 PASS-with-deferral，D1/D2 两个 provider 级子项已明列 DEFERRED 并有 P2/真机后续条件；H-02 残项、R-01 为非 MUST；B-02、D-06 已处置。
- 批准时建议同时记录两条附注：① S-01 no-listen 子项（MUST）由下一可行真机窗补证并留存；② closure §5 自哈希行回填、后续窗口保留窗内脚本实体/self-identity 输出。
- 不宣称无条件 28/28 PASS；A-04 与 H-04 D1/D2 未关闭前保持 DEFERRED。

---

## 8. 复审签名与限制

- 方式：三份定稿文档逐行核对、SHA/大小复算、LEAD 书面裁定（inbox 18:20）核对、冻结 APK/脚本/证据哈希复核；依赖第二轮已完成的复算（Go/Android/隔离构建/脚本自检/证据核对），本轮未改代码与证据，未重复构建。
- 限制：无新设备窗口；H-04 D1/D2、S-01 no-listen、A-04 等设备项仍为 DEFERRED/UNVERIFIED，按 LEAD 接受口径计入条件通过。
- 日期：2026-12-20。

# XDownload P1 第二轮复审整改闭环清单（定稿·第三轮条件完成）

- 日期：2026-12-20（Asia/Shanghai）；范围：仅文字/索引/闭环文档（`p1-review-criteria.md`、`p1-evidence-index.md`、本文件）。未改动代码、脚本、候选 APK、证据目录（1747/1752/1737）与复审报告；未开真机、未执行 adb/hdc、未申请或释放通道。
- 依据：二轮独立复审 `p1-lead-review-round2-20261220.md`（232 行，RETURN；当时 H-04 部分未验证、A-04 延期）；LEAD 2026-12-20 18:20 方案 B 书面裁定；第三轮独立复审 `p1-lead-review-round3-20261220.md`（119 行，CONDITIONAL；G-03 改判 PASS；MUST 27 PASS / 0 UNVERIFIED / 0 FAIL / 1 DEFERRED（A-04），另 H-04 D1/D2 两项 DEFERRED 子项；权重 70/72、70/74）。
- **P1 状态：条件完成（CONDITIONAL）** —— 不等于 0.2.2/XDownload 正式发布完成；后续 W2b/SAF/真实发布材料按计划推进；冻结候选哈希保持不变（`FFAE2F8D…`/`4D6F0047…`）。

## 1. 逐条意见与状态

| # | 二轮意见 | 本轮更正（定稿） | 状态 |
|---|---|---|---|
| ① | H-04 残项未入 §5、H-04 过标（`h04-saf-probe-increment.md` §5 第 3/5 项仍为 UNVERIFIED） | criteria §5/§5.1 逐条单列两项 DEFERRED 子项：D1 provider `UnsupportedOperationException→-3` catch 分支（`AndroidHostOps.openWriteSaf`/`deleteEntrySaf`，1747 的 -3 来自 `bogus:foo` 分类非该 catch）；D2 `deleteDocument=false` 且文档仍存在的复查分支（内存/树遍历）。`-4` catch(IllegalArgumentException) 仅作附注（输入校验层 -4 已证）。H-04 主项按 1747 记 **PASS-with-deferral（含 2 项 DEFERRED 子项，LEAD 2026-12-20 18:20 方案 B 书面接受）**；条件②（P2 宿主侧 instrumented/unit 测试、下一可行真机窗补证）写入 §5/§5.1 延期表 | closed（LEAD 18:20 书面接受；H-04 D1/D2 子项仍为未关闭项，见 §2） |
| ② | G-03 三处：H-04 残项未入 §5；§5 把 S-01 no-listen 子项误标“非 MUST”；D-06 关于窗内执行文件可逐字节复核的旧表述不可复核 | (a) H-04 两 DEFERRED 子项入 §5/§5.1（LEAD 书面接受）；(b) S-01 no-listen 子项改标 **S-01 子项（MUST）**，并按 LEAD 2026-12-20 第三轮条件完成书面接受转 **DEFERRED**（不计 PASS、不混入 MUST 计数；S-01 主体 PASS 附注不变；条件=下一可行真机设备窗补证，含 0.2.2 正式发布前若有可行窗，状态页/交付清单明列未验）；(c) D-06 改为“run.log 首行与 result.json 两处自记一致（4DED…/232,854B/3,508 行）+ 当前脚本 F533…/3,638 行/242,955B 覆盖窗内实体 + cleanup-manual 注记”，不声称窗内文件可逐字节复核。第三轮独立复审 §3 改判 **G-03 PASS** | closed（第三轮 2026-12-20 改判 PASS） |
| ③ | D-06 注记 / 1752 cleanup 两非零探针 / 窗内文件表述 | 写入：`cleanupIssues=[]` 系旧脚本离线分支返回为空，不代表脚本执行设备收尾；收尾由 runner 手工补做（`cleanup-manual.log`）；`sdcard_xd_files exit=127`（命令引号）与 `media_rows exit=1` 两个非零探针如实记录，最终状态由其它回读行成立（pkg list 仅真实包 1.4.17/vc1041700、目录 total 0、xd-perm removed、桌面）；当前 F533 的 cleanup 误判已修（SelfTest 66/66），仅后续窗口用、不反推 1752；1132/1503/1528 回执附录注明来源=runner 回执/台账、引用行号系创建时快照口径、以哈希搜索为准；1155/1230 仅历史参考 | closed（文字更正；D-06 维持 PASS 附注记） |
| ④ | 构建可复现性（4D6F 当前树隔离构建非字节一致） | 写入 criteria §1/B-01、索引 §4.1：隔离重建 `A763CCF7894F1D2449B5C313B46371869768DB4B81F38F3AC43C36359BFBE4FF`/69,068,590B，较冻结 `4D6F0047…`/69,068,570B 大 20B；120 条目相同，仅 classes3/6/8/9.dex 布局不同；dexdump 归一化类/方法/字段/字符串标识集差异 0（4517/214/790/1734 项）；判为 dex 布局/构建缓存非字节确定性；debug 探针 APK 非逐字节可复现，以冻结哈希 `4D6F0047…`/`FFAE2F8D…` 为准，不声称可逐字节重建验签 | closed（注记） |
| ⑤ | 统计与权重按实 | MUST 28 = **27 PASS（含 H-04 PASS-with-deferral）/ 0 UNVERIFIED / 0 FAIL / 1 DEFERRED（A-04）**；另列 H-04 D1/D2 两项 DEFERRED 子项（不混入 MUST 计数）与 **S-01 no-listen MUST 子项 DEFERRED（LEAD 第三轮书面接受，不计 PASS）**；非 MUST = 1 UNVERIFIED（R-01）/ 1 N/A（G-02）；合计 27 PASS / 1 UNVERIFIED / 1 DEFERRED（A-04，另 H-04 2 子项 + S-01 子项）/ 1 N/A；MUST 权重 **70/72**、全部 **70/74**；有效 PASS 窗 8 个（1132/1155/1230/1503/1528/1647/1747/1752），1737 等失败/过程窗不计 PASS | closed（与第三轮报告及 criteria/索引口径一致） |
| ⑥ | 旧口径清理 | 旧统计口径、旧 G-03 状态、旧 H-04 整项状态口径、窗内文件可逐字节复核类旧表述、旧错误分支措辞与旧“§8 三条”措辞在三文件全文扫描 0 命中（范围：三文件全文；维度：字面量） | closed |

## 2. 未关闭项（不阻断 P1 条件完成）

- **H-04 D1/D2（DEFERRED；LEAD 2026-12-20 18:20 方案 B 书面接受）**：
  - D1：provider `UnsupportedOperationException→-3` catch 分支（`AndroidHostOps.openWriteSaf`/`deleteEntrySaf`）；D2：`deleteDocument=false` 且文档仍存在的复查（内存/树遍历）。
  - 条件=**P2 宿主侧 instrumented/unit 测试**（mock ContentResolver/DocumentsProvider 抛 UOE 或 delete 返回 false，覆盖 catch 映射与复查）+ **下一可行真机窗补证**；未关闭前保持 DEFERRED、不记 PASS。
- **S-01 no-listen MUST 子项（DEFERRED；LEAD 2026-12-20 第三轮条件完成书面接受）**：条件=下一可行真机设备窗补证（含 0.2.2 正式发布前若有可行窗）；不阻塞 P1 条件完成；须在状态页/交付清单明列未验；补证时抓 `/proc/<pid>/net/tcp` 等。S-01 主体仍 PASS（附注）。
- H-02 坏信封/密钥失效、R-01 设备并发/长稳/资源曲线保持 UNVERIFIED，均不属 MUST 计数。

## 3. 统计核对

| 项 | 值 |
|---|---|
| MUST 28 | 27 PASS（含 H-04 PASS-with-deferral）/ 0 UNVERIFIED / 0 FAIL / 1 DEFERRED（A-04）；另 H-04 D1/D2 2 项 DEFERRED 子项、S-01 no-listen MUST 子项 DEFERRED |
| 非 MUST 2 | 1 UNVERIFIED（R-01）/ 1 N/A（G-02） |
| 合计 | 27 PASS / 1 UNVERIFIED / 1 DEFERRED（A-04，另 H-04 2 子项 + S-01 子项）/ 1 N/A |
| 权重 | MUST 70/72；全部 70/74（仅 A-04 2 分未计入；H-04 按 LEAD 裁定计 PASS） |
| 有效 PASS 窗 | 8 个：1132/1155/1230/1503/1528/1647/1747/1752；1737 等失败/过程窗不计 PASS |
| 门槛 | 无条件 28/28 PASS 未达；条件通过门槛已达（第三轮报告 §7） |

## 4. 冻结声明与未改动范围

- **未改动**：代码、脚本、候选 APK（`4D6F0047…`、`FFAE2F8D…`）、清单、证据目录（1747/1752/1737）、复审报告；未开真机、未执行 adb/hdc、未占用通道。
- 1747：result=PASS，17 项主体成立，2 项 DEFERRED 子项见 criteria §5/§5.1；1752：result=PASS，两处自记 `4DEDE67C…`；窗内脚本实体已被当前 `F5337625…` 覆盖，收尾由 runner 手工补做（cleanup-manual.log，两非零探针已注记）。
- 构建：以冻结哈希为准；隔离重建 `A763CCF7…`/69,068,590B 与冻结差异已留档，不声称可逐字节重建验签。
- 禁用词自检：按任务给定 14 词表（字面量）扫描三文件全文，0 命中（范围：`p1-review-criteria.md`、`p1-evidence-index.md`、本文件全文；维度：字面量）。

## 5. 改动文件与 SHA-256

| 文件 | 行数 | 大小（bytes） | SHA-256 | 状态 |
|---|---:|---:|---|---|
| `mobile/docs/p1/p1-review-criteria.md` | 149 | 50,674 | `2D8B75DBE276D5800703B0A9199DC6D109E659E9E66D7D9EC54C00E4B622D9F4` | 已更新 |
| `mobile/docs/p1/p1-evidence-index.md` | 131 | 39,503 | `89FAEBA966BA7C57AEF6FF460CC954A20667D973018DFD1A9F838BB4349E1EBD` | 已更新 |
| `mobile/docs/p1/p1-review-round2-closure.md`（本文件；回填前版本） | 53 | 7,587 | `CCAB99DFD2558B88FC6435BD4837EC43E0F924183610782C9980BE59E818F69A` | 该哈希为回填前版本 SHA-256；回填后本文件 SHA 变化，新 SHA 由主会话回报/记录（自引用哈希不可自洽） |

## 6. 闭环状态汇总

- 二轮意见①–⑥：全部 **closed**（① H-04 方案 B 获 LEAD 18:20 书面接受；② G-03 第三轮改判 PASS；③ D-06 注记；④ 可复现性注记；⑤ 统计 27 PASS / 0 UNVERIFIED / 0 FAIL / 1 DEFERRED（A-04）+子项、70/72 & 70/74；⑥ 旧口径清理）。
- 附注（未关闭）：H-04 D1/D2 = DEFERRED，条件 P2 宿主侧 instrumented/unit 测试 + 下一可行真机窗；S-01 no-listen MUST 子项 = DEFERRED（LEAD 第三轮书面接受），条件下一可行真机窗并须在状态页/交付清单明列未验。
- **P1 条件完成（CONDITIONAL）**，不等于 0.2.2/XDownload 正式发布完成；冻结候选哈希 `FFAE2F8D…`/`4D6F0047…` 保持不变。
- 后续：W2b/SAF/真实发布材料按计划；P2 宿主侧测试与下一可行真机窗。

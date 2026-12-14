# XDownload v1.4.20 changelog 草稿（5/9 官网回写用）

> **口径说明（先读这条，否则会误判"漏发"）**：`git log --oneline v1.4.19..HEAD` 实测 **68 个提交**，而发布执行单里写的是"**≥9 个用户可感知提交**"——**两个数字都对，但不是同一件事**：
> - **68** = v1.4.19 发布之后的全部分提交（含重构、测试、文档、CI、注释级改动）；
> - **≥9 / 本稿 11 条** = 其中**用户可感知**的部分（安全/稳定/功能/工程各维度能写成 changelog 的）；
> - 本稿另列 **12 项"不宜公开"**（纯内部重构、测试基础设施、可能暴露攻击面的细节）。
> **因此"changelog 只有 11 条、git log 有 68 条"是正常且预期的**，不要据此认为漏发；若要逐条核对，见 §3 hash 对照表与 §4 不宜公开清单。

> 依据：`docs/release-v1420-执行单-20261214.md` §3（12 条 ←→ 提交对照）+ `git log --oneline v1.4.19..HEAD`（实测 **68 个提交、无 merge**）。
> 结构照 `website/changelog.html`：`<div class="release">` → `<h3>vX <span class="date">` → `<ul><li><b>标签</b>：…</li>` → 可选 `<p class="muted">已知限制：…</p>`，最新条目置顶，插入位=zh 页第 70 行 `<div class="release">` 之前。条目不含 hash、不含实现细节。
## 1. 中文条目（照抄进 website/changelog.html）
```html
<div class="release">
<h3>v1.4.20 <span class="date">2026-12-14</span></h3>
<ul>
<li><b>安全加固（订阅清单来源校验）</b>：.metalink/.meta4 清单里给出的下载地址与镜像地址，若指向本机、内网或局域网设备，一律拒绝，并在真正发起连接时再校验一次——导入别人给的清单不会反过来访问你所在的内网。</li>
<li><b>安全加固（日志脱敏）</b>：日志与错误信息只保留 RPC token 的前 4 位与长度，完整 token 不再落盘；贴日志求助不会再连 token 一起泄露。</li>
<li><b>稳定性（HLS 直播）</b>：直播任务「暂停后立刻继续」不再出现两条录制同时写分片记录、进度错乱或卡住不动的情况。</li>
<li><b>稳定性（暂停/继续并发）</b>：短时间反复暂停继续（含 BT 任务）不会再让两条流程同时跑同一个任务；BT 任务的落盘也走同一把锁。</li>
<li><b>稳定性（保存失败不再"假成功"）</b>：设置与任务列表写盘失败时保留待写标记，并在启动时明确提示配置处于降级状态；皮肤文件按实际写入字节计量并清理残留临时文件。</li>
<li><b>Metalink 支持</b>：可导入 .metalink / .meta4（含本地文件）——按优先级挑镜像、校验哈希；一个清单含多个文件时一次展开成多个任务；清单里的种子地址优先走 BT，失败自动回落直连。</li>
<li><b>BT tracker 体验</b>：自动合并多来源 tracker 并去重，按失败次数给 tracker 打分——连续失败的暂时移出，长期表现差的逐步降权，评分落盘、重启不丢。</li>
<li><b>磁力元数据缓存</b>：成功取到的种子信息缓存在本地，再次添加同一磁力直接复用、不必重新向网络索取；缓存损坏会自动重取。</li>
<li><b>皮肤包（.xtheme）</b>：新增皮肤包规范与一键安装/卸载；只接受白名单内的配置项、写入不越出主题目录，并校验皮肤包声明的适用版本。</li>
<li><b>WebUI 调试口</b>：新增 <code>--webui-dir</code>，可把界面指向本地目录改页面做调试；默认仍用内置页面，目录不合法直接报错而不是悄悄回退。</li>
<li><b>工程</b>：新增持续集成（每次提交自动构建、静态检查、单元测试、多语言与版本一致性检查）；正式包始终显示真实发布版本，且不再包含仅用于测试的回环开关。</li>
</ul>
<p class="muted">已知限制：清单里的镜像优先级与哈希校验只对清单声明本身生效，清单来源仍需你自行确认；tracker 评分要积累若干次成功/失败样本才收敛；<code>--webui-dir</code> 属调试入口，目录不合法会直接启动失败。</p>
</div>
```
## 2. English entries（对 en/changelog.html，同序同义）
```html
<div class="release">
<div class="release-head"><h2>v1.4.20</h2><span class="badge">Current stable</span><time datetime="2026-12-14">2026-12-14</time></div>
<h3>Security</h3>
<ul>
<li><strong>Feed source validation</strong>: download and mirror URLs declared inside a .metalink/.meta4 feed are rejected when they point at localhost, private or link-local ranges, and the check runs again when the connection is actually dialed — importing someone else's feed can no longer be used to reach hosts inside your network.</li>
<li><strong>Log redaction</strong>: logs and error messages keep only the first 4 characters and the length of the RPC token; the full token is never written to disk, so sharing logs no longer leaks it.</li>
</ul>
<h3>Stability</h3>
<ul>
<li><strong>HLS live pause → resume</strong>: resuming right after a pause no longer leaves two recording paths writing the same partial-segment state (wrong progress or a stuck task).</li>
<li><strong>Concurrent pause/resume</strong>: rapid pause/resume toggling (BT included) no longer starts two flows on one task; BT state persistence shares the same lock.</li>
<li><strong>Save failures are no longer silent</strong>: a failed state write keeps the dirty mark and startup states the config is degraded; theme files are measured by bytes actually written and leftover temp files are cleaned.</li>
</ul>
<h3>Features</h3>
<ul>
<li><strong>Metalink support</strong>: import .metalink/.meta4 (local files included) — mirrors ranked by priority, hashes verified; a multi-file feed expands into multiple tasks; torrent entries prefer BT metadata with automatic fallback to direct download.</li>
<li><strong>Tracker health</strong>: trackers from multiple sources are merged and de-duplicated, then scored by failures — consecutive failures drop out for a while and chronically poor ones are demoted progressively, with scores persisted across restarts.</li>
<li><strong>Magnet metadata cache</strong>: metadata fetched once is cached locally and reused when the same magnet is added again; corrupt cache entries are re-fetched.</li>
<li><strong>Theme packs (.xtheme)</strong>: new pack spec with one-click install/uninstall; only whitelisted keys are accepted, writes stay inside the theme directory, and the pack's declared compatible version is checked.</li>
<li><strong>WebUI debug folder</strong>: new <code>--webui-dir</code> points the UI at a local folder for page work; the built-in UI stays the default and an invalid folder fails loudly instead of silently falling back.</li>
</ul>
<h3>Engineering</h3>
<ul>
<li><strong>Continuous integration</strong>: every push now builds, runs static checks and unit tests, and verifies locale and version consistency; the shipped build always reports the real release version and no longer carries the test-only loopback switch.</li>
</ul>
</div>
```
## 3. hash 对照表（审计用）——合计：中文 **11 条（安2/稳3/功4/工1）**、英文 11 条、hash 对照 11 行
| # | 中文条目（组） | 来源 commit | 交付单原条 |
|---|---|---|---|
| 1 | 订阅清单来源校验（安） | 0cc162d | 3 |
| 2 | 日志脱敏（安） | 0444c31（+ cbcb260 边界注释） | 4 |
| 3 | HLS 直播暂停/继续（稳） | b8f39bd | 5 |
| 4 | 暂停继续并发 + BT 落盘同锁（稳） | 2a7b3fa（B-1/F2/F4） | 7 |
| 5 | 保存失败不再假成功 + 皮肤写盘计量（稳） | 9d9d9dc（+ 2a7b3fa 的 persist-degraded 暴露） | 6、7 |
| 6 | Metalink 支持（功） | 2d4fa51、c85389a | 1、2 |
| 7 | tracker 合并去重 + 健康度（功） | fd097ea | 8 |
| 8 | 磁力元数据缓存（功） | 5165443 | 9 |
| 9 | 皮肤包 .xtheme（功） | f796935 | 11 |
| 10 | WebUI 调试口 --webui-dir（功） | 8203d17 | 10 |
| 11 | CI + 版本显示真实 + 包内无测试开关（工） | da3e76b、2a7b3fa（F8 版本）、9c6a691 | 12（部分） |
## 4. 注意事项
1. **不建议写进用户 changelog（纯内部）**：`396606e` aria2 接管面自检/吞吐门禁、`3f141e2` hap-verify/xtheme-smoke 门禁、`9455431`+`6d4a518` mutation-check 变异抽验——内部质量闸与测试基础设施，用户无操作入口，写出来只暴露我方测试强度；`8494d59` go vet unsafeptr 清零属编译卫生，行为零变化。
2. **原第 12 条必须拆开**：交付单把 6 个 hash 塞成一条，只有"CI、版本号显示真实发布版本、正式包不含测试回环开关"对用户可感知（已提炼为第 11 条），其余内部件按第 1 点剔除。
3. **docs/口径类不进 changelog**：`2d291cf`（Tauri 口径）、`3c6c354`（复审报告）、`7fb97d6`/`99bfa34`/`e0bd600`/`985a7a1`（核实表与方案）、CH-D/RDP 执行单与发布脚本系列（`987381e`…`aef94fe`）均为内部流程。
4. **git log 与交付单的出入（以 git log 为准）**：68 个提交（2026-12-12 21:36 tag 之后）中交付单只覆盖 17 个 hash；另有 **3 个用户可感知提交未入单**，本稿未写进正文、**待 LEAD 裁定是否补条**：`0d321c1` RPC token 单源化（portable 与 `%APPDATA%` 两份 token 不一致导致的 `-32600 unauthorized` 已消除，启动日志与 401 都标明 token 来源/路径，官网 changelog 从未说明过此事）；`595b41b` 任务列表快照硬化（原子写 fsync、拒绝更高版本 schema、3 份有界备份回退）；`d45ed69` token 前缀日志行修复（此前打出 `%!(EXTRA)` 乱码）。若补入，建议列「稳定性（RPC 连接）」「稳定性（任务列表快照）」「工程（日志）」并各加一行 hash。
5. **安全条目尺度**：只写"指向本机/内网/链路本地的地址被拒绝 + 拨号层复验"与"token 只留前 4 位+长度"，**不写**变形 IP 归一化方式、清单/metaurl 的硬拒路径、DNS rebinding 的具体绕过面。
6. **en 页已严重落后**：`website/en/changelog.html` 最新条目仍是 **v1.2.6（2026-11-29）**，与 zh 页 v1.4.19 断层 20+ 版本；两页结构也不同（zh `div.release>h3+span.date`，en `div.release>div.release-head>h2+badge+time` 且带折叠脚本）。若 en 坚持沿用 Added/Changed/Fixed 三类，映射为 Features→Added、Security/Stability→Fixed、Engineering→Changed；**建议 LEAD 另立 en 补齐需求**，否则会出现"v1.4.20 → v1.2.6"的断层观感。
7. **5/9 还需同步的非条目项**：zh 页 `data-version`/`section-desc` 仍写 v1.4.19、en 页 badge 文案、`<title>`/canonical 与历史表三行（v1.4.20/v1.4.19/v1.4.18）；本稿只负责条目区。

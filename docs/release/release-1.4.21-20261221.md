# XDownload v1.4.21 正式发布记录（2026-12-21 23:29 开工，2026-12-22 00:2x 主体收口）

> 定位：**过渡版本——旧壳最小桥热修**（新增迁移入口 + W-19 任务导出桥）；Windows desktop 载体；Android r4 APK 仅真机确认材料，不随本次发布。完整新版 2.0 另行发布。
> 版本三元组：app=**v1.4.21** / SiteVersion=**1.5.22**（Z+1 单档，bump 无 --force）/ PrevAppVersion=**1.4.20**。
> 执行模式：run4 先例——构建+5/9+7/9~9/9 在开发机；2/9 冒烟+3/9 定稿+3b+5b+6/9 在 CH-D（LEAD 23:4x 批，台账有登记/释放行）。

## 预检（开工 23:29–23:33）
- 线上 latest.json=1.4.20（只读 HTTP）✓；无 go/gradle/cargo 冲突进程 ✓；tauri.conf.json=1.4.21 ✓
- WebUI dist 迁移入口：internal/webui/dist app.js「migrate」入口 + m.mig.* 四语言（en/ko/zh-CN/zh-TW 各 13 条）✓（r2 链已验，本次抽验留证）

## 构建（1.4.21 portable exe）
- 首建 23:33 exit 0（含全量 go test internal PASS）；发现 web\dist\index.html 三处 v1.4.19 陈旧串将挂 5b/9 → 修正后 **-SkipTests 重建 23:47**，embed 随之统一
- **最终产物**：`dist\v1.4.21\XDownload-1.4.21-portable.exe` **34,276,352 B**
  - **脱敏后哈希（=交付哈希）**：`158B7897A4BA1A76DAF5B71CB56F2ED01D6ED1F32919B52A4D13282369AB3348`
  - **未脱敏中间件哈希：与上同值**（首次构建 7078094D… 因版本串修正已作废；重建件复扫 0 残留、无需改写 → 脱敏前后字节相同）
- 脱敏门禁：工作区根 `scripts\check-desensitize.ps1`（brief 所指 scripts/desensitize-exe.ps1 在本仓不存在，1.4.20 执行单同口径用此门禁）`CONTROL 'MZ'=76 ok / MUST-ZERO HITS=0 / VERDICT PASS / exit 0`（含 <LOCAL_USER>/deepseek-harness/default-workspace/<LOCAL_HOME>/<LOCAL_DRIVE>\dev/.cargo 双编码）

## 九节点逐节点
| 节点 | 结果 | 证据 |
|---|---|---|
| 1/9 凭据预检 | 开发机 GitHub/Gitee 凭据可用（8/9 用）；CH-D BLOCKED（设计内） | release-log |
| 2/9 冒烟门禁 | **PASS（真实执行，CH-D -SmokeOnTestMachine）**：单进程+16800 监听+WebUI 200；另 exe `-version` 回读 **v1.4.21** exit=0（主窗链路经 WebUI 探测证实） | CH-D rel-run.log |
| 3/9 资产定稿 | CH-D：白名单校验→SHA256SUMS 终算→重签 .sig（哈希=构建侧 7a99002F…，确定性 Ed25519 复签一致）→归档 软件端\v1.4.21\产物 | CH-D rel-run.log |
| 3b/9 证据硬闸 | CH-D EVIDENCE=OK；开发机部署前复核 FAIL 唯一项=线上 OTA 未推进 → **GATE=WARN(ota-pending)** 语义成立（RLog 留痕精确串） | rel-1421-evidence-pre7.log |
| 4/9 OTA 清单 | dist\v1.4.21\latest.json sha256=158b7897a4ba… url=官网直链 | latest.json |
| 5/9 官网回写 | version.txt=v1.4.21；bump-site-version 1.5.21→1.5.22；五下载页/中英首页版本串+卡片+SHA 示例；历史表 1.4.21/1.4.20/1.4.19；changelog.html **最小增补 v1.4.21 段**（未碰其它段落） | website diff |
| 5b/9 version-sync | PASS（tauri/index/app.js/latest.json/5 下载页全 1.4.21） | release-log |
| 6/9 官网门禁-Local | PASS（G1–G6 全绿，G5=三行） | release-log |
| 7/9 官网部署 | deploy-website -Force exit=0（远端备份→上传→regen-ota Manifest+Ed25519→线上 check 已返回 v1.4.21 sig 验证通过）；**修正**：website\versions\latest.json 本地陈旧(1.4.19)曾短暂覆盖线上(原 1.4.20)，即时用 dist 定稿件修复并复验 | rel-1421-deploy.log |
| 7/9 线上门禁 | **Remote PASS**（G1-R~G9 全绿；G8 OTA check v1.4.21+sha 匹配+直链 206） | release-log |
| 7b/9 发布后复验 | **EVIDENCE=OK**；BASELINE-OK=4 / NOT-BASELINE=0 / rebuilt-after-release=0（GitHub api 此刻不可达→BASELINE 降级本地 SUMS 裁决，8/9 后可复核 digest） | rel-1421-evidence-7b.log |
| 8/9 双仓 Release | **完成（LEAD 批方案 A 变体一）**：干净树（gitee 43ef9cb 基线）白名单拷入变更件 1566（内容级过滤剔含本机路径件 390）+ 剔除既有公开件 87 → 全载荷 11 模式扫描 **0 命中**留证；commit 095d824 push main 双端 + tag v1.4.21（peel=095d824）双端核对一致；GitHub Release id=491509483 / Gitee Release id=1491337 各 4 附件 201；**GitHub digest 复核 4/4 match**（rel-1421-evidence-final.log：BASELINE-OK=4 / NOT-BASELINE=0 / rebuilt=0，EVIDENCE=OK） | rel-1421-evidence-final.log |
| 9/9 需求池回写 | pool-close exit=0（R-20261212-006/R-20261213-009/R-20261213-010 共 3 条 → 完成发布 v1.4.21） | release-log |

## 8/9 执行记录（方案 A 变体一）
- 主仓直推阻断依据：本地未推 22 commits，175 文件含本机路径串（<LOCAL_USER>=130 等，0 密钥泄露）→ 不直推
- 干净树：临时克隆 gitee 基线 43ef9cb → git diff HEAD vs 主仓 FETCH_HEAD 变更 1956 件 → 内容级扫描白名单 1566 件拷入、390 件剔除、87 个既有公开件（旧版含路径）删除 → 全载荷复扫 0 命中 → commit 095d824 → push main+tag 双端 → 双 Release + 附件 + digest 复核
- 临时干净树已清理；website stash（rel-1421）未随本次 push，发布回读稳定后另行评审合并

## 发布后线上回读（五要素，2026-12-22 00:2x 实测）
1. `https://xdownload.cn/versions/latest.json` version=**1.4.21** + sha256=158B7897…（sig 在位且=latest.signature=本地 .sig，三方一致）✓
2. `downloads/XDownload-1.4.21-portable.exe` HTTP 200，size=34,276,352（=脱敏后哈希对应字节）✓
3. `changelog.html` HTTP 200 且含 **v1.4.21 段** ✓
4. `version.txt`=**v1.4.21** ✓
5. OTA check（api.xdownload.cn）返回 **1.4.21** + sha-match=True + 直链 206 ✓（regen-ota 线上 sig 验签通过）

## 回滚点
- 官网：服务器 `/www/wwwroot/xdownload.cn/` 内被覆盖文件逐件 `*.bak-202612220006`（实测在位：version.txt / versions/latest.json / changelog.html 等 10 件）
- OTA 网关：releases/versions/latest.json 部署前件同批备份；旧版 1.4.20 exe 仍在 downloads/ 与双仓 Release
- 本地：dist\v1.4.21 与 软件端\v1.4.21 定稿件在树；git 未推未改历史

## 红线遵守
- 桌面端 exe 本机零运行（冒烟全在 CH-D）；真机零操作；官网/OTA 域名外零外发（GitHub API 因网络不可达仅降级留痕）；git 零 push
- CH-D 收尾：XD-1421/zip/smoke-tmp/xd-fix 全 0、xd-procs=0、**残留 private.key=0**（另清除上棒遗留 XD-REL-v1420 暂存目录含同一签名私钥）；台账已追加释放行
- website 既有 2.0 段与 changelog UX WIP（他人未提交改动）已 `git stash`（stash 名 rel-1421）剥离，不随本次发布上线；发布后未自动 pop（待 LEAD/后续会话裁定合并）

## 产物索引
- exe：dist\v1.4.21\XDownload-1.4.21-portable.exe（34,276,352B，sha=158B7897…）
- sig：7A99002FB583B58F39D749AAB9C58DBC9FA49C18279ACF9AE583AE7B6B4A6DCD
- latest.json：647956350B2DED66A61BF63166E879D11E41BA56AD06DD83BF1D4B4F9C453F17
- SHA256SUMS.txt：B0F1FCF7002701DA75F20DB49BDFB6B72741CDEB641EB68AAC0BA6B319EFCBCE
- 日志：scripts/release-log.md（[CH-D] 段 + 开发机段）；docs 上级 ../rel-1421-*.log 四件

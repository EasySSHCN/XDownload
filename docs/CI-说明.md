# CI 说明（ci.yml / release.yml）

> 一句话边界：**CI = 只读预检；发布 = 本地 `scripts/release.ps1`（人工、单实例、禁自动重试）。**
> 落地日期 2026-12-13（核实表 H-31/H-110：仓库此前无任何 workflow）。

## 1. 两个 workflow 各干什么

| 文件 | 触发 | 做什么 | 绝不做什么 |
|---|---|---|---|
| `.github/workflows/ci.yml` | `push` → `main`、`pull_request` | 构建校验 → 静态检查 → `go test` → i18n 键位 → 版本号四线同步 | 发布、调用 `release.ps1`、用 secrets |
| `.github/workflows/release.yml` | **仅** `workflow_dispatch`（`version` + `confirm` 必须 = `PUBLISH`） | `go test` → 本机构建产物 → `perf-gate.ps1`（说明性）→ `smoke-gate.ps1`（硬） | scp/上传、建 Release、推 tag、改 `latest.json`/`version.txt`、部署官网、回写需求池 |

**为什么不让 CI 发布**：发布是 9 步人工流程（冒烟 → 证据门禁 → 归档 → 官网部署 → 发布后复验 `EVIDENCE=OK` → 双仓 Release → 池回写），带 `EVIDENCE=OK`/`BASELINE-OK` 机读标记与"发布时刻"回读判据；一旦 CI 也能发布，就出现**两套发布入口**，哈希/清单/双仓附件必然对不上（见手册 §13 与 AGENTS.md 构建链坑位「可信度原则」）。

## 2. 本地复现（与 CI 同口径）

```powershell
$env:CGO_ENABLED = '0'          # 仓库构建脚本同样强制置 0；Windows 默认 1 且无 gcc → 报 cgo gcc not found
go build ./...
go vet -unsafeptr=false ./...   # 必需参数：internal/ui 的 Win32 句柄转换令 unsafeptr 分析器 10 条误报
go test ./... -count=1
node scripts/i18n-check.js      # 期望 `i18n check OK`
$v = (Get-Content website/version.txt -Raw).Trim() -replace '^v',''
pwsh scripts/check-version-sync.ps1 -Version $v   # 必须传裸版本号，传 v1.4.19 会误判
```

## 3. 已知待补 / 结构性缺口（不得当作既有能力）

- `go vet ./...`（全分析器）在基线即 exit 1：`internal/ui` 10 条 `possible misuse of unsafe.Pointer`；CI 用 `-unsafeptr=false` 绕开，**代码侧待修**。
- `go test ./...` 存在 Windows 抖动：`internal/core/scheduler` 的 `TestSchedulerHLSPauseResume` 偶发 `.part` 文件占用 FAIL，单跑 PASS；**不加重试**。
- `release.yml` 的 `perf-gate` 为**说明性**步，两条实测原因：①APK/HAP 在 `.gitignore` 内（第 39/43 行）、runner 无 NDK/DevEco → 必报 `MISSING`；②**即便产物齐，基线本就 FAIL**：2026-12-13 实测 `startup_ms=1288>500`、`rss_resident_mb=84.1>50`（与手册 §13 一致）。硬判据与"超限说明"仍归本地 `perf-gate.ps1` + `release.ps1`。
- 冒烟门禁需 exe 与桌面会话；CI 仅 Windows 单 exe 链路，Android/鸿蒙真机判据（手册 §13）仍须通道与真机，CI 不替代。

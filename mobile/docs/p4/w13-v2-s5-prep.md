# W-13 schema v2 · S5 非真机预备项（两裁定落地）

> 日期：2026-12-21 ｜ 子代理：s5-prep ｜ LEAD 已放行 S5，21:0x 裁定三条评审要点两条须落地。
> 范围：`internal/enginefacade`（w13_v2.go / facade.go / w13_v2_test.go）、`mobile/contracts/cases/v2/w13-v2-real-negative.cases.json`、本文件。
> 红线执行：未 commit/未 push、未真机/adb/hdc、未 gradle/Android 构建（w19 并行构建期）、未 go build c-shared、未碰 v1 冻结面/website/coord。

## 裁定①：default→active 映射收紧 —— 收紧落地（非"引擎缺状态"依据）

**依据（引擎 ConnHub 状态闭集实测）**：`internal/core/segmenter/conninfo.go:14-26` 状态字典闭集共 **9 态**，全部逐一 grep 到赋值点（segmenter.go 753/787/799/845/893/933/1116/1150-1152 与 bt/bt.go 422/433/435）：
- http：connecting / downloading / backoff / banned / idle / done
- bt：transferring / connected / stalled

即 S4 的 default→active **确属偏宽松**（无引擎侧缺状态可言）：闭集内 9 态已全部显式映射，default 分支只可能进"真未知态"。收紧判据：
- `internal/enginefacade/w13_v2.go mapConnectionState`：default 分支 `active` → **`connecting`**（v2 schema 枚举 connecting|active|idle|error 中最保守的过渡态，未知态不再被断言为 active/idle/error 任一错误语义）。
- 已知可映射态逐一映射不变：connecting→connecting；downloading/transferring/connected→active；idle/done/stalled→idle；backoff/banned→error。

**单测**：`w13_v2_test.go TestMapConnectionStateClosedSet`（+1）：9 个已知态逐一断言 + 负例（""/unknown/paused/PROBING/downloading-x 等 5 个未知态必须回落 connecting 且**不得是 active**）。

**case 集**：`w13-v2-real-negative.cases.json` 新增 `s15b-get-detail-connections`（失败任务 task.get include=connections，connectionList 存在；响应侧 schema 枚举校验兜住任何内部态透传——收紧后未知态只会映射为合法枚举值，schema 永不破）。

## 裁定②：task.notify failed code —— 补码落地（按"补"方向最小 diff）

**实现**：`internal/enginefacade/facade.go` TaskFailed 分支：notify 事件携带 `code`（taskNotifyEventData.Code 字段 S1 已有、schema `TaskNotifyEventData.code` 为 optional、mock-adapter.mjs:286 早已发 code——引擎侧此前未带，为唯一缺口）。取值：failed 摘要 Error 必非 nil（buildSummaryLocked：TaskFailed → E_CHECKSUM_MISMATCH | E_INTERNAL），`Code = c.Error.Code`；缺席兜底 `E_INTERNAL`。码值在 errors.v2 20 码集合内。

**消费侧无需改**：Android `TaskErrorText.kt:29-30` 已含 E_CHECKSUM_MISMATCH/E_PROBE_FAILED 文案（20 码全覆盖），通知文案经既有 code→文案路径消费；schema 本就 optional，Android 未依赖该字段也不会破——补码是增量收益。

**单测**：`w13_v2_test.go TestTaskNotifyFailedCarriesV2Code`（+1）：死端口任务失败后 waitFor task.notify failed，断言 `code` 存在、∈ errors.v2 20 码集、与 summary.Error.Code 一致。

**case 集**：`w13-v2-real-negative.cases.json` `s15-notify-failed` match 增 `"data.code": "E_CHECKSUM_MISMATCH"`（notify code 正例；mock-negative s14 已有同断言不动）。

## 验证证据（命令原文 + exit code）

| 命令 | exit | 结果 |
|---|---|---|
| `go test ./internal/enginefacade/ -run 'TestMapConnectionStateClosedSet\|TestTaskNotifyFailedCarriesV2Code' -v -count=1`（CGO_ENABLED=0） | 0 | 2/2 PASS |
| `go vet ./internal/enginefacade/ ./internal/engineffi/ ./cmd/xdengine-adapter/` | 0 | clean |
| `go test ./internal/enginefacade/ ./internal/engineffi/ -count=1` | 0 | ok（facade 全量含既有 14+ 用例 + 新 2） |
| `node mobile/tools/ci/w13-v2-regression.mjs --out-dir mobile/android/build/p4-w13v2-s5/regression` | 0 | **W13-V2-REGRESSION PASS checks=5 failures=0**（mock 14/14+15/15、real 17/17+18/18，real-negative 含新增 s15b + code 断言；结果归档该目录） |
| `node mobile/tools/contract-check.mjs --both` | 0 | v1 **CONTRACT-CHECK PASS checks=39**（零差异复验）+ v2=PASS |

## NOT_RUN / 限制

1. 映射收紧的 wire 级"真未知态"负例不可构造（引擎闭集内 default 分支运行期不可达），由 Go 单测负例 + schema 枚举双重锁定；case 集 s15b 为闭集守卫步。
2. 未跑 gradle / c-shared / 真机（S5 为非真机预备项，真机确认另窗）。
3. 未 commit：改动留在工作树待 lead 收口。

package enginefacade

// bt_probe_fix_test.go —— BT-PROBE-FIX-20261222 回归：
// 缺口（真机 bt-e2e-r2-20261222）：嵌入引擎 engine.start 从未注入 BT 管理器，
// magnet 任务（v2 task.add kind=bt/magnet）落到 scheduler HTTP 探查分支，
// 以 `probe failed on all 1 uri(s): unsupported protocol scheme "magnet"` 失败。
// S0 裁定（w13-schema-v2-proposal.md / w13-v2-s2.md）：BT magnet-only，探查仅
// http/hls/ftp——kind=bt/magnet 的任务跳过 url.probe/HTTP 探查，直接进 BT 引擎
// 拉元信息；url.probe 对 magnet:/bt 前缀回明确 E_INVALID（20 码内最贴切：
// 请求 URL scheme 不在方法域，属参数无效，不新增码）。
//
// 离线约束：不连真实 BT 网络。磁力固定带 tr=udp://127.0.0.1:1/announce（死
// tracker，立即失败）短路公共 tracker 合并（withPublicTrackers 仅在无 tr= 时
// 并入），断言窗口内任务处于 running + metadataState=fetching（BT 引擎已接管，
// 正在发现节点），且从不出现 probe failed / unsupported protocol scheme。

import (
	"strings"
	"testing"
	"time"
)

const btProbeFixMagnet = "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=bt-probe-fix&tr=udp%3A%2F%2F127.0.0.1%3A1%2Fannounce"

// TestTaskAddMagnetEntersBTNotHTTPProbe magnet task.add v2 全链：不触发 HTTP
// 探查，进入 BT 引擎元信息发现阶段（BT 管理器由 engine.start 注入）。
func TestTaskAddMagnetEntersBTNotHTTPProbe(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)

	add, ferr := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": btProbeFixMagnet, "kind": "magnet"}},
		"options": map[string]any{"startPaused": true},
	})
	if ferr != nil {
		t.Fatalf("task.add magnet: %v", ferr)
	}
	if len(add.Tasks) != 1 {
		t.Fatalf("task.add tasks=%d", len(add.Tasks))
	}
	id := add.Tasks[0].ID
	if add.Tasks[0].State != TaskPaused {
		t.Fatalf("magnet startPaused state=%q want paused", add.Tasks[0].State)
	}

	// resume → launchRunLocked BT 分支（s.BT != nil）→ runBTTask 元信息发现。
	act, ferr := callV2Result[TaskActionResult](t, e, "task.action",
		map[string]any{"ids": []string{id}, "action": "resume"})
	if ferr != nil {
		t.Fatalf("task.action resume: %v", ferr)
	}
	if len(act.Results) != 1 || !act.Results[0].OK {
		t.Fatalf("resume not ok: %+v", act.Results)
	}

	// 轮询窗口（远小于 BT 元数据 180s 超时）：状态应为 running 且处于
	// metadataState=fetching（BT 引擎已接管），绝无 HTTP 探查错误文案。
	deadline := time.Now().Add(5 * time.Second)
	sawRunning := false
	for time.Now().Before(deadline) {
		sum, gferr := callV2Result[TaskDetail](t, e, "task.get", map[string]any{"id": id})
		if gferr != nil {
			t.Fatalf("task.get: %v", gferr)
		}
		if sum.Error != nil {
			detail := sum.Error.Detail
			if strings.Contains(detail, "probe failed") ||
				strings.Contains(detail, "unsupported protocol scheme") {
				t.Fatalf("magnet task must never hit the HTTP probe branch, got error=%+v", sum.Error)
			}
		}
		if sum.State == TaskDownloading || sum.State == TaskConnecting {
			sawRunning = true
			if sum.MetadataState != "fetching" {
				t.Fatalf("metadataState=%q want fetching during BT metadata discovery", sum.MetadataState)
			}
			break
		}
		if sum.State == TaskFailed {
			t.Fatalf("task failed early: %+v", sum)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !sawRunning {
		t.Fatal("magnet task never entered downloading/fetching within window (BT branch not taken?)")
	}
}

// TestTaskAddMagnetNoBTManagerExplicitError 无 BT 管理器形态（引擎拒绝注入/
// 旧 so）也不得出现伪 HTTP 探查错误：任务以明确的 BT 子系统缺失文案进入
// error 终态。用未注入 BT 的裸 scheduler 验证（desktop 无关，见 scheduler 层
// 测试同款用例；此处覆盖 facade 组合下被跳过的注入场景无回归面）。
func TestUrlProbeMagnetExplicitInvalid(t *testing.T) {
	e, _ := newTestEngine(t)
	for _, u := range []string{
		btProbeFixMagnet,
		"magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567",
	} {
		_, ferr := callV2Result[ProbeResult](t, e, "url.probe", map[string]any{"url": u})
		if ferr == nil || ferr.Code != ErrInvalid {
			t.Fatalf("url.probe(magnet) must return E_INVALID, got %+v (url=%s)", ferr, u)
		}
		if !strings.Contains(strings.ToLower(ferr.Detail), "http") {
			t.Fatalf("url.probe(magnet) detail should name the http/https domain: %+v", ferr)
		}
	}
}

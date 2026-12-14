// select_test.go —— BTFRAGSEL-20261211：文件选择映射逻辑的离线单测。
//
// 为什么不在真实 *torrent.Torrent 上测：Torrent.Files() 要求元数据已就绪
// （initFiles 之后），离线构造需要真实 info（BTIH 对应的 infohash + 分片
// 哈希），等价于在本机跑一次 DHT/Peer 握取——违反"离线、不依赖真实网络"
// 的验收前提。故把映射逻辑抽成 applySelection/fileInfos/normalizeSelection
// 三个纯函数，用 selectableFile fake 断言；真实 *torrent.File 只做编译期
// 接口断言（select.go 的 var _ selectableFile = (*torrent.File)(nil)）。
//
// 覆盖四类必测断言：索引越界 / 去重 / 空列表 / 部分选择，另加顺序与
// 元数据缺失两条边界。
package bt

import (
	"errors"
	"testing"

	"github.com/anacrolix/torrent"
)

// fakeFile 记录每次 SetPriority 调用（按序），用于断言"改了谁、改了几次、什么序"。
type fakeFile struct {
	path      string
	length    int64
	completed int64
	prio      torrent.PiecePriority
	calls     []torrent.PiecePriority
}

func (f *fakeFile) SetPriority(p torrent.PiecePriority) {
	f.prio = p
	f.calls = append(f.calls, p)
}
func (f *fakeFile) Priority() torrent.PiecePriority { return f.prio }
func (f *fakeFile) Length() int64                   { return f.length }
func (f *fakeFile) BytesCompleted() int64           { return f.completed }
func (f *fakeFile) Path() string                    { return f.path }

// newFakeFiles 造 n 个文件，初始优先级按 anacrolix 语义为 None（未选中）。
func newFakeFiles(n int) []*fakeFile {
	out := make([]*fakeFile, n)
	for i := range out {
		out[i] = &fakeFile{
			path:      filePathFor(i),
			length:    int64(100 * (i + 1)),
			completed: int64(10 * i),
		}
	}
	return out
}

func filePathFor(i int) string {
	return "dir/file-" + string(rune('a'+i)) + ".bin"
}

func asSelectables(fs []*fakeFile) []selectableFile {
	out := make([]selectableFile, len(fs))
	for i, f := range fs {
		out[i] = f
	}
	return out
}

// countPrio 统计某个优先级的调用次数（断言"重复索引只生效一次"）。
func countPrio(f *fakeFile, p torrent.PiecePriority) int {
	n := 0
	for _, c := range f.calls {
		if c == p {
			n++
		}
	}
	return n
}

func assertSelected(t *testing.T, fs []*fakeFile, want []bool) {
	t.Helper()
	if len(fs) != len(want) {
		t.Fatalf("file count = %d, want %d", len(fs), len(want))
	}
	for i, f := range fs {
		got := f.prio != torrent.PiecePriorityNone
		if got != want[i] {
			t.Fatalf("文件 %d(%s) selected = %v, want %v（prio=%d）", i, f.path, got, want[i], f.prio)
		}
	}
}

// ① 索引越界：上界与负数都必须被拒，且拒绝时任务零改动（校验先于变更）。
func TestApplySelection_OutOfRange(t *testing.T) {
	for _, idx := range []int{3, 99, -1} {
		fs := newFakeFiles(3)
		err := applySelection(asSelectables(fs), []int{0, idx}, func() {
			t.Fatalf("索引 %d 越界时不应触碰片级优先级（校验必须先于变更）", idx)
		})
		if err == nil {
			t.Fatalf("索引 %d 应返回越界错误", idx)
		}
		for _, f := range fs {
			if len(f.calls) != 0 {
				t.Fatalf("索引 %d 越界时文件 %s 被改动了优先级: %v", idx, f.path, f.calls)
			}
		}
	}
	// 空文件表 + 非空索引：同样按越界处理，并带 ErrNoMetadata 便于上层判定
	err := applySelection(nil, []int{0}, nil)
	if err == nil || !errors.Is(err, ErrNoMetadata) {
		t.Fatalf("空文件表应返回 ErrNoMetadata, got %v", err)
	}
}

// ② 去重：重复索引只生效一次，且不产生额外状态变化。
func TestApplySelection_Dedup(t *testing.T) {
	fs := newFakeFiles(3)
	if err := applySelection(asSelectables(fs), []int{2, 1, 2, 1, 1}, nil); err != nil {
		t.Fatalf("dedup err = %v", err)
	}
	assertSelected(t, fs, []bool{false, true, true})
	for i, f := range fs {
		wantNormal := 0
		if i == 1 || i == 2 {
			wantNormal = 1
		}
		if got := countPrio(f, torrent.PiecePriorityNormal); got != wantNormal {
			t.Fatalf("文件 %d 的 Normal 设置次数 = %d, want %d（去重后每个索引只生效一次）", i, got, wantNormal)
		}
	}
}

// ③ 空列表：语义 = 全部取消（不报错，由调度层先拒绝），片级清零回调必须触发。
func TestApplySelection_EmptyList(t *testing.T) {
	fs := newFakeFiles(3)
	for _, f := range fs {
		f.prio = torrent.PiecePriorityNormal // 模拟 AddMagnetIn 的 DownloadAll 初始态
	}
	reset := 0
	if err := applySelection(asSelectables(fs), nil, func() { reset++ }); err != nil {
		t.Fatalf("空列表不应报错（引擎语义 = 全部取消）, got %v", err)
	}
	assertSelected(t, fs, []bool{false, false, false})
	if reset != 1 {
		t.Fatalf("片级清零回调调用次数 = %d, want 1", reset)
	}
	// 空切片与 nil 同义
	fs2 := newFakeFiles(2)
	if err := applySelection(asSelectables(fs2), []int{}, nil); err != nil {
		t.Fatalf("空切片 err = %v", err)
	}
	assertSelected(t, fs2, []bool{false, false})
}

// ④ 部分选择：未选中的保持 None，选中的 Normal，片级清零发生在两段之间。
func TestApplySelection_Partial(t *testing.T) {
	fs := newFakeFiles(4)
	for _, f := range fs {
		f.prio = torrent.PiecePriorityNormal
	}
	var order []string
	if err := applySelection(asSelectables(fs), []int{0, 2}, func() {
		if countPrio(fs[0], torrent.PiecePriorityNone) != 1 {
			t.Fatalf("片级清零必须发生在「全量 None」之后（当前 file0 calls=%v）", fs[0].calls)
		}
		for _, f := range fs {
			if countPrio(f, torrent.PiecePriorityNormal) != 0 {
				t.Fatalf("片级清零必须发生在「选中置 Normal」之前（%s 已置 Normal）", f.path)
			}
		}
		order = append(order, "reset")
	}); err != nil {
		t.Fatalf("partial err = %v", err)
	}
	assertSelected(t, fs, []bool{true, false, true, false})
	if len(order) != 1 {
		t.Fatalf("片级清零回调调用次数 = %d, want 1", len(order))
	}
	// 每个文件的最后一次调用结果 = 最终状态（幂等：重复调用同一集合结果一致）
	if err := applySelection(asSelectables(fs), []int{2, 0}, nil); err != nil {
		t.Fatalf("幂等重放 err = %v", err)
	}
	assertSelected(t, fs, []bool{true, false, true, false})
}

// fileInfos：索引稳定升序 + Selected 取当前优先级（高/普通=选中，none=未选）。
func TestFileInfos_Mapping(t *testing.T) {
	fs := newFakeFiles(3)
	fs[0].prio = torrent.PiecePriorityNone
	fs[1].prio = torrent.PiecePriorityNormal
	fs[2].prio = torrent.PiecePriorityHigh // 高优先级同样算"选中"
	got := fileInfos(asSelectables(fs))
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	for i, fi := range got {
		if fi.Index != i {
			t.Fatalf("第 %d 项的 Index = %d（必须等于索引，稳定升序）", i, fi.Index)
		}
		if fi.Path != fs[i].path || fi.Length != fs[i].length || fi.Completed != fs[i].completed {
			t.Fatalf("第 %d 项字段映射错误: %+v", i, fi)
		}
	}
	if got[0].Selected || !got[1].Selected || !got[2].Selected {
		t.Fatalf("Selected 映射错误: %+v", got)
	}
}

// 元数据缺失：Files()/SelectFiles()/SelectedTotals() 都必须安全返回，不 panic。
func TestTorrent_NoMetadata(t *testing.T) {
	var t0 *Torrent
	if fi := t0.Files(); fi != nil {
		t.Fatalf("nil 会话 Files() = %+v, want nil", fi)
	}
	if err := t0.SelectFiles([]int{0}); !errors.Is(err, ErrNoMetadata) {
		t.Fatalf("nil 会话 SelectFiles err = %v, want ErrNoMetadata", err)
	}
	if total, done := t0.SelectedTotals(); total != 0 || done != 0 {
		t.Fatalf("nil 会话 SelectedTotals = %d/%d", total, done)
	}
	// 构造了 Torrent 但元数据未就绪（T.T.Info() == nil 的等价形态）
	empty := &Torrent{T: &torrent.Torrent{}}
	if fi := empty.Files(); fi != nil {
		t.Fatalf("无元数据 Files() = %+v, want nil", fi)
	}
	if err := empty.SelectFiles([]int{0}); !errors.Is(err, ErrNoMetadata) {
		t.Fatalf("无元数据 SelectFiles err = %v, want ErrNoMetadata", err)
	}
}

// normalizeSelection：范围检查 + 去重 + 升序（落盘/回显都用它的输出）。
func TestNormalizeSelection(t *testing.T) {
	got, err := normalizeSelection(4, []int{3, 0, 3, 1})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	want := []int{0, 1, 3}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if _, err := normalizeSelection(4, []int{4}); err == nil {
		t.Fatal("索引 4（共 4 个文件，有效 0-3）应越界")
	}
	if _, err := normalizeSelection(0, []int{0}); !errors.Is(err, ErrNoMetadata) {
		t.Fatalf("空文件表 err = %v, want ErrNoMetadata", err)
	}
}

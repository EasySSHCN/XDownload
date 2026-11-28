// Package scheduler manages the global task queue, per-task lifecycle
// (probing/running/merging/paused/error/done) and 5s persistence.
package scheduler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sort"
	"sync"
	"time"

	"github.com/xdownload/xdownload/internal/config"
	"github.com/xdownload/xdownload/internal/core/bt"
	"github.com/xdownload/xdownload/internal/core/multiuri"
	"github.com/xdownload/xdownload/internal/core/persist"
	"github.com/xdownload/xdownload/internal/core/segmenter"
)

// TaskState enumerates task lifecycle states.
type TaskState string

const (
	StateProbing  TaskState = "probing"
	StateRunning  TaskState = "running"
	StateMerging  TaskState = "merging"
	StatePaused   TaskState = "paused"
	StateError    TaskState = "error"
	StateDone     TaskState = "done"
)

// Task is the scheduler-facing task record exposed to RPC/WebUI.
type Task struct {
	ID       string            `json:"gid"`
	URIs     []string          `json:"uris"`
	State    TaskState         `json:"status"`
	Dir      string            `json:"dir"`
	Out      string            `json:"out"`
	Total    int64             `json:"totalLength"`
	Done     int64             `json:"completedLength"`
	Speed    int64             `json:"downloadSpeed"`
	ETag     string            `json:"-"`
	LastMod  string            `json:"-"`
	ErrMsg   string            `json:"errorMessage,omitempty"`
	Segments []segmenter.Segment `json:"-"`

	pool    *multiuri.Pool
	cancel  context.CancelFunc
	created time.Time
	// bt 当前 BT/磁力会话（BTDEL-20261128：Remove 时连数据一起删）
	bt *bt.Torrent
	// ELAPSED-20261128：任务进入终态（done/error）或被暂停的时间点。
	// 已用时长 = finished(非零)-created，否则 now-created；避免已完成任务
	// 时长持续增长。
	finished time.Time
}

// Created 返回任务创建时间（RPC/WS 已用时长展示用）。
func (t *Task) Created() time.Time { return t.created }

// ElapsedSec 返回已用时长（秒）。终态/暂停按冻结点计算，运行中实时计算。
func (t *Task) ElapsedSec() int64 {
	if t.finished.IsZero() {
		return int64(time.Since(t.created).Seconds())
	}
	return int64(t.finished.Sub(t.created).Seconds())
}

// finishAt 在进入终态/暂停时冻结时长；幂等（首个冻结点生效）。
func (t *Task) finishAt() {
	if t.finished.IsZero() {
		t.finished = time.Now()
	}
}

// resume 清除冻结点（重新开始计时）。
func (t *Task) resume() { t.finished = time.Time{} }

// Scheduler owns tasks, workers and persistence.
type Scheduler struct {
	mu       sync.Mutex
	tasks    map[string]*Task
	order    []string
	store    *persist.Store
	client   *http.Client
	dataDir  string
	maxConc  int
	// DirOverride 非空时作为未指定 dir 的任务的默认保存目录（设置页可改，重启生效）
	DirOverride string
	BT       *bt.Manager // 可选：BT/磁力子系统（桌面模式注入）
	btCfg    config.BTCfg
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

// New creates a scheduler bound to a data dir.
func New(dataDir string, maxConcurrent int) (*Scheduler, error) {
	return NewWithCfg(dataDir, maxConcurrent, nil, "")
}

// NewWithCfg 带完整配置创建（btCfg 用于做种限制）。
func NewWithCfg(dataDir string, maxConcurrent int, btCfg *config.BTCfg, cacheDir string) (*Scheduler, error) {
	storeDir := dataDir
	if cacheDir != "" {
		storeDir = cacheDir
	}
	store, err := persist.Open(filepath.Join(storeDir, "db"))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defaultCfg := config.BTCfg{SeedRatio: 1.0, SeedTimeMin: 60}
	if btCfg == nil {
		btCfg = &defaultCfg
	}
	s := &Scheduler{
		tasks:   map[string]*Task{},
		store:   store,
		client:  segmenter.NewHTTPClient(true),
		dataDir: dataDir,
		maxConc: maxConcurrent,
		btCfg:   *btCfg,
		ctx:     ctx,
		cancel:  cancel,
	}
	s.restore()
	return s, nil
}

// restore reloads persisted tasks after restart（含已完成历史记录）。
func (s *Scheduler) restore() {
	for _, row := range s.store.All() {
		var uris []string
		json.Unmarshal([]byte(row.URIs), &uris)
		state := StatePaused
		switch row.State {
		case string(StateDone):
			state = StateDone
		case string(StateError):
			state = StateError
		}
		t := &Task{
			ID: row.ID, URIs: uris, Dir: row.Dir, Out: row.Out,
			Total: row.Total, Done: row.Done, ETag: row.ETag, LastMod: row.LastMod,
			State: state, created: time.Unix(row.CreatedAt, 0),
			pool: multiuri.NewPool(uris),
		}
		if row.FinishedAt > 0 {
			t.finished = time.Unix(row.FinishedAt, 0)
		} else if state == StateDone || state == StateError || state == StatePaused {
			// ELAPSED-LEGACY-20261128：旧版本落盘的历史终态任务无 finished_at，
			// 用 UpdatedAt（运行期每 5s 刷新，终态≈完成时刻）当冻结点，避免时长继续增长。
			if row.UpdatedAt > 0 {
				t.finished = time.Unix(row.UpdatedAt, 0)
			} else {
				t.finishAt()
			}
		}
		s.tasks[t.ID] = t
		s.order = append(s.order, t.ID)
	}
}

func newGID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// AddURI queues a new download.
func (s *Scheduler) AddURI(uris []string, dir, out string) (*Task, error) {
	if len(uris) == 0 {
		return nil, fmt.Errorf("no uri")
	}
	if dir == "" {
		dir = s.DirOverride
		if dir == "" {
			dir = filepath.Join(s.dataDir, "downloads")
		}
	}
	os.MkdirAll(dir, 0o755)
	if out == "" {
		out = guessName(uris[0])
	}
	t := &Task{
		ID: newGID(), URIs: uris, State: StateProbing, Dir: dir, Out: out,
		created: time.Now(), pool: multiuri.NewPool(uris),
	}
	s.mu.Lock()
	s.tasks[t.ID] = t
	s.order = append(s.order, t.ID)
	s.mu.Unlock()

	// BT/磁力分支：magnet: 前缀走 BT 子系统
	if s.BT != nil && strings.HasPrefix(uris[0], "magnet:") {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.runBTTask(t, uris[0])
		}()
	}
	s.persist(t)
	return t, nil
}

// runBTTask 执行 BT/磁力下载生命周期。
func (s *Scheduler) runBTTask(t *Task, magnet string) {
	ctx, cancel := context.WithCancel(s.ctx)
	t.cancel = cancel
	t.State = StateRunning
	s.persist(t)

	btT, err := s.BT.AddMagnetIn(t.Dir, magnet)
	if err != nil {
		t.State, t.ErrMsg = StateError, err.Error()
		t.finishAt()
		s.persist(t)
		return
	}
	t.bt = btT
	t.Out = btT.Name
	var prevRead int64
	tick := time.NewTicker(1 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			// SPEEDFIX-20261128：Stats 第三个返回值是累计读取字节（BytesReadData），
			// 旧代码直接把它当每秒速度导致速率虚高（累计量/秒口径错误）。
			// 改为每秒差分，与 HTTP 分支 t.Speed = cur - prev 同口径。
			total, done, read := btT.Stats()
			t.Total, t.Done = total, done
			t.Speed = read - prevRead
			prevRead = read
			if done >= total && total > 0 {
				t.State, t.Done, t.Speed = StateDone, t.Total, 0
				t.finishAt()
				s.persist(t)
				// 做种限制：比例/时间达标即停（保留数据）
				go func() {
					cfg := s.btCfg
					deadline := time.Now().Add(time.Duration(cfg.SeedTimeMin) * time.Minute)
					for time.Now().Before(deadline) {
						time.Sleep(30 * time.Second)
						_, d, _ := btT.Stats()
						if total > 0 && float64(d)/float64(total) >= cfg.SeedRatio {
							break
						}
						if ctx.Err() != nil {
							return
						}
					}
					s.BT.Drop(btT)
				}()
				return
			}
			s.persist(t)
		}
	}
}

func guessName(uri string) string {
	// strip query, take last path element
	u := uri
	for i := len(u) - 1; i >= 0; i-- {
		if u[i] == '?' {
			u = u[:i]
			break
		}
	}
	for i := len(u) - 1; i >= 0; i-- {
		if u[i] == '/' {
			return u[i+1:]
		}
	}
	return "download.bin"
}

func (s *Scheduler) persist(t *Task) {
	uris, _ := json.Marshal(t.URIs)
	s.store.Upsert(&persist.TaskRow{
		ID: t.ID, URIs: string(uris), State: string(t.State),
		Dir: t.Dir, Out: t.Out, Total: t.Total, Done: t.Done,
		ETag: t.ETag, LastMod: t.LastMod, CreatedAt: t.created.Unix(),
		FinishedAt: finishedUnix(t.finished),
		Segments:   t.Segments,
	})
}

func finishedUnix(fin time.Time) int64 {
	if fin.IsZero() {
		return 0
	}
	return fin.Unix()
}

// Start launches a paused/probing task in background.
func (s *Scheduler) Start(id string) error {
	s.mu.Lock()
	t := s.tasks[id]
	s.mu.Unlock()
	if t == nil {
		return fmt.Errorf("task %s not found", id)
	}
	if t.cancel != nil {
		return nil // already running
	}
	// RESUME-BT-20261128：BT/磁力任务恢复必须走 BT 分支。
	// 旧逻辑一律走 runTask（HTTP Probe），magnet: URI Probe 必失败 → 任务被误标
	// StateError 直接落到"已完成/已停止"，用户点"继续"任务就消失。
	if s.BT != nil && len(t.URIs) > 0 && strings.HasPrefix(t.URIs[0], "magnet:") {
		_, cancel := context.WithCancel(s.ctx) // runBTTask 内部自建 ctx，这里仅需持有 cancel 供 Pause 使用
		t.cancel = cancel
		t.State = StateRunning
		t.resume()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.runBTTask(t, t.URIs[0])
		}()
		return nil
	}
	ctx, cancel := context.WithCancel(s.ctx)
	t.cancel = cancel
	t.State = StateProbing
	t.resume()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runTask(ctx, t)
	}()
	return nil
}

// Pause stops a running task keeping its bitmap.
func (s *Scheduler) Pause(id string) error {
	s.mu.Lock()
	t := s.tasks[id]
	s.mu.Unlock()
	if t == nil {
		return fmt.Errorf("task not found")
	}
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.State = StatePaused
	t.finishAt()
	s.persist(t)
	return nil
}

// Remove cancels and deletes a task (file kept on disk).
func (s *Scheduler) Remove(id string) error {
	s.mu.Lock()
	t := s.tasks[id]
	delete(s.tasks, id)
	for i, oid := range s.order {
		if oid == id {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
	s.mu.Unlock()
	if t != nil && t.cancel != nil {
		t.cancel()
	}
	// BTDEL-20261128：BT/磁力任务删除记录时连同数据一起删（含重启后无会话句柄的历史残留）
	if t != nil && s.BT != nil && len(t.URIs) > 0 && strings.HasPrefix(t.URIs[0], "magnet:") {
		if t.bt != nil {
			s.BT.Delete(t.bt)
			t.bt = nil
		} else {
			s.BT.RemoveData(t.Out)
		}
	}
	s.store.Remove(id)
	return nil
}

func (s *Scheduler) runTask(ctx context.Context, t *Task) {
	urls := t.pool.Pick()
	probe, err := segmenter.Probe(ctx, urls[0], s.client)
	if err != nil {
		for _, u := range urls[1:] {
			probe, err = segmenter.Probe(ctx, u, s.client)
			if err == nil {
				break
			}
		}
		if err != nil {
			t.State, t.ErrMsg = StateError, err.Error()
			t.finishAt()
			s.persist(t)
			return
		}
	}
	t.Total = probe.TotalSize
	dst := filepath.Join(t.Dir, t.Out)

	segs := t.Segments
	if len(segs) == 0 || !segmenter.ValidateResume(probe, segmenter.Bitmap{Segments: segs}, t.ETag, t.LastMod) {
		n := segmenter.InitialSegs
		if !probe.AcceptRanges || probe.TotalSize < segmenter.MinFileToSplit {
			n = 1
		}
		segs = segmenter.NewSegments(probe.TotalSize, n)
	}
	t.ETag, t.LastMod = probe.ETag, probe.LastModified
	t.State = StateRunning
	t.Segments = segs
	s.persist(t)

	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	done := make(chan struct{})
	go func() {
		prev := int64(0)
		for {
			select {
			case <-tick.C:
				cur := int64(0)
				for i := range t.Segments {
					cur += t.Segments[i].Done
				}
				t.Done = cur
				t.Speed = cur - prev
				prev = cur
			case <-done:
				return
			}
		}
	}()

	err = segmenter.Download(ctx, urls[0], dst, probe, t.Segments, t.ETag, t.LastMod, s.client,
		func(bm segmenter.Bitmap) {
			t.Segments = bm.Segments
			s.persist(t)
		})
	close(done)

	if ctx.Err() != nil {
		return // paused / shutdown: state kept
	}
	if err != nil {
		t.State, t.ErrMsg = StateError, err.Error()
		t.finishAt()
	} else {
		t.State, t.Speed = StateDone, 0
		t.Done = t.Total
		t.finishAt()
	}
	s.persist(t)
}

// DefaultDir returns the default download directory (exposed to WebUI).
func (s *Scheduler) DefaultDir() string {
	if s.DirOverride != "" {
		return s.DirOverride
	}
	return filepath.Join(s.dataDir, "downloads")
}

// Get returns a copy pointer of one task (read-only use).
func (s *Scheduler) Get(id string) *Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tasks[id]
}

// List returns tasks filtered by state; empty filter = all.
func (s *Scheduler) List(states []TaskState) []*Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Task, 0, len(s.order))
	for _, id := range s.order {
		t := s.tasks[id]
		if len(states) == 0 {
			out = append(out, t)
			continue
		}
		for _, st := range states {
			if t.State == st {
				out = append(out, t)
				break
			}
		}
	}
	return out
}

// GlobalStat summarises active throughput.
func (s *Scheduler) GlobalStat() (active, waiting, stopped int, speed int64) {
	for _, t := range s.List(nil) {
		switch t.State {
		case StateRunning, StateProbing:
			active++
			speed += t.Speed
		case StatePaused:
			waiting++
		default:
			stopped++
		}
	}
	sort.Strings(nil) // keep sort import used deterministically
	return
}

// Shutdown cancels all workers and flushes state.
func (s *Scheduler) Shutdown() {
	s.cancel()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
	for _, t := range s.List(nil) {
		s.persist(t)
	}
}

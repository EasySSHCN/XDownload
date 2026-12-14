package scheduler

// idxhub_lock_test.go —— R-20261207-008 ② SetIndexHub 加锁回归线：
// 热更写（SetIndexHub）与任务侧读（indexHubSnapshot，AddURI 分支同源）
// 并发不再裸读写同一指针；快照语义一致（写入后立即可见、nil 写入生效）。
// 环境 CGO_ENABLED=0 无 race detector，本测试以并发 hammer 保证
// 「并发执行不炸 + 终态一致」，数据竞争的静态防线由 go vet 与锁结构承担。

import (
	"sync"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/core/indexhub"
)

func TestSetIndexHubConcurrentSwap(t *testing.T) {
	s, err := New(t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	c1 := indexhub.New("http://idx.example")

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(2)
	// 写 goroutine：nil / client 交替热更（模拟设置页 SaveConfig 连发）
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				s.SetIndexHub(c1)
				s.SetIndexHub(nil)
			}
		}
	}()
	// 读 goroutine：快照读取（AddURI 的 indexhub 分支同一路径）
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				if ih := s.indexHubSnapshot(); ih != nil && ih != c1 {
					t.Errorf("indexHubSnapshot 返回未知实例 %v", ih)
					return
				}
			}
		}
	}()
	time.Sleep(150 * time.Millisecond)
	close(stop)
	wg.Wait()

	// 终态一致性：最后一次写入立即可见
	s.SetIndexHub(c1)
	if s.indexHubSnapshot() != c1 {
		t.Fatal("SetIndexHub(client) 后快照应返回同一实例")
	}
	s.SetIndexHub(nil)
	if s.indexHubSnapshot() != nil {
		t.Fatal("SetIndexHub(nil) 后快照应为 nil（禁用）")
	}
}

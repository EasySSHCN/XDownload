package rpc

import (
	"os"
	"testing"
)

// SEC-20261213：本包 metalink 用例用 httptest（127.0.0.1）提供清单与镜像，
// 因此测试进程内放开**回环**判定；私网（10/8、192.168/16、169.254/16）与
// 全部变形地址的严格判定见 metalink/guard_test.go，接入面见
// scheduler/scheduler_metalink_ssrf_test.go。
//
// RV-20261213（复审 P3）：原来这里用 `init(){ metalink.SetTestAllowLoopback(true) }`
// 打开开关——那是 metalink 包的**导出符号**，会随发布二进制发出去，已删除。
// 现改为在 m.Run() 之前设置环境变量 XD_TEST_ALLOW_LOOPBACK=1，并依赖
// metalink 包的第二个闸门 testing.Testing()：该值由 cmd/link 的
// `-X testing.testBinary` 设定，go test 二进制恒为 "1"、go build 产物恒为 "0"，
// 所以生产进程即使被设了同名环境变量也不会放开回环。
func TestMain(m *testing.M) {
	if err := os.Setenv("XD_TEST_ALLOW_LOOPBACK", "1"); err != nil {
		panic("设置测试回环开关失败: " + err.Error())
	}
	os.Exit(m.Run())
}

// Package natp 实现 P6 NATP（R-20261129-013）：BT UPnP 端口映射与 NAT 类型简化探测。
//
// 设计原则：纯增强、零依赖化 —— 任何失败（无 UPnP 路由器、探测超时、网络不可用）
// 都静默降级为仅留日志的 Unknown/失败结果，绝不影响 BT 主功能与既有下载链路。
//
// ① 端口映射：基于 anacrolix/upnp（go-upnp 系实现，已在依赖树内，零新增依赖），
//
//	为 BT listenPort 做 TCP+UDP 双协议映射；
//
// ② NAT 探测：手写 RFC 5389 轻量 STUN Binding（XOR-MAPPED-ADDRESS），
//
//	3s 超时，结果枚举 直连(direct)/受限(restricted)/未知(unknown)。
package natp

import (
	"fmt"
	"log"
	"net"
	"time"

	alog "github.com/anacrolix/log"
	"github.com/anacrolix/upnp"
)

// Status NAT/连接状态枚举（UI 展示用）。
type Status string

const (
	// StatusDirect 直连：UPnP 映射成功、公网直连或锥形 NAT（可被动连接）。
	StatusDirect Status = "direct"
	// StatusRestricted 受限：对称/端口受限 NAT，被动连接受限。
	StatusRestricted Status = "restricted"
	// StatusUnknown 未知：探测失败、无网络或超时（静默降级态）。
	StatusUnknown Status = "unknown"
)

// Result 一次 NAT 增强的只读快照（RPC/UI 展示）。
type Result struct {
	Mapped     bool   `json:"mapped"`               // UPnP 映射是否成功
	MappedPort int    `json:"mappedPort,omitempty"` // 映射后的外部端口
	ExternalIP string `json:"externalIp,omitempty"` // 路由器公网 IP（可得时）
	NAT        Status `json:"nat"`                  // 直连/受限/未知
	Detail     string `json:"detail,omitempty"`     // 失败/细节说明（日志）
}

// String 便于日志输出。
func (r Result) String() string {
	if r.Mapped {
		return fmt.Sprintf("nat=%s upnp=ok extPort=%d extIp=%s", r.NAT, r.MappedPort, r.ExternalIP)
	}
	return fmt.Sprintf("nat=%s upnp=off %s", r.NAT, r.Detail)
}

// Mapper UPnP 网关抽象（真实实现 = anacrolix/upnp Device；测试用 mock 注入）。
type Mapper interface {
	AddPortMapping(protocol upnp.Protocol, internalPort, externalPort int, description string, duration time.Duration) (int, error)
	GetExternalIPAddress() (net.IP, error)
}

// DiscoverFunc 网关发现函数（测试可替换；生产走 anacrolix/upnp SSDP 发现）。
var DiscoverFunc = func(timeout time.Duration) []Mapper {
	devs := upnp.Discover(0, timeout, alog.Default)
	out := make([]Mapper, 0, len(devs))
	for _, d := range devs {
		out = append(out, d)
	}
	return out
}

const (
	discoverTimeout = 3 * time.Second // SSDP 发现窗口
	mapDuration     = 24 * time.Hour  // 映射租约（会话内足够，重启后重映射）
)

// MapPort 为 BT 监听端口做 UPnP TCP+UDP 映射。
// 找不到网关或全部失败时返回 err（调用方静默降级，仅留日志）。
func MapPort(port int) (Result, error) {
	if port <= 0 {
		return Result{}, fmt.Errorf("invalid port %d", port)
	}
	devs := DiscoverFunc(discoverTimeout)
	if len(devs) == 0 {
		return Result{}, fmt.Errorf("no UPnP gateway found")
	}
	var lastErr error
	for _, d := range devs {
		res := Result{}
		ok := true
		for _, proto := range []upnp.Protocol{upnp.TCP, upnp.UDP} {
			if _, err := d.AddPortMapping(proto, port, port, "XDownload BT", mapDuration); err != nil {
				lastErr = err
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		res.Mapped, res.MappedPort = true, port
		if ip, err := d.GetExternalIPAddress(); err == nil && ip != nil {
			res.ExternalIP = ip.String()
		}
		return res, nil
	}
	if lastErr != nil {
		return Result{}, fmt.Errorf("UPnP mapping failed: %w", lastErr)
	}
	return Result{}, fmt.Errorf("no UPnP gateway accepted mapping")
}

// probeFn NAT 探测入口（测试可替换为桩函数）。
var probeFn = Probe

// Enhance NATP 总入口：UPnP 映射（可关）+ NAT 类型探测，返回最终快照。
// upnpEnabled=false 时跳过映射只做探测；探测/映射任何失败都降级为 Unknown。
func Enhance(port int, upnpEnabled bool) Result {
	res := Result{NAT: StatusUnknown}
	if upnpEnabled && port > 0 {
		m, err := MapPort(port)
		if err == nil {
			res.Mapped, res.MappedPort, res.ExternalIP = m.Mapped, m.MappedPort, m.ExternalIP
			log.Printf("[natp] UPnP mapped port %d (ext %s)", m.MappedPort, m.ExternalIP)
		} else {
			// 静默降级：仅留日志，不影响 BT 功能
			res.Detail = "upnp: " + err.Error()
			log.Printf("[natp] UPnP mapping failed (silent degrade): %v", err)
		}
	}
	nat := StatusUnknown
	func() {
		defer func() { // 探测器内任何异常兜底为 Unknown
			if recover() != nil {
				nat = StatusUnknown
			}
		}()
		nat = probeFn()
	}()
	// 合并策略：映射成功或探测到锥形/公网 → 直连；否则沿用探测结果。
	if res.Mapped || nat == StatusDirect {
		res.NAT = StatusDirect
	} else {
		res.NAT = nat
	}
	if !res.Mapped && res.Detail == "" {
		res.Detail = string(nat)
	}
	return res
}

// nat.go P6 NATP：NAT 类型简化探测。
// 手写 RFC 5389 STUN Binding（仅解析 XOR-MAPPED-ADDRESS / MAPPED-ADDRESS），
// 单次查询 3s 超时，双服务器采样判定 直连/受限/未知。零第三方依赖。
package natp

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"time"
)

// stunServers 公网 STUN 采样服务器（双样本判定对称/锥形）。
var stunServers = []string{
	"stun.l.google.com:19302",
	"stun1.l.google.com:19302",
}

const stunTimeout = 3 * time.Second // 需求约定超时

const (
	stunMagic     = 0x2112A442
	attrMapped    = 0x0001
	attrXorMapped = 0x0020
)

// stunResult 单次 STUN 查询观测到的外部端点。
type stunResult struct {
	ip   net.IP
	port int
}

// queryStun 向一个 STUN 服务器发送 Binding Request 并解析外部映射地址。
// 失败/超时返回 ok=false（静默降级）。
func queryStun(server string, timeout time.Duration) (stunResult, bool) {
	d := net.Dialer{Timeout: timeout}
	conn, err := d.Dial("udp4", server)
	if err != nil {
		return stunResult{}, false
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return stunResult{}, false
	}

	// 20 字节固定头：type=0x0001 Binding Request, len=0, magic, txid(12)
	req := make([]byte, 20)
	binary.BigEndian.PutUint16(req[0:2], 0x0001)
	binary.BigEndian.PutUint32(req[4:8], stunMagic)
	if _, err := rand.Read(req[8:20]); err != nil {
		return stunResult{}, false
	}
	if _, err := conn.Write(req); err != nil {
		return stunResult{}, false
	}
	buf := make([]byte, 2048)
	n, err := conn.Read(buf)
	if err != nil || n < 20 {
		return stunResult{}, false
	}
	return parseStunResponse(buf[:n])
}

// parseStunResponse 解析 Binding Response 中的 XOR-MAPPED-ADDRESS /
// MAPPED-ADDRESS 属性（IPv4）。
func parseStunResponse(msg []byte) (stunResult, bool) {
	if len(msg) < 20 {
		return stunResult{}, false
	}
	msgType := binary.BigEndian.Uint16(msg[0:2])
	if msgType != 0x0101 { // Binding Success Response
		return stunResult{}, false
	}
	msgLen := int(binary.BigEndian.Uint16(msg[2:4]))
	if 20+msgLen > len(msg) {
		msgLen = len(msg) - 20
	}
	off := 20
	for off+4 <= 20+msgLen {
		attrType := binary.BigEndian.Uint16(msg[off : off+2])
		attrLen := int(binary.BigEndian.Uint16(msg[off+2 : off+4]))
		body := msg[off+4 : min(off+4+attrLen, len(msg))]
		if r, ok := parseAddressAttr(attrType, body); ok {
			return r, true
		}
		off += 4 + attrLen + ((4 - attrLen%4) % 4) // 4 字节对齐
	}
	return stunResult{}, false
}

// parseAddressAttr 解析单个地址属性体：1 字节保留 + 1 字节族 + 2 字节端口 + 4 字节 IP。
func parseAddressAttr(attrType uint16, body []byte) (stunResult, bool) {
	if len(body) < 8 || body[1] != 0x01 { // 仅 IPv4
		return stunResult{}, false
	}
	port := int(binary.BigEndian.Uint16(body[2:4]))
	ip := make(net.IP, 4)
	copy(ip, body[4:8])
	if attrType == attrXorMapped {
		port ^= stunMagic >> 16
		cookie := make([]byte, 4)
		binary.BigEndian.PutUint32(cookie, stunMagic)
		for i := 0; i < 4; i++ {
			ip[i] ^= cookie[i]
		}
	} else if attrType != attrMapped {
		return stunResult{}, false
	}
	return stunResult{ip: ip, port: port}, true
}

// outboundLocalIP 经一次 UDP 连接（不发包）获取默认路由的本机出口地址。
func outboundLocalIP() (net.IP, error) {
	conn, err := net.Dial("udp4", "8.8.8.8:80")
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	la, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || la.IP == nil {
		return nil, fmt.Errorf("no local udp addr")
	}
	return la.IP, nil
}

// isPublic 判断是否公网 IPv4（排除私网/回环/链路本地）。
func isPublic(ip net.IP) bool {
	return ip != nil && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified()
}

// Probe NAT 类型简化探测：
//   - 双服务器外部映射一致 → 锥形 NAT → 直连（可被动连接）；
//   - 双样本映射不一致（端点相关）→ 对称型 → 受限；
//   - 外部地址=本机出口地址且为公网 → 真公网直连；
//   - 任一失败/超时 → 未知。
func Probe() Status {
	a, okA := queryStun(stunServers[0], stunTimeout)
	b, okB := queryStun(stunServers[1], stunTimeout)
	if !okA && !okB {
		return StatusUnknown
	}
	// 公网回环判定：观测到的外部地址即本机公网出口 → 直连
	if ip, err := outboundLocalIP(); err == nil {
		r := a
		if !okA {
			r = b
		}
		if isPublic(r.ip) && r.ip.Equal(ip) {
			return StatusDirect
		}
	}
	if okA && okB {
		if a.ip.Equal(b.ip) && a.port == b.port {
			return StatusDirect // 锥形 NAT，映射稳定
		}
		return StatusRestricted // 端点相关/对称型映射
	}
	return StatusUnknown // 仅单样本成功，证据不足
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

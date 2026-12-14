// natp_test.go P6 NATP 单测：用 mock Mapper / 桩探测验证映射调用逻辑，
// 不依赖真实路由器与外网（R-20261129-013 验收要求）。
package natp

import (
	"encoding/binary"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/anacrolix/upnp"
)

// mockMapper 可编程的 UPnP 网关桩。
type mockMapper struct {
	failTCP bool
	failUDP bool
	extIP   net.IP

	calls []upnp.Protocol // 记录 AddPortMapping 调用协议顺序
}

func (m *mockMapper) AddPortMapping(p upnp.Protocol, internalPort, externalPort int, desc string, dur time.Duration) (int, error) {
	if p == upnp.TCP && m.failTCP {
		return 0, errors.New("tcp refused")
	}
	if p == upnp.UDP && m.failUDP {
		return 0, errors.New("udp refused")
	}
	m.calls = append(m.calls, p)
	return externalPort, nil
}

func (m *mockMapper) GetExternalIPAddress() (net.IP, error) {
	if m.extIP == nil {
		return nil, errors.New("no ext ip")
	}
	return m.extIP, nil
}

func setDiscover(t *testing.T, devs []Mapper) {
	t.Helper()
	old := DiscoverFunc
	DiscoverFunc = func(time.Duration) []Mapper { return devs }
	t.Cleanup(func() { DiscoverFunc = old })
}

func TestMapPortSuccess(t *testing.T) {
	m := &mockMapper{extIP: net.IPv4(203, 0, 113, 7).To4()}
	setDiscover(t, []Mapper{m})
	res, err := MapPort(21301)
	if err != nil {
		t.Fatalf("expect success, got %v", err)
	}
	if !res.Mapped || res.MappedPort != 21301 || res.ExternalIP != "203.0.113.7" {
		t.Fatalf("bad result: %+v", res)
	}
	// TCP 与 UDP 都必须尝试映射
	if len(m.calls) != 2 || m.calls[0] != upnp.TCP || m.calls[1] != upnp.UDP {
		t.Fatalf("expect TCP+UDP mapping calls, got %v", m.calls)
	}
}

func TestMapPortNoGateway(t *testing.T) {
	setDiscover(t, nil)
	res, err := MapPort(21301)
	if err == nil {
		t.Fatal("expect error when no gateway")
	}
	if res.Mapped {
		t.Fatalf("expect unmapped, got %+v", res)
	}
}

func TestMapPortGatewayRefused(t *testing.T) {
	m := &mockMapper{failTCP: true}
	setDiscover(t, []Mapper{m})
	res, err := MapPort(21301)
	if err == nil {
		t.Fatal("expect error when gateway refuses TCP")
	}
	if res.Mapped {
		t.Fatalf("expect unmapped, got %+v", res)
	}
}

func TestMapPortInvalidPort(t *testing.T) {
	setDiscover(t, []Mapper{&mockMapper{}})
	if _, err := MapPort(0); err == nil {
		t.Fatal("expect error for port 0")
	}
}

func TestEnhanceUpnpMappedForcesDirect(t *testing.T) {
	setDiscover(t, []Mapper{&mockMapper{extIP: net.IPv4(198, 51, 100, 1).To4()}})
	old := probeFn
	probeFn = func() Status { return StatusRestricted } // 探测受限，但映射成功 → 直连
	defer func() { probeFn = old }()
	res := Enhance(21301, true)
	if res.NAT != StatusDirect || !res.Mapped || res.MappedPort != 21301 {
		t.Fatalf("expect direct+mapped, got %+v", res)
	}
}

func TestEnhanceUpnpDisabledSkipsMapping(t *testing.T) {
	m := &mockMapper{}
	setDiscover(t, []Mapper{m})
	old := probeFn
	probeFn = func() Status { return StatusUnknown }
	defer func() { probeFn = old }()
	res := Enhance(21301, false)
	if res.Mapped || len(m.calls) != 0 {
		t.Fatalf("expect no mapping when disabled, got %+v", res)
	}
	if res.NAT != StatusUnknown {
		t.Fatalf("expect unknown nat, got %+v", res)
	}
}

func TestEnhanceSilentDegradeOnUpnpFailure(t *testing.T) {
	setDiscover(t, []Mapper{&mockMapper{failTCP: true, failUDP: true}})
	old := probeFn
	probeFn = func() Status { return StatusDirect }
	defer func() { probeFn = old }()
	res := Enhance(21301, true) // 映射失败但探测直连 → 直连（BT 不受影响）
	if res.Mapped {
		t.Fatalf("expect unmapped, got %+v", res)
	}
	if res.NAT != StatusDirect {
		t.Fatalf("expect direct from probe fallback, got %+v", res)
	}
}

func TestParseStunResponseXorMapped(t *testing.T) {
	// 构造 Binding Success Response：头 20B + XOR-MAPPED-ADDRESS 属性
	// 密文 = 明文 XOR magic cookie（203.0.113.7 / 45678）
	want := net.IPv4(203, 0, 113, 7).To4()
	cookie := make([]byte, 4)
	binary.BigEndian.PutUint32(cookie, stunMagic)
	ip := [4]byte{}
	for i := range ip {
		ip[i] = want[i] ^ cookie[i]
	}
	msg := make([]byte, 20+12)
	binary.BigEndian.PutUint16(msg[0:2], 0x0101)
	binary.BigEndian.PutUint16(msg[2:4], 12)
	binary.BigEndian.PutUint32(msg[4:8], stunMagic)
	off := 20
	binary.BigEndian.PutUint16(msg[off:off+2], attrXorMapped)
	binary.BigEndian.PutUint16(msg[off+2:off+4], 8)
	body := msg[off+4 : off+12]
	body[0] = 0
	body[1] = 0x01
	binary.BigEndian.PutUint16(body[2:4], uint16(45678^(stunMagic>>16)))
	copy(body[4:8], ip[:])
	r, ok := parseStunResponse(msg)
	if !ok {
		t.Fatal("expect parse ok")
	}
	if !r.ip.Equal(want) || r.port != 45678 {
		t.Fatalf("expect %v:45678, got %v:%d", want, r.ip, r.port)
	}
}

func TestParseStunResponseMappedPlain(t *testing.T) {
	msg := make([]byte, 20+12)
	binary.BigEndian.PutUint16(msg[0:2], 0x0101)
	binary.BigEndian.PutUint16(msg[2:4], 12)
	binary.BigEndian.PutUint32(msg[4:8], stunMagic)
	off := 20
	binary.BigEndian.PutUint16(msg[off:off+2], attrMapped)
	binary.BigEndian.PutUint16(msg[off+2:off+4], 8)
	body := msg[off+4 : off+12]
	body[1] = 0x01
	binary.BigEndian.PutUint16(body[2:4], 6881)
	copy(body[4:8], net.IPv4(1, 2, 3, 4).To4())
	r, ok := parseStunResponse(msg)
	if !ok || !r.ip.Equal(net.IPv4(1, 2, 3, 4).To4()) || r.port != 6881 {
		t.Fatalf("bad parse: ok=%v %+v", ok, r)
	}
}

func TestParseStunResponseGarbage(t *testing.T) {
	if _, ok := parseStunResponse([]byte{0, 1, 2}); ok {
		t.Fatal("expect fail on short msg")
	}
	bad := make([]byte, 24)
	binary.BigEndian.PutUint16(bad[0:2], 0x0111) // 非成功响应
	if _, ok := parseStunResponse(bad); ok {
		t.Fatal("expect fail on non-response type")
	}
}

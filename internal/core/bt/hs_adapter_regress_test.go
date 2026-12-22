package bt

// hs_matrix_test.go 追加（HS-ADAPTER-20261222）：diag3「HANDSHAKE-ERR=EOF
// (while reading)」机制回归——seedbox 收到握手但 infohash 未加载（unloaded
// torrent）时主动关闭连接 ⇒ 拨号侧读应答 EOF。本测锁死该机制：错配 ih 的
// 明文握手必须得到 EOF（而非应答或挂起），并证明匹配 ih 可得正常应答。

import (
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
)

// hsStartSeed 起一个 seedbox 口径做种客户端，返回监听地址与 infohash。
func hsStartSeed(t *testing.T) (string, [20]byte) {
	t.Helper()
	dir := t.TempDir()
	payload := filepath.Join(dir, "btdemo.bin")
	if err := os.WriteFile(payload, bytes.Repeat([]byte{7}, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := hsSeedboxCfg(t, dir, false)
	cli, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.Close() })
	mi := hsBuildMetaInfo(t, payload)
	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err != nil {
		t.Fatal(err)
	}
	tr, _, err := cli.AddTorrentSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.VerifyData(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-tr.GotInfo():
	case <-time.After(15 * time.Second):
		t.Fatal("seed not ready in 15s")
	}
	return hsWaitListen(t, cli), mi.HashInfoBytes()
}

// hsPlainHandshake 发送 68 字节明文 BT 握手并读应答。
func hsPlainHandshake(t *testing.T, listen string, ih [20]byte, peerID string) ([]byte, error) {
	t.Helper()
	conn, err := net.DialTimeout("tcp4", listen, 5*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	hs := make([]byte, 68)
	hs[0] = 19
	copy(hs[1:], "BitTorrent protocol")
	copy(hs[28:], ih[:])
	copy(hs[48:], peerID)
	if _, err := conn.Write(hs); err != nil {
		t.Fatalf("write handshake: %v", err)
	}
	reply := make([]byte, 68)
	n, rerr := readFull(conn, reply)
	if rerr == nil {
		return reply[:n], nil
	}
	return reply[:n], rerr
}

// TestBTSeedboxUnknownInfohashClosesConn diag3 EOF 机制回归（HS-ADAPTER-20261222）：
// 拨号侧 ih 与 seedbox 所做种 infohash 错配 ⇒ seedbox（unloaded torrent）
// 短暂应答后立即关闭连接 ⇒ 拨号侧随后的读得到 EOF——真机 diag3
// 「HANDSHAKE-ERR=EOF」同型（seedbox 读/写侧终止）。匹配 ih ⇒ 连接保持存活。
func TestBTSeedboxUnknownInfohashClosesConn(t *testing.T) {
	listen, ih := hsStartSeed(t)
	var wrongIH [20]byte
	copy(wrongIH[:], ih[:])
	wrongIH[0] ^= 0xFF // 仅翻转首字节 ⇒ 必然未加载的 torrent

	conn, err := net.DialTimeout("tcp4", listen, 5*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	hs := make([]byte, 68)
	hs[0] = 19
	copy(hs[1:], "BitTorrent protocol")
	copy(hs[28:], wrongIH[:])
	copy(hs[48:], []byte("-GT0003-hswrongih01"))
	if _, err := conn.Write(hs); err != nil {
		t.Fatalf("write handshake: %v", err)
	}
	reply := make([]byte, 68)
	if _, rerr := readFull(conn, reply); rerr == nil {
		// PC 实测：anacrolix 对 unloaded torrent 先回握手再关连接。
		// 随后的读必须很快以 EOF/错误收尾（连接被 seedbox 关闭）。
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		buf := make([]byte, 16)
		_, nerr := conn.Read(buf)
		if nerr == nil {
			t.Fatal("mismatched ih: connection stayed open after handshake reply (want seedbox close)")
		}
		t.Logf("HS-EOF-MECH-OK mismatched-ih conn closed by seedbox: %v", nerr)
	} else {
		// 另一形态：应答前即被关闭（真机 diag3 的 EOF while reading 同型）。
		if rerr != io.EOF && rerr != io.ErrUnexpectedEOF {
			t.Fatalf("mismatched ih: want EOF-style close, got %v", rerr)
		}
		t.Logf("HS-EOF-MECH-OK mismatched-ih closed pre-reply: %v", rerr)
	}

	reply2, rerr2 := hsPlainHandshake(t, listen, ih, "-GT0003-hsrightih01")
	if rerr2 != nil {
		t.Fatalf("matched ih handshake failed: %v", rerr2)
	}
	if !bytes.Equal(reply2[28:48], ih[:]) {
		t.Fatalf("matched ih reply ih mismatch: %x", reply2[28:48])
	}
	t.Logf("HS-MATCH-OK matched-ih got normal reply")
}

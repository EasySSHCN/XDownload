// metadata.go —— H-54 磁力元数据落盘（核实表 C 类）。
//
// 改动前的现状：磁力任务拿到 metadata 后只存在于内存 / 任务行，进程重启后同一
// infohash 的任务必须重新连 tracker/DHT 现场拉元数据——对方已无源时任务直接
// 超时失败，尽管数据可能已经下了一半。
//
// 本文件把它变成"元数据到手即落盘 + 重启优先用本地 .torrent"：
//
//  1. 目录约定：<btDataDir>/metadata/<infohash-hex>.torrent。
//     btDataDir 与 BT 数据同根——调用方（cmd 层）已按"cacheDir 非空用
//     cacheDir、否则 dataDir"解析并拼上 "bt" 传给 NewManagerWithUpload，
//     故 Manager.defaultDir 就是 BT 数据根，metadata 落在其下，
//     cacheDir 场景天然跟随（缓存目录可清、元数据随之失效，语义一致）。
//  2. 原子写：同目录 tmp → fsync(file) → rename → fsync(dir)。
//     思路与 internal/core/persist/snapshot.go 的 atomicWriteFile 一致，
//     但按任务要求在本包内私有实现，不跨包导出。
//  3. 读侧：文件存在且可解析 → 直接用它建任务（等价于加 .torrent）；
//     损坏 → 删除并回落磁力流程，日志 bt-metadata-corrupt=<前8位>。
//     例外（RV-20261213 / 复审 F9②）："能解析但 infohash 不是该文件应属的"
//     一类改为**改名留档** <hash>.torrent.mismatch-<ts> + 日志
//     bt-metadata-mismatch=<前8位>——手工放入的同名种子是排障材料，删了就查不清。
//  4. 残留（RV-20261213 / 复审 F9①）：首次使用元数据目录时清一次崩溃残留的
//     .<hash>.torrent.tmp-*（>1h；原子写的失败路径本会自删，只有进程在 rename
//     前被杀/断电才留下），日志 bt-metadata-tmp-cleanup=<n>。
//  5. 默认零行为差异：没有 metadata 文件时 addIn 走原磁力路径一个字节都不变，
//     addIn 的返回语义（*Torrent, error）不变；写盘失败、删除失败只记日志，
//     绝不影响下载主链路。
package bt

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

const (
	// metadataDirName 元数据目录名（H-54）：<btDataDir>/metadata/
	metadataDirName = "metadata"
	// metadataExt 落盘扩展名：标准 .torrent，可直接用任意 BT 客户端打开排障。
	metadataExt = ".torrent"
	// infoHashHexLen v1 infohash 的十六进制长度（20 字节 → 40 字符）。
	infoHashHexLen = 40
	// staleTmpTTL RV-20261213（复审 F9①）：崩溃残留 .<hash>.torrent.tmp-* 的判定阈值。
	// 原子写自己会清 tmp（见 atomicWriteTorrent 的每条失败路径），只有"进程在
	// rename 之前被杀/断电"才会留下残骸；1h 远大于任何一次写入耗时，
	// 因此不会误删另一次正在进行的原子写的临时文件。
	staleTmpTTL = time.Hour
	// mismatchSuffix RV-20261213（复审 F9②）：infohash 不匹配时的留档后缀。
	mismatchSuffix = ".mismatch-"
)

// ErrMetadataCorrupt H-54：本地元数据文件存在但不可用（截断/非 bencode/
// info 字典缺失/infohash 不匹配）。调用方据此删除文件并回落磁力流程。
var ErrMetadataCorrupt = errors.New("bt metadata corrupt")

// errInfoHashMismatch RV-20261213（复审 F9②）：ErrMetadataCorrupt 的一个可判别子类——
// "文件能解析、但内容不是该 infohash"。这类文件（手工放入的同名种子/串号文件）
// 不再静默删除，而是改名留档；其余损坏（截断/非 bencode/info 缺失）仍按原行为删除。
var errInfoHashMismatch = errors.New("infohash 不匹配")

// metadataStatus H-54：本地元数据查询三态，便于日志与单测分别断言。
type metadataStatus int

const (
	// metadataMiss 无文件（或不可读）：与改动前完全一致，静默回落磁力流程。
	metadataMiss metadataStatus = iota
	// metadataHit 命中且可解析：用它建任务，等价于加 .torrent。
	metadataHit
	// metadataCorrupt 存在但损坏：已删除，回落磁力流程并记日志。
	metadataCorrupt
)

// metadataRoot H-54：元数据目录（<btDataDir>/metadata）。
func (m *Manager) metadataRoot() string {
	if m == nil || m.defaultDir == "" {
		return ""
	}
	return filepath.Join(m.defaultDir, metadataDirName)
}

// hashHex 把 infohash 转成小写十六进制（40 字符）。
func hashHex(h metainfo.Hash) string {
	return hex.EncodeToString(h[:])
}

// normalizeHashHex 归一化外部传入的 infohash 文本：去空白、转小写，必须是
// 40 位十六进制，否则返回 ""（调用方按"未命中"处理）。
// 归一化的意义在于：文件名只允许 infohash 十六进制，绝不拼接用户输入原文。
func normalizeHashHex(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) != infoHashHexLen {
		return ""
	}
	if _, err := hex.DecodeString(s); err != nil {
		return ""
	}
	return s
}

// metadataFile 返回某 infohash 的元数据文件路径（hashHex 必须先归一化）。
func metadataFile(dir, hashHex string) string {
	return filepath.Join(dir, hashHex+metadataExt)
}

// MetadataPath H-54 只读查询：返回某 infohash 的本地元数据文件路径，以及
// 该文件当前是否可用（存在且为普通文件）。仅供测试与排障使用。
//
// 语义边界：ok=true 只代表"文件在"；能否解析由 takeLocalMetadata 判定
// （排障时若 ok=true 但任务仍重新拉元数据，说明文件解析失败并已被清理）。
// infohash 非法或 Manager 未就绪时返回 ("", false)。
func (m *Manager) MetadataPath(infoHash string) (string, bool) {
	hexName := normalizeHashHex(infoHash)
	root := m.metadataRoot()
	if hexName == "" || root == "" {
		return "", false
	}
	p := metadataFile(root, hexName)
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return p, false
	}
	return p, true
}

// saveMetadata H-54：把元数据原子写到 <dir>/<hashHex>.torrent，返回文件路径。
// 只做文件工作，不触碰 torrent 客户端，便于离线单测。
func saveMetadata(dir, hashHex string, mi *metainfo.MetaInfo) (string, error) {
	if dir == "" {
		return "", errors.New("metadata: 元数据目录未初始化")
	}
	if hashHex == "" {
		return "", errors.New("metadata: infohash 非法")
	}
	if mi == nil || len(mi.InfoBytes) == 0 {
		return "", errors.New("metadata: info 字典为空")
	}
	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		return "", err
	}
	path := metadataFile(dir, hashHex)
	if err := atomicWriteTorrent(path, buf.Bytes()); err != nil {
		return path, err
	}
	return path, nil
}

// atomicWriteTorrent H-54 原子落盘：同目录 tmp → fsync(file) → rename → fsync(dir)。
// 任一失败路径都删除临时文件，保证目录里不留 .tmp-*（断电只可能留下未被
// rename 的 tmp，永远不会得到半个 .torrent）。
// Windows 上 os.Open(dir) 通常失败（目录不能以文件句柄打开），此时跳过目录
// fsync——rename 本身已是原子替换，且文件内容已 fsync。
func atomicWriteTorrent(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	fail := func(err error) error {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if _, err := f.Write(data); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// loadMetadata H-54：读取并校验 <path> 的元数据。
// want 非零时要求 infohash 一致（防止同名/错文件被当成该任务的元数据）；
// 任何不合规都归一为 ErrMetadataCorrupt，调用方据此删除并回落。
func loadMetadata(path string, want metainfo.Hash) (*metainfo.MetaInfo, error) {
	mi, err := metainfo.LoadFromFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMetadataCorrupt, err)
	}
	if len(mi.InfoBytes) == 0 {
		return nil, fmt.Errorf("%w: info 字典为空", ErrMetadataCorrupt)
	}
	if _, ierr := mi.UnmarshalInfo(); ierr != nil {
		return nil, fmt.Errorf("%w: info 解析失败: %v", ErrMetadataCorrupt, ierr)
	}
	if !want.IsZero() {
		if got := mi.HashInfoBytes(); got != want {
			return nil, fmt.Errorf("%w: %w（文件 %s，期望 %s）",
				ErrMetadataCorrupt, errInfoHashMismatch, hashHex(got), hashHex(want))
		}
	}
	return mi, nil
}

// ---- F9 残留处理（RV-20261213，复审报告 §3 F9）--------------------------------
//
// 复审提的两条：①崩溃残留 .<hash>.torrent.tmp-* 无清理 → 目录缓慢膨胀；
// ②infohash 不匹配即删文件 → 手工放进来的同名种子/串号文件被静默删除。

// isMetadataTmpName 判定目录项是否 atomicWriteTorrent 留下的临时文件
// （命名见 os.CreateTemp(dir, "."+base+".tmp-*") → ".<hash>.torrent.tmp-<随机>"）。
func isMetadataTmpName(name string) bool {
	return len(name) > 1 && name[0] == '.' && strings.Contains(name, metadataExt+".tmp-")
}

// cleanupStaleMetadataTmp RV-20261213（复审 F9①）：删除 <root> 下超过 ttl 的
// 元数据临时文件，返回删除个数。只删本包自己命名的 tmp（isMetadataTmpName），
// 不碰 .torrent / .mismatch-* / 其他任何文件；目录不存在时静默返回 0
// （"无文件即零行为差异"：不创建目录、不写日志）。
func cleanupStaleMetadataTmp(root string, now time.Time, ttl time.Duration) int {
	if root == "" {
		return 0
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if e.IsDir() || !isMetadataTmpName(e.Name()) {
			continue
		}
		fi, ierr := e.Info()
		if ierr != nil {
			continue
		}
		if now.Sub(fi.ModTime()) < ttl {
			continue
		}
		if rerr := os.Remove(filepath.Join(root, e.Name())); rerr == nil {
			removed++
		}
	}
	return removed
}

// metadataCleanupOnce 记录"哪些元数据目录已经做过一次残留清理"。
//
// 用包级 sync.Map 而不是给 Manager 加字段：Manager 定义在 bt.go，本次改动
// （RV-20261213）刻意只动 metadata*.go，避免与其它会话的 bt.go 改动冲突。
// 语义是"每进程每个目录清一次"，与"启动/首次使用"等价，且不影响 addIn 的
// 热路径（只有第一次查元数据时 ReadDir 一次）。
var metadataCleanupOnce sync.Map // root(string) → struct{}

// cleanupMetadataTmpOnce 首次使用元数据目录时清一次崩溃残留（每进程每目录一次）。
func (m *Manager) cleanupMetadataTmpOnce() {
	root := m.metadataRoot()
	if root == "" {
		return
	}
	if _, loaded := metadataCleanupOnce.LoadOrStore(root, struct{}{}); loaded {
		return
	}
	if n := cleanupStaleMetadataTmp(root, time.Now(), staleTmpTTL); n > 0 {
		log.Printf("[bt] bt-metadata-tmp-cleanup=%d root=%s", n, root)
	}
}

// archiveMismatchMetadata RV-20261213（复审 F9②）：把 infohash 不匹配的元数据
// 改名为 <hash>.torrent.mismatch-<YYYYMMDD-HHMMSS>（重名再加 -N 后缀），
// 返回归档路径。改名而不是删除：手工放入的同名种子是排障材料，删掉就查不清
// "为什么这个任务没命中本地元数据"。
func archiveMismatchMetadata(path string, now time.Time) (string, error) {
	stamp := now.Format("20060102-150405")
	dst := path + mismatchSuffix + stamp
	for i := 1; ; i++ {
		_, err := os.Lstat(dst)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			return "", err
		}
		if i > 99 {
			return "", errors.New("metadata: 无法分配 mismatch 归档名")
		}
		dst = fmt.Sprintf("%s%s%s-%d", path, mismatchSuffix, stamp, i)
	}
	if err := os.Rename(path, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// takeLocalMetadata H-54：查本地元数据（addIn 的唯一调用点）。
//
//	hit     → 返回可用的 MetaInfo 与文件路径；
//	mismatch→ 文件能解析但不是该 infohash：**改名留档**（.mismatch-<ts>）+
//	          日志 bt-metadata-mismatch=<前8位>，回落磁力流程（RV-20261213 / F9②）；
//	corrupt → 文件已删除 + 日志 bt-metadata-corrupt=<前8位>，调用方回落磁力流程；
//	miss    → 无文件/不可读，静默回落（与改动前完全一致，不产生任何日志）。
//
// RV-20261213（复审 F9①）：进入本函数即视为"首次使用元数据目录"，先清一次
// 崩溃残留的 .<hash>.torrent.tmp-*（>1h，每进程每目录一次）。
func (m *Manager) takeLocalMetadata(hash metainfo.Hash) (*metainfo.MetaInfo, string, metadataStatus) {
	root := m.metadataRoot()
	if root == "" {
		return nil, "", metadataMiss
	}
	m.cleanupMetadataTmpOnce()
	hexName := hashHex(hash)
	if normalizeHashHex(hexName) == "" {
		return nil, "", metadataMiss
	}
	path := metadataFile(root, hexName)
	// 先判存在：缺失是最常见的正常情形，不能走"损坏"分支（否则每次
	// 首次添加磁力都会误报 corrupt 并尝试删除）。
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
		return nil, path, metadataMiss
	}
	mi, err := loadMetadata(path, hash)
	if err == nil {
		return mi, path, metadataHit
	}
	// F9②：infohash 不匹配 → 改名留档，不删。
	if errors.Is(err, errInfoHashMismatch) {
		if archived, aerr := archiveMismatchMetadata(path, time.Now()); aerr != nil {
			log.Printf("[bt] bt-metadata-mismatch=%s rename-failed path=%s reason=%v err=%v",
				hexName[:8], path, err, aerr)
		} else {
			log.Printf("[bt] bt-metadata-mismatch=%s renamed path=%s to=%s reason=%v",
				hexName[:8], path, archived, err)
		}
		return nil, path, metadataCorrupt
	}
	if rerr := os.Remove(path); rerr != nil && !os.IsNotExist(rerr) {
		log.Printf("[bt] bt-metadata-corrupt=%s remove-failed path=%s reason=%v err=%v",
			hexName[:8], path, err, rerr)
	} else {
		log.Printf("[bt] bt-metadata-corrupt=%s removed path=%s reason=%v",
			hexName[:8], path, err)
	}
	return nil, path, metadataCorrupt
}

// magnetInfoHash H-54：从磁力 URI 解析 infohash（纯字符串解析，不触网）。
// 正常情况下直接用 anacrolix 的解析器；它只认小写十六进制 btih，而手机壳
// 分享/第三方站点生成的链接常见大写写法——此处按 40 位 hex 兜底解码，
// 保证大小写不影响本地元数据命中（文件名恒为小写 hex）。
func magnetInfoHash(uri string) (metainfo.Hash, bool) {
	if mg, err := metainfo.ParseMagnetUri(uri); err == nil && !mg.InfoHash.IsZero() {
		return mg.InfoHash, true
	}
	return btihHexFromQuery(uri)
}

// btihHexFromQuery 从 magnet 的 xt=urn:btih:<40位hex> 手工取 infohash，
// 大小写不敏感；v2（btmh）/base32（32 位）不在本地落盘命名范围内，返回 false
// 交由原磁力流程处理。
func btihHexFromQuery(uri string) (metainfo.Hash, bool) {
	u, err := url.Parse(uri)
	if err != nil {
		return metainfo.Hash{}, false
	}
	const prefix = "urn:btih:"
	// 参数名大小写不敏感：整条链接被转大写（含 ?XT=）时也要能取到。
	var xts []string
	for k, vs := range u.Query() {
		if strings.EqualFold(k, "xt") {
			xts = append(xts, vs...)
		}
	}
	for _, xt := range xts {
		if len(xt) < len(prefix) || !strings.EqualFold(xt[:len(prefix)], prefix) {
			continue
		}
		raw := xt[len(prefix):]
		if len(raw) != infoHashHexLen {
			continue
		}
		b, derr := hex.DecodeString(raw)
		if derr != nil || len(b) != 20 {
			continue
		}
		var h metainfo.Hash
		copy(h[:], b)
		return h, true
	}
	return metainfo.Hash{}, false
}

// addFromMetaInfo H-54：用本地元数据建任务（等价于加 .torrent，info 已就绪，
// GotInfo 立即闭合），随后把磁力 URI 里的 tracker/节点并入，保证发现通道与
// 纯磁力路径一致（本地 .torrent 的 announce-list 之外还有磁力里的 tr=）。
// MergeSpec 失败不致命：info 已就绪，仅缺几个 tracker，DHT/已有 tracker 仍可用。
func addFromMetaInfo(c *torrent.Client, uri string, mi *metainfo.MetaInfo) (*torrent.Torrent, error) {
	t, err := c.AddTorrent(mi)
	if err != nil {
		return nil, err
	}
	if spec, serr := torrent.TorrentSpecFromMagnetUri(uri); serr == nil {
		_ = t.MergeSpec(spec)
	}
	return t, nil
}

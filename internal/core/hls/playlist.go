package hls

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ErrUnsupportedDRM 清单声明了当前引擎不支持的加密方式（SAMPLE-AES / DRM）。
// 解析期即拒绝：这类分片要按 NAL/AU 边界解包、且常伴 Widevine 级 DRM 信令，
// 直拼产物不可解——宁可在解析期报错，也不产出坏文件。
//
// v1.4.12 遗留项：AES-128 已支持（engine.go 与直播录制均走同一 decryptCBC），
// 本错误只覆盖 SAMPLE-AES 与非 AES-128 方法；错误文案保留「SAMPLE-AES 暂不支持」
// 前缀（既有 VOD 测试与用户可读文案同源）。
var ErrUnsupportedDRM = errors.New("SAMPLE-AES 暂不支持")

// Variant is one entry of a master playlist (#EXT-X-STREAM-INF).
type Variant struct {
	URI              string // absolute, resolved against the master URL
	Bandwidth        int64
	AverageBandwidth int64
	Resolution       string
	Name             string
}

// Key is the encryption state effective for a span of segments
// (#EXT-X-KEY). IV == nil means "derive from the media sequence number".
type Key struct {
	Method string
	URI    string // absolute
	IV     []byte
}

// ByteRange is EXT-X-BYTERANGE:<length>[@<offset>] (also used by EXT-X-MAP).
type ByteRange struct {
	Length int64
	Offset int64
}

// MapInfo is the fMP4 init segment declaration (#EXT-X-MAP).
type MapInfo struct {
	URI   string
	Range *ByteRange
	Key   *Key // 加密清单里 init 段与当前 KEY 同钥
}

// Segment is one media playlist entry.
type Segment struct {
	SeqNo         int64
	URI           string // absolute
	Duration      float64
	Title         string
	Key           *Key
	Map           *MapInfo
	Range         *ByteRange
	Discontinuity bool
}

// Media is a parsed media playlist. Live == true means #EXT-X-ENDLIST was
// absent (live stream).
type Media struct {
	TargetDuration int
	MediaSequence  int64
	Live           bool
	// EndList R-20261205-015 ②：清单显式声明了 #EXT-X-ENDLIST（点播已封口）。
	// 与 Live 互为反义（Live = !EndList）：两个名字并存是因为 Live 是引擎
	// 循环的判定量，EndList 是"清单已封口"的语义量，直播录制路径读 EndList。
	EndList  bool
	Segments []*Segment

	// variantURL 清单来源 URL（直播循环重拉用；master 下钻后指向变体清单）。
	variantURL string
}

// Master is a parsed master playlist.
type Master struct {
	Variants []Variant
}

// Parse parses playlist bytes relative to its URL. Exactly one of the two
// results is non-nil.
//
// 容错点（R-20261205-007）：
//   - 未知 #EXT-* 标签与普通 # 注释行忽略；
//   - #EXT-X-DISCONTINUITY 仅作标记，解析继续；
//   - IV 缺失时按媒体序列号派生（引擎侧实现，此处只留 nil 标记）；
//   - METHOD=SAMPLE-AES → 明确错误「SAMPLE-AES 暂不支持」。
func Parse(base *url.URL, data []byte) (*Master, *Media, error) {
	text := strings.TrimPrefix(string(data), "\ufeff")
	lines := strings.Split(text, "\n")

	var (
		master      *Master
		media       *Media
		sawHeader   bool
		curKey      *Key
		curMap      *MapInfo
		pendingDur  float64
		pendingTL   string
		pendingRng  *ByteRange
		pendingDisc bool
		lastRngEnd  int64
		streamInf   string // #EXT-X-STREAM-INF 属性串，等下一行 URI
	)
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if !sawHeader {
			if line == "#EXTM3U" {
				sawHeader = true
				continue
			}
			return nil, nil, fmt.Errorf("invalid m3u8: missing #EXTM3U header")
		}
		if strings.HasPrefix(line, "#EXT") {
			tag, attrs := splitTag(line) // tag 已去 '#' 前缀（splitTag line[1:]）
			switch tag {
			case "EXT-X-STREAM-INF":
				streamInf = attrs
			case "EXT-X-KEY":
				k, err := parseKey(attrs, base)
				if err != nil {
					return nil, nil, err
				}
				if k == nil {
					curKey = nil // METHOD=NONE
				} else {
					curKey = k
				}
			case "EXT-X-MAP":
				m, err := parseMap(attrs, base)
				if err != nil {
					return nil, nil, err
				}
				m.Key = curKey
				curMap = m
			case "EXTINF":
				d, title := parseExtInf(attrs)
				pendingDur, pendingTL = d, title
			case "EXT-X-BYTERANGE":
				r, err := parseByteRange(attrs, lastRngEnd)
				if err != nil {
					return nil, nil, err
				}
				pendingRng = r
				lastRngEnd = r.Offset + r.Length
			case "EXT-X-MEDIA-SEQUENCE":
				if media == nil {
					media = &Media{Live: true}
				}
				n, err := strconv.ParseInt(strings.TrimSpace(attrs), 10, 64)
				if err != nil {
					return nil, nil, fmt.Errorf("invalid EXT-X-MEDIA-SEQUENCE %q", attrs)
				}
				media.MediaSequence = n
			case "EXT-X-TARGETDURATION":
				n, err := strconv.Atoi(strings.TrimSpace(attrs))
				if err == nil && media != nil {
					media.TargetDuration = n
				}
			case "EXT-X-ENDLIST":
				if media == nil {
					media = &Media{Live: true}
				}
				media.Live = false
				media.EndList = true
			case "EXT-X-DISCONTINUITY":
				pendingDisc = true
			default:
				// 未知标签/注释：容错忽略
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue // 普通注释
		}
		// URI 行
		uri, err := resolveRef(base, line)
		if err != nil {
			return nil, nil, fmt.Errorf("resolve uri %q: %w", line, err)
		}
		if streamInf != "" {
			if master == nil {
				master = &Master{}
			}
			v := Variant{URI: uri, Name: line}
			v.Bandwidth, v.AverageBandwidth, v.Resolution = parseStreamInf(streamInf)
			master.Variants = append(master.Variants, v)
			streamInf = ""
			continue
		}
		if media == nil {
			media = &Media{Live: true}
		}
		seg := &Segment{
			SeqNo:         media.MediaSequence + int64(len(media.Segments)),
			URI:           uri,
			Duration:      pendingDur,
			Title:         pendingTL,
			Key:           curKey,
			Map:           curMap,
			Discontinuity: pendingDisc,
		}
		if pendingRng != nil {
			r := *pendingRng
			seg.Range = &r
			pendingRng = nil
		}
		media.Segments = append(media.Segments, seg)
		pendingDur, pendingTL, pendingDisc = 0, "", false
	}
	if !sawHeader {
		return nil, nil, fmt.Errorf("invalid m3u8: missing #EXTM3U header")
	}
	if master != nil && len(master.Variants) > 0 {
		return master, nil, nil
	}
	if media != nil {
		return nil, media, nil
	}
	return nil, nil, fmt.Errorf("invalid m3u8: no variants or segments")
}

// PickVariant 按最高带宽选择变体（BANDWIDTH 优先，缺失时退 AVERAGE-BANDWIDTH；
// 全部缺失时取第一个）。语言/编码选择后续版本再做（R-20261205-007 detail）。
func PickVariant(m *Master) Variant {
	best := m.Variants[0]
	for _, v := range m.Variants[1:] {
		bw, bb := v.Bandwidth, best.Bandwidth
		if bw == 0 {
			bw = v.AverageBandwidth
		}
		if bb == 0 {
			bb = best.AverageBandwidth
		}
		if bw > bb {
			best = v
		}
	}
	return best
}

// splitTag 把 "#TAG:attrs" 拆成 tag 与 attrs；无冒号时 attrs 为空。
func splitTag(line string) (tag, attrs string) {
	line = line[1:] // drop '#'
	if i := strings.IndexByte(line, ':'); i >= 0 {
		return line[:i], line[i+1:]
	}
	return line, ""
}

// splitAttrs 按逗号切分属性列表（引号内的逗号不切分）。
func splitAttrs(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for _, r := range s {
		switch {
		case r == '"':
			inQuote = !inQuote
			cur.WriteRune(r)
		case r == ',' && !inQuote:
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// attrValue 返回 key 对应的 value（去引号）；不存在返回 ("", false)。
func attrValue(attrs []string, key string) (string, bool) {
	for _, a := range attrs {
		i := strings.IndexByte(a, '=')
		if i < 0 {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(a[:i]), key) {
			continue
		}
		v := strings.TrimSpace(a[i+1:])
		v = strings.Trim(v, `"`)
		return v, true
	}
	return "", false
}

// parseKey 解析 #EXT-X-KEY 属性。METHOD=NONE → (nil, nil)；
// METHOD=SAMPLE-AES → ErrUnsupportedDRM（DRM 类，明确不支持）；AES-128 必须
// 带 URI；IV 可选十六进制（0x 前缀可省，16 字节）。
func parseKey(attrsStr string, base *url.URL) (*Key, error) {
	attrs := splitAttrs(attrsStr)
	method, _ := attrValue(attrs, "METHOD")
	switch strings.ToUpper(method) {
	case "NONE":
		return nil, nil
	case "SAMPLE-AES":
		return nil, fmt.Errorf("%w（METHOD=SAMPLE-AES：分片按 NAL/AU 边界解包，直拼不可解）",
			ErrUnsupportedDRM)
	case "AES-128":
	default:
		return nil, fmt.Errorf("%w：不支持的加密方式 %q", ErrUnsupportedDRM, method)
	}
	uri, ok := attrValue(attrs, "URI")
	if !ok || uri == "" {
		return nil, fmt.Errorf("EXT-X-KEY: AES-128 缺少 URI 属性")
	}
	abs, err := resolveRef(base, uri)
	if err != nil {
		return nil, fmt.Errorf("EXT-X-KEY URI: %w", err)
	}
	k := &Key{Method: "AES-128", URI: abs}
	if iv, ok := attrValue(attrs, "IV"); ok && iv != "" {
		b, err := parseIV(iv)
		if err != nil {
			return nil, err
		}
		k.IV = b
	}
	return k, nil
}

// parseIV 解析十六进制 IV（0x 前缀可省），必须恰好 16 字节。
func parseIV(s string) ([]byte, error) {
	s = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "0x")
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("invalid IV hex %q: %w", s, err)
	}
	if len(b) != 16 {
		return nil, fmt.Errorf("invalid IV length %d (want 16 bytes)", len(b))
	}
	return b, nil
}

// parseMap 解析 #EXT-X-MAP:URI="init.mp4"[,BYTERANGE="len[@off]"]。
func parseMap(attrsStr string, base *url.URL) (*MapInfo, error) {
	attrs := splitAttrs(attrsStr)
	uri, ok := attrValue(attrs, "URI")
	if !ok || uri == "" {
		return nil, fmt.Errorf("EXT-X-MAP 缺少 URI 属性")
	}
	abs, err := resolveRef(base, uri)
	if err != nil {
		return nil, fmt.Errorf("EXT-X-MAP URI: %w", err)
	}
	m := &MapInfo{URI: abs}
	if br, ok := attrValue(attrs, "BYTERANGE"); ok && br != "" {
		r, err := parseByteRange(br, 0)
		if err != nil {
			return nil, err
		}
		m.Range = r
	}
	return m, nil
}

// parseByteRange 解析 "<length>[@<offset>"；offset 缺省按前一分段末尾续。
func parseByteRange(s string, prevEnd int64) (*ByteRange, error) {
	s = strings.TrimSpace(s)
	lengthS, offS := s, ""
	if i := strings.IndexByte(s, '@'); i >= 0 {
		lengthS, offS = s[:i], s[i+1:]
	}
	length, err := strconv.ParseInt(strings.TrimSpace(lengthS), 10, 64)
	if err != nil || length < 0 {
		return nil, fmt.Errorf("invalid BYTERANGE %q", s)
	}
	off := prevEnd
	if offS != "" {
		off, err = strconv.ParseInt(strings.TrimSpace(offS), 10, 64)
		if err != nil || off < 0 {
			return nil, fmt.Errorf("invalid BYTERANGE offset in %q", s)
		}
	}
	return &ByteRange{Length: length, Offset: off}, nil
}

// parseExtInf 解析 "<duration>[,<title>]"。
func parseExtInf(s string) (float64, string) {
	durS, title := s, ""
	if i := strings.IndexByte(s, ','); i >= 0 {
		durS, title = s[:i], strings.TrimSpace(s[i+1:])
	}
	d, err := strconv.ParseFloat(strings.TrimSpace(durS), 64)
	if err != nil {
		return 0, title
	}
	return d, title
}

// parseStreamInf 抽取 BANDWIDTH / AVERAGE-BANDWIDTH / RESOLUTION。
func parseStreamInf(attrsStr string) (bw, abw int64, resolution string) {
	attrs := splitAttrs(attrsStr)
	if v, ok := attrValue(attrs, "BANDWIDTH"); ok {
		bw, _ = strconv.ParseInt(v, 10, 64)
	}
	if v, ok := attrValue(attrs, "AVERAGE-BANDWIDTH"); ok {
		abw, _ = strconv.ParseInt(v, 10, 64)
	}
	resolution, _ = attrValue(attrs, "RESOLUTION")
	return
}

// resolveRef 相对 URI 解析（基于 playlist URL，RFC 3986）。
func resolveRef(base *url.URL, ref string) (string, error) {
	r, err := url.Parse(ref)
	if err != nil {
		return "", err
	}
	return base.ResolveReference(r).String(), nil
}

// seqIV 无显式 IV 时按媒体序列号派生：16 字节大端（前 8 字节 0，后 8 字节
// 序列号大端），RFC 8216 §4.3.2.4。
func seqIV(seq int64) []byte {
	iv := make([]byte, 16)
	u := uint64(seq)
	for i := 0; i < 8; i++ {
		iv[15-i] = byte(u >> (8 * i))
	}
	return iv
}

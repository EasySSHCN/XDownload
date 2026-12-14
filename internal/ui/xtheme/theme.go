// Package xtheme 实现 .xtheme 皮肤包格式（H-75）与安装/卸载内核（H-76）。
//
// H-75：`.xtheme` 包规范此前只有手册里的一行草案、仓库无任何解析实现——
// 本文件给出 theme.json 的纯函数解析与全量校验（白名单 / 正则 / 值语法）。
// H-76：仓库原先没有安装入口——install.go 提供 Install/List/Remove，落位
// <dataDir>/themes/<id>/，由入口注入到既有 RPC 皮肤 hooks（协议不变）。
//
// 安全边界（规范 docs/xtheme-spec.md §1）：
//   - 绝不执行包内任何脚本或二进制；
//   - 绝不信任 theme.json 或 zip 条目里的路径（白名单 + 拒绝 ..、绝对路径、符号链接）；
//   - 只写 <dataDir>/themes/<id>/ 与 dataDir 下的临时目录，不触碰 web/dist 产物。
package xtheme

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// SchemaVersion 是本实现唯一支持的 theme.json 版本。
const SchemaVersion = 1

// 包内限额（docs/xtheme-spec.md §2/§5）。
const (
	MaxThemeJSONBytes  = 64 << 10 // theme.json 上限 64KB
	MaxAssetBytes      = 2 << 20  // 单资产上限 2MB
	MaxAssets          = 20       // 资产条目上限
	MaxTotalAssetBytes = 32 << 20 // 解包总量护栏
	MaxTokens          = 64       // tokens 条目上限
	maxTextFieldBytes  = 64       // name/author 单字段上限
	ThemeFileName      = "theme.json"
	AssetsDirName      = "assets"
	OverrideCSSName    = "override.css"
	InstalledMetaName  = "installed.json"
)

// 安装/校验阶段的可判别错误（调用方按 errors.Is 分流给用户可读提示）。
var (
	ErrInvalidPackage   = errors.New("皮肤包无效")
	ErrUnsafePath       = errors.New("皮肤包包含不安全路径")
	ErrVersionTooLow    = errors.New("皮肤包要求更高的 app 版本")
	ErrAlreadyInstalled = errors.New("皮肤包已安装")
)

var (
	idRe       = regexp.MustCompile(`^[a-z0-9-]{2,32}$`)
	semverRe   = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	assetRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}\.(png|jpg|webp)$`)
	hexRe      = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
	varRefRe   = regexp.MustCompile(`^var\(--[a-z0-9-]{2,40}\)$`)
	reservedID = "default"
)

// TokenWhitelist 是 .xtheme 允许覆盖的全部 token（13 键）。
//
// 逐字抄自 web/dist/app.css 的 :root token 区（浅色块 app.css:3-16、
// 暗色块 app.css:19-32），与《XDownload手机版UI设计方案》§4.1 全表一致。
// 手机端扩展 token --m-*（app.css:706-719）按 §4.3「皮肤包只允许覆盖基础
// token」不在白名单内——声明即拒绝，避免引入新色相。
var TokenWhitelist = map[string]struct{}{
	"--xd-primary":     {},
	"--xd-accent":      {},
	"--xd-bg":          {},
	"--xd-surface":     {},
	"--xd-text":        {},
	"--xd-muted":       {},
	"--xd-radius":      {},
	"--xd-density":     {},
	"--bd-soft":        {},
	"--xd-row-divider": {},
	"--bd":             {},
	"--hover":          {},
	"--active-bg":      {},
}

// LocalizedName 是四语言显示名（zh-CN 与 en 必填，见 Validate）。
type LocalizedName struct {
	ZhCN string `json:"zh-CN"`
	ZhTW string `json:"zh-TW"`
	En   string `json:"en"`
	Ko   string `json:"ko"`
}

// Theme 是 theme.json 的强类型视图。
type Theme struct {
	SchemaVersion int               `json:"schemaVersion"`
	ID            string            `json:"id"`
	Name          LocalizedName     `json:"name"`
	Author        string            `json:"author"`
	Version       string            `json:"version"`
	MinAppVersion string            `json:"minAppVersion"`
	Tokens        map[string]string `json:"tokens"`
	Assets        []string          `json:"assets"`

	// Warnings 是安装期告警（如被忽略的可执行文件）；不写回 theme.json。
	Warnings []string `json:"-"`
	// Dir 是安装目录绝对路径，仅 Install/List 填充。
	Dir string `json:"-"`
	// InstalledAt 是安装时刻（RFC3339 UTC），仅 Install/List 填充。
	InstalledAt string `json:"-"`
}

// IsValidID 判断皮肤包 id 是否符合规范（[a-z0-9-]{2,32}，且不是内置保留名 default）。
// 供入口侧校验"激活皮肤名"等外部输入，避免路径拼接被 ../ 类名字绕过。
func IsValidID(id string) bool {
	return idRe.MatchString(id) && id != reservedID && !isReservedDeviceName(id)
}

// reservedDeviceNames 是 Windows 保留设备名（RV-20261213 F10）。
// 这些名字（含带扩展名形式 `CON.png`、以及 `CON.`/`CON ` 这类尾随点/空格变体）
// 在任何目录下都会被 NT 对象管理器解析成设备，写进去的资产实际不落地。
var reservedDeviceNames = map[string]struct{}{
	"CON": {}, "PRN": {}, "AUX": {}, "NUL": {},
	"COM1": {}, "COM2": {}, "COM3": {}, "COM4": {}, "COM5": {},
	"COM6": {}, "COM7": {}, "COM8": {}, "COM9": {},
	"LPT1": {}, "LPT2": {}, "LPT3": {}, "LPT4": {}, "LPT5": {},
	"LPT6": {}, "LPT7": {}, "LPT8": {}, "LPT9": {},
}

// isReservedDeviceName 判断名字是否命中 Windows 保留设备名（大小写不敏感）。
// 先取第一个 '.' 之前的部分（`CON.png` → `CON`），再剥掉 Windows 会忽略的
// 尾随点与空格（`CON.` / `CON ` 同样落设备），故三种形态都能拦住。
func isReservedDeviceName(name string) bool {
	base := name
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	base = strings.TrimRight(base, " .")
	if base == "" {
		return false
	}
	_, hit := reservedDeviceNames[strings.ToUpper(base)]
	return hit
}

// TokenKeys 返回白名单键的稳定排序副本（错误提示与文档对照用）。
func TokenKeys() []string {
	out := make([]string, 0, len(TokenWhitelist))
	for k := range TokenWhitelist {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ParseThemeJSON 解析并校验 theme.json（纯函数：不触网、不落盘、不执行任何内容）。
func ParseThemeJSON(b []byte) (*Theme, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, fmt.Errorf("%w: %s 为空", ErrInvalidPackage, ThemeFileName)
	}
	if len(b) > MaxThemeJSONBytes {
		return nil, fmt.Errorf("%w: %s 超过 %d 字节上限", ErrInvalidPackage, ThemeFileName, MaxThemeJSONBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields() // 顶层未知字段 → 拒绝（schema 演进前保持严格）
	var t Theme
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("%w: %s JSON 解析失败: %v", ErrInvalidPackage, ThemeFileName, err)
	}
	var extra any
	if err := dec.Decode(&extra); err == nil {
		return nil, fmt.Errorf("%w: %s 尾部存在多余 JSON 值", ErrInvalidPackage, ThemeFileName)
	}
	if err := t.Validate(); err != nil {
		return nil, err
	}
	return &t, nil
}

// Validate 校验主题元数据（id / 名称 / 版本 / token 白名单与值语法 / 资产名）。
func (t *Theme) Validate() error {
	if t == nil {
		return fmt.Errorf("%w: 空描述", ErrInvalidPackage)
	}
	if t.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: schemaVersion 必须为 %d（收到 %d）", ErrInvalidPackage, SchemaVersion, t.SchemaVersion)
	}
	if !idRe.MatchString(t.ID) {
		return fmt.Errorf("%w: id %q 必须匹配 [a-z0-9-]{2,32}", ErrInvalidPackage, t.ID)
	}
	if t.ID == reservedID {
		return fmt.Errorf("%w: id %q 是内置主题保留名", ErrInvalidPackage, t.ID)
	}
	// RV-20261213 F10：id 会直接当目录名（themes/<id>），命中 Windows 保留设备名
	// 时目录本身就不落地，安装看似成功但皮肤永远不可用，故直接拒绝。
	if isReservedDeviceName(t.ID) {
		return fmt.Errorf("%w: id %q 是 Windows 保留设备名（CON/PRN/AUX/NUL/COM1-9/LPT1-9 及其带扩展名形式不可用），请换一个 id",
			ErrInvalidPackage, t.ID)
	}
	if err := checkText("name.zh-CN", t.Name.ZhCN, true); err != nil {
		return err
	}
	if err := checkText("name.en", t.Name.En, true); err != nil {
		return err
	}
	if err := checkText("name.zh-TW", t.Name.ZhTW, false); err != nil {
		return err
	}
	if err := checkText("name.ko", t.Name.Ko, false); err != nil {
		return err
	}
	if err := checkText("author", t.Author, false); err != nil {
		return err
	}
	if !semverRe.MatchString(t.Version) {
		return fmt.Errorf("%w: version %q 必须是 x.y.z", ErrInvalidPackage, t.Version)
	}
	if !semverRe.MatchString(t.MinAppVersion) {
		return fmt.Errorf("%w: minAppVersion %q 必须是 x.y.z", ErrInvalidPackage, t.MinAppVersion)
	}
	if len(t.Tokens) == 0 {
		return fmt.Errorf("%w: tokens 不能为空（至少 1 个白名单 token）", ErrInvalidPackage)
	}
	if len(t.Tokens) > MaxTokens {
		return fmt.Errorf("%w: tokens 条目 %d 超过上限 %d", ErrInvalidPackage, len(t.Tokens), MaxTokens)
	}
	for k, v := range t.Tokens {
		if _, ok := TokenWhitelist[k]; !ok {
			return fmt.Errorf("%w: token %q 不在白名单内（可用键：%s）",
				ErrInvalidPackage, k, strings.Join(TokenKeys(), ", "))
		}
		if err := validateColorValue(v); err != nil {
			return fmt.Errorf("%w: token %q %v", ErrInvalidPackage, k, err)
		}
	}
	if len(t.Assets) > MaxAssets {
		return fmt.Errorf("%w: assets 条目 %d 超过上限 %d", ErrInvalidPackage, len(t.Assets), MaxAssets)
	}
	seen := make(map[string]bool, len(t.Assets))
	for _, a := range t.Assets {
		// RV-20261213 F10（复审 P3）：`CON.png`/`NUL.png` 能通过 assetRe，
		// 但写入时会被 Windows 当成设备，资产实际不落地（皮肤缺图且无报错）。
		if isReservedDeviceName(a) {
			return fmt.Errorf("%w: 资产名 %q 是 Windows 保留设备名（CON/PRN/AUX/NUL/COM1-9/LPT1-9，含带扩展名形式不可用），请改名",
				ErrInvalidPackage, a)
		}
		if !assetRe.MatchString(a) {
			return fmt.Errorf("%w: 资产名 %q 只允许平铺的 png/jpg/webp 文件名（[A-Za-z0-9][A-Za-z0-9._-]{0,63}）",
				ErrInvalidPackage, a)
		}
		if seen[a] {
			return fmt.Errorf("%w: 资产名 %q 重复", ErrInvalidPackage, a)
		}
		seen[a] = true
	}
	return nil
}

func checkText(field, v string, required bool) error {
	s := strings.TrimSpace(v)
	if s == "" && required {
		return fmt.Errorf("%w: %s 不能为空", ErrInvalidPackage, field)
	}
	if len([]rune(s)) > maxTextFieldBytes {
		return fmt.Errorf("%w: %s 超过 %d 字符", ErrInvalidPackage, field, maxTextFieldBytes)
	}
	if strings.ContainsAny(s, "\x00\r\n") {
		return fmt.Errorf("%w: %s 含控制字符", ErrInvalidPackage, field)
	}
	return nil
}

// validateColorValue 校验 token 值：仅 #rgb/#rrggbb、rgb()、rgba()、var(--…)。
func validateColorValue(v string) error {
	s := strings.TrimSpace(v)
	bad := func() error {
		return fmt.Errorf("值 %q 不是允许的颜色形式（#rgb/#rrggbb/rgb()/rgba()/var(--…)）", v)
	}
	if s == "" {
		return bad()
	}
	low := strings.ToLower(s)
	switch {
	case strings.HasPrefix(low, "var("):
		if varRefRe.MatchString(s) {
			return nil
		}
		return bad()
	case strings.HasPrefix(s, "#"):
		if hexRe.MatchString(s) {
			return nil
		}
		return bad()
	case strings.HasPrefix(low, "rgb("):
		if validRGBFunc(low, "rgb") {
			return nil
		}
		return bad()
	case strings.HasPrefix(low, "rgba("):
		if validRGBFunc(low, "rgba") {
			return nil
		}
		return bad()
	}
	return bad()
}

func validRGBFunc(s, fn string) bool {
	if !strings.HasSuffix(s, ")") {
		return false
	}
	inner := s[len(fn)+1 : len(s)-1]
	parts := strings.Split(inner, ",")
	want := 3
	if fn == "rgba" {
		want = 4
	}
	if len(parts) != want {
		return false
	}
	for _, p := range parts[:3] {
		if !isChannel(p) {
			return false
		}
	}
	if want == 4 {
		return isAlpha(parts[3])
	}
	return true
}

func isChannel(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	pct := strings.HasSuffix(p, "%")
	p = strings.TrimSuffix(p, "%")
	f, err := strconv.ParseFloat(p, 64)
	if err != nil {
		return false
	}
	if pct {
		return f >= 0 && f <= 100
	}
	if strings.Contains(p, ".") {
		return false // 0-255 通道不收小数
	}
	return f >= 0 && f <= 255
}

func isAlpha(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" || strings.HasSuffix(p, "%") {
		return false
	}
	f, err := strconv.ParseFloat(p, 64)
	if err != nil {
		return false
	}
	if strings.Contains(p, ".") {
		return f >= 0 && f <= 1
	}
	return f >= 0 && f <= 255
}

// CompareSemver 比较两个 x.y.z 版本串：a<b 返回 -1，相等 0，a>b 返回 1。
// 非法串按 0.0.0 处理（ParseThemeJSON 已保证 minAppVersion 合法）。
func CompareSemver(a, b string) int {
	av, _ := parseSemver(a)
	bv, _ := parseSemver(b)
	for i := 0; i < 3; i++ {
		switch {
		case av[i] < bv[i]:
			return -1
		case av[i] > bv[i]:
			return 1
		}
	}
	return 0
}

func parseSemver(s string) ([3]int, bool) {
	m := semverRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return [3]int{}, false
	}
	var out [3]int
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// normalizeAppVersion 把入口版本号（可能带 v 前缀或 -beta/+build 后缀）归一成 x.y.z。
func normalizeAppVersion(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	fields := strings.Split(s, ".")
	var parts [3]int
	for i := 0; i < 3 && i < len(fields); i++ {
		n, err := strconv.Atoi(strings.TrimSpace(fields[i]))
		if err != nil {
			break
		}
		parts[i] = n
	}
	return fmt.Sprintf("%d.%d.%d", parts[0], parts[1], parts[2])
}

// RenderCSS 由 tokens 生成皮肤 override.css（无任何用户 CSS，杜绝注入面）。
// 三套选择器与 app.css 结构对齐：浅色、暗色、follow-system 的暗色分支。
func RenderCSS(t *Theme) []byte {
	if t == nil || len(t.Tokens) == 0 {
		return nil
	}
	keys := make([]string, 0, len(t.Tokens))
	for k := range t.Tokens {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("/* generated by xtheme install (H-75/H-76) — token overrides only */\n")
	writeBlock := func(sel, indent string) {
		b.WriteString(indent + sel + " {")
		for _, k := range keys {
			b.WriteString(" " + k + ": " + t.Tokens[k] + ";")
		}
		b.WriteString(" }\n")
	}
	writeBlock(":root, :root[data-theme=light]", "")
	writeBlock(":root[data-theme=dark]", "")
	b.WriteString("@media (prefers-color-scheme: dark) {\n")
	writeBlock(":root[data-theme=follow-system]", "  ")
	b.WriteString("}\n")
	return []byte(b.String())
}

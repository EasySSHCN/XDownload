// install.go：.xtheme 的安装 / 枚举 / 卸载（H-76）。
//
// 安装流水线（docs/xtheme-spec.md §5）：
//  1. 按 zip 打开包，先从根 theme.json 解析并全量校验（含 minAppVersion 门槛）；
//  2. 解包到 <dataDir>/.xtheme-tmp-*（与 themes/ 同卷，保证后续 rename 原子）；
//  3. 逐条目校验路径 / 大小 / 资产声明一致性，可执行文件只告警不落盘；
//  4. 生成 override.css 与 installed.json，最后 rename 到 themes/<id>。
//
// 失败路径一律不留半成品：临时目录与覆盖前的旧目录都在 defer 里清理。
package xtheme

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// InstallOptions 是安装选项；Force 等价于 CLI 的 -force（允许覆盖同 id 已装包）。
type InstallOptions struct {
	Force bool
}

// installedMeta 是落位目录内 installed.json 的内容（不改写作者提供的 theme.json）。
type installedMeta struct {
	ID            string `json:"id"`
	Version       string `json:"version"`
	MinAppVersion string `json:"minAppVersion"`
	SchemaVersion int    `json:"schemaVersion"`
	AppVersion    string `json:"appVersion"`
	InstalledAt   string `json:"installedAt"`
}

// Installed 是 themes/ 下的一个条目。
// Theme 非空 = 解析成功；Err 非空 = 目录存在但包无效（不静默隐藏，便于前端报错）。
type Installed struct {
	Theme *Theme
	Dir   string
	Err   error
}

// Install 安装皮肤包（默认拒绝覆盖已存在的同 id，等价 force=false）。
func Install(zipPath, dataDir, appVersion string) (*Theme, error) {
	return InstallWith(zipPath, dataDir, appVersion, InstallOptions{})
}

// InstallWith 安装皮肤包：解包到临时目录 → 全量校验 → 原子移动到 themes/<id>。
// 包内脚本/二进制不执行、不落盘；theme.json 里的路径只作声明，实际写盘路径由本函数决定。
func InstallWith(zipPath, dataDir, appVersion string, opt InstallOptions) (*Theme, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("安装失败: dataDir 为空")
	}
	if strings.TrimSpace(zipPath) == "" {
		return nil, errors.New("安装失败: 皮肤包路径为空")
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("安装失败: 无法按 zip 打开 %s: %v", zipPath, err)
	}
	defer zr.Close()

	raw, err := readThemeJSON(zr.File)
	if err != nil {
		return nil, err
	}
	th, err := ParseThemeJSON(raw)
	if err != nil {
		return nil, err
	}
	// H-76：minAppVersion 门槛——不满足则拒绝安装并给可读原因。
	if CompareSemver(th.MinAppVersion, normalizeAppVersion(appVersion)) > 0 {
		return nil, fmt.Errorf("%w: 皮肤包 %q 要求 app 版本 ≥ %s，当前 %s",
			ErrVersionTooLow, th.ID, th.MinAppVersion, displayAppVersion(appVersion))
	}

	root := themesRoot(dataDir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("安装失败: 创建皮肤包目录 %s: %v", root, err)
	}
	dst := filepath.Join(root, th.ID)
	if fi, statErr := os.Lstat(dst); statErr == nil {
		if !opt.Force {
			return nil, fmt.Errorf("%w: %q 已存在于 %s（确认覆盖请带 force=true）", ErrAlreadyInstalled, th.ID, dst)
		}
		if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: %s 已存在且不是普通目录", ErrAlreadyInstalled, dst)
		}
	}

	// RV-20261213 F7：安装前清掉崩溃/断电遗留的超期临时目录（.xtheme-tmp-*，
	// 含覆盖前 stash 的 .xtheme-tmp-*.old）。只清超期的，正在安装的目录不动。
	cleanupStaleTmp(dataDir)

	tmp, err := os.MkdirTemp(dataDir, ".xtheme-tmp-")
	if err != nil {
		return nil, fmt.Errorf("安装失败: 创建临时目录: %v", err)
	}
	moved := false
	stash := tmp + ".old"
	defer func() {
		if !moved {
			_ = os.RemoveAll(tmp)
		}
		_ = os.RemoveAll(stash)
	}()

	if err := extractPackage(zr.File, tmp, th); err != nil {
		return nil, err
	}
	// theme.json 原始字节落盘（ParseThemeJSON 的 DisallowUnknownFields 已保证其结构合规）。
	if err := os.WriteFile(filepath.Join(tmp, ThemeFileName), raw, 0o644); err != nil {
		return nil, fmt.Errorf("安装失败: 写出 %s: %v", ThemeFileName, err)
	}
	// override.css 由 tokens 生成：皮肤包不得自带任意 CSS（杜绝 @import/url() 注入面）。
	if err := os.WriteFile(filepath.Join(tmp, OverrideCSSName), RenderCSS(th), 0o644); err != nil {
		return nil, fmt.Errorf("安装失败: 写出 %s: %v", OverrideCSSName, err)
	}
	meta := installedMeta{
		ID:            th.ID,
		Version:       th.Version,
		MinAppVersion: th.MinAppVersion,
		SchemaVersion: th.SchemaVersion,
		AppVersion:    displayAppVersion(appVersion),
		InstalledAt:   time.Now().UTC().Format(time.RFC3339),
	}
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("安装失败: 序列化 %s: %v", InstalledMetaName, err)
	}
	if err := os.WriteFile(filepath.Join(tmp, InstalledMetaName), append(metaBytes, '\n'), 0o644); err != nil {
		return nil, fmt.Errorf("安装失败: 写出 %s: %v", InstalledMetaName, err)
	}

	// 原子落位：同卷 rename；覆盖时旧目录先挪到 stash，落位失败则回滚。
	if _, statErr := os.Lstat(dst); statErr == nil {
		if err := os.Rename(dst, stash); err != nil {
			return nil, fmt.Errorf("安装失败: 覆盖前移走旧目录 %s: %v", dst, err)
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		if _, serr := os.Stat(stash); serr == nil {
			_ = os.Rename(stash, dst)
		}
		return nil, fmt.Errorf("安装失败: 落位 %s: %v", dst, err)
	}
	moved = true
	_ = os.RemoveAll(stash)

	th.Dir = dst
	th.InstalledAt = meta.InstalledAt
	return th, nil
}

// List 枚举 <dataDir>/themes/ 下的皮肤包（含无效条目的 Err，便于上层给出原因）。
func List(dataDir string) ([]Installed, error) {
	root := themesRoot(dataDir)
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取皮肤包目录 %s: %v", root, err)
	}
	out := make([]Installed, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		// RV-20261213 F7（复审 P2）：跳过点号目录。安装临时目录 .xtheme-tmp-* 若因
		// 崩溃残留会缺 theme.json，原实现把它当"坏皮肤"列进 UI，出现幽灵条目。
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(root, e.Name())
		item := Installed{Dir: dir}
		raw, rerr := os.ReadFile(filepath.Join(dir, ThemeFileName))
		if rerr != nil {
			item.Err = fmt.Errorf("缺少 %s", ThemeFileName)
			out = append(out, item)
			continue
		}
		th, perr := ParseThemeJSON(raw)
		if perr != nil {
			item.Err = perr
			out = append(out, item)
			continue
		}
		th.Dir = dir
		if meta, merr := readInstalledMeta(dir); merr == nil {
			th.InstalledAt = meta.InstalledAt
		}
		item.Theme = th
		out = append(out, item)
	}
	sortInstalled(out)
	return out, nil
}

// Remove 卸载皮肤包：先校验 id 与目标路径，再要求目录内确有 theme.json，
// 杜绝 "id 合法但目录名被替换成别的东西" 造成的误删。
func Remove(dataDir, id string) error {
	if !idRe.MatchString(id) {
		return fmt.Errorf("%w: id %q 必须匹配 [a-z0-9-]{2,32}（防目录穿越）", ErrInvalidPackage, id)
	}
	root := themesRoot(dataDir)
	dst := filepath.Join(root, id)
	if filepath.Dir(dst) != filepath.Clean(root) || filepath.Base(dst) != id {
		return fmt.Errorf("%w: 卸载目标越界 %q", ErrUnsafePath, dst)
	}
	fi, err := os.Lstat(dst)
	if err != nil {
		return fmt.Errorf("卸载失败: 皮肤包 %q 未安装（%s）", id, dst)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%w: %s 不是普通目录（疑似符号链接或文件）", ErrUnsafePath, dst)
	}
	if _, err := os.Stat(filepath.Join(dst, ThemeFileName)); err != nil {
		return fmt.Errorf("%w: %s 内无 %s，拒绝删除非皮肤包目录", ErrInvalidPackage, dst, ThemeFileName)
	}
	if err := os.RemoveAll(dst); err != nil {
		return fmt.Errorf("卸载失败: 删除 %s: %v", dst, err)
	}
	// 激活标记指向被删包时一并清除，避免 /ui/theme.css 注入失效皮肤。
	active := filepath.Join(root, "active.txt")
	if b, rerr := os.ReadFile(active); rerr == nil && strings.TrimSpace(string(b)) == id {
		_ = os.Remove(active)
	}
	return nil
}

func themesRoot(dataDir string) string { return filepath.Join(dataDir, "themes") }

// staleTmpTTL 是安装临时目录的保留时长（RV-20261213 F7）：超过即视为崩溃残留。
const staleTmpTTL = time.Hour

// cleanupStaleTmp 删除 dataDir 下超过 staleTmpTTL 的 `.xtheme-tmp-*` 残留
// （崩溃/断电遗留；覆盖前 stash 的 `.xtheme-tmp-*.old` 同前缀一并清理）。
// 返回实际删除的条目数，供调用方/测试观测；清理失败不影响安装（fail-soft）。
func cleanupStaleTmp(dataDir string) int {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return 0
	}
	now := time.Now()
	removed := 0
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".xtheme-tmp-") {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		if now.Sub(info.ModTime()) < staleTmpTTL {
			continue // 未超期：可能是并发安装的在用目录
		}
		if err := os.RemoveAll(filepath.Join(dataDir, e.Name())); err == nil {
			removed++
		}
	}
	return removed
}

func displayAppVersion(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "(未知)"
	}
	return s
}

func sortInstalled(items []Installed) {
	sort.SliceStable(items, func(i, j int) bool {
		return installedID(items[i]) < installedID(items[j])
	})
}

func installedID(it Installed) string {
	if it.Theme != nil {
		return it.Theme.ID
	}
	return filepath.Base(it.Dir)
}

func readInstalledMeta(dir string) (installedMeta, error) {
	var meta installedMeta
	b, err := os.ReadFile(filepath.Join(dir, InstalledMetaName))
	if err != nil {
		return meta, err
	}
	if err := json.Unmarshal(b, &meta); err != nil {
		return meta, err
	}
	return meta, nil
}

// readThemeJSON 从 zip 取出根 theme.json；顺带对全部条目名做安全预检（fail-closed）。
func readThemeJSON(files []*zip.File) ([]byte, error) {
	var hit *zip.File
	for _, f := range files {
		p, err := cleanZipPath(f.Name)
		if err != nil {
			return nil, err
		}
		if p == ThemeFileName {
			if hit != nil {
				return nil, fmt.Errorf("%w: 包内出现多个 %s，无法确定以哪份为准", ErrInvalidPackage, ThemeFileName)
			}
			hit = f
		}
	}
	if hit == nil {
		return nil, fmt.Errorf("%w: 皮肤包根缺少 %s（.xtheme 必须是 zip，且根含 theme.json）",
			ErrInvalidPackage, ThemeFileName)
	}
	if hit.UncompressedSize64 > MaxThemeJSONBytes {
		return nil, fmt.Errorf("%w: %s 超过 %d 字节上限", ErrInvalidPackage, ThemeFileName, MaxThemeJSONBytes)
	}
	rc, err := hit.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: 打开 %s: %v", ErrInvalidPackage, ThemeFileName, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, MaxThemeJSONBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: 读取 %s: %v", ErrInvalidPackage, ThemeFileName, err)
	}
	if len(b) > MaxThemeJSONBytes {
		return nil, fmt.Errorf("%w: %s 超过 %d 字节上限", ErrInvalidPackage, ThemeFileName, MaxThemeJSONBytes)
	}
	return b, nil
}

// extractPackage 把 assets/ 落进临时目录；其余条目按规范忽略（可执行文件额外告警）。
func extractPackage(files []*zip.File, dstDir string, th *Theme) error {
	declared := make(map[string]bool, len(th.Assets))
	for _, a := range th.Assets {
		declared[a] = true
	}
	found := make(map[string]bool, len(th.Assets))
	var total int64
	for _, f := range files {
		p, err := cleanZipPath(f.Name)
		if err != nil {
			return err
		}
		if p == "" {
			continue
		}
		if f.FileInfo().Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: 符号链接条目 %q 不允许", ErrUnsafePath, f.Name)
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") {
			continue
		}
		if p == ThemeFileName {
			continue // 已单独校验，稍后由 Install 落盘
		}
		if rel, ok := strings.CutPrefix(p, AssetsDirName+"/"); ok {
			if strings.Contains(rel, "/") {
				return fmt.Errorf("%w: assets/ 只允许平铺文件，收到 %q", ErrInvalidPackage, f.Name)
			}
			// assets/ 下的非图片（尤其脚本/二进制）按规范 §1 忽略并告警，不落盘。
			if !isAssetFileName(rel) {
				if isExecutableName(rel) {
					th.Warnings = append(th.Warnings,
						fmt.Sprintf("已忽略可执行文件 %q（皮肤包不得携带可执行内容，未落盘）", f.Name))
					continue
				}
				return fmt.Errorf("%w: assets/ 下文件 %q 只允许 png/jpg/webp", ErrInvalidPackage, f.Name)
			}
			if !declared[rel] {
				return fmt.Errorf("%w: assets/ 下存在未在 assets 列表声明的文件 %q", ErrInvalidPackage, f.Name)
			}
			if found[rel] {
				return fmt.Errorf("%w: 资产 %q 在包内重复出现", ErrInvalidPackage, rel)
			}
			// RV-20261213 F6：声明大小只用于"明显超限"的快速失败，**不再计入总量**。
			if size := int64(f.UncompressedSize64); size > MaxAssetBytes {
				return fmt.Errorf("%w: 资产 %q 声明大小 %d 字节超过单文件上限 %d 字节",
					ErrInvalidPackage, rel, size, MaxAssetBytes)
			}
			written, err := extractFile(f, filepath.Join(dstDir, AssetsDirName, rel), MaxAssetBytes)
			if err != nil {
				return err
			}
			// RV-20261213 F6（复审 P2）：总量按 io.Copy 的**实际写入字节**累加。
			// 原实现按 UncompressedSize64 累加，上限取决于包内自报数字；实测值才是
			// 真正落在磁盘上的量（单文件仍有 LimitReader 双保险）。超限即中止，
			// 由 InstallWith 的 defer 删除临时目录。
			total += written
			if total > MaxTotalAssetBytes {
				return fmt.Errorf("%w: 资产累计写入 %d 字节超过解包总量上限 %d 字节（按实际写入字节统计，不采信 zip 声明大小）",
					ErrInvalidPackage, total, MaxTotalAssetBytes)
			}
			found[rel] = true
			continue
		}
		if isExecutableName(p) {
			th.Warnings = append(th.Warnings,
				fmt.Sprintf("已忽略可执行文件 %q（皮肤包不得携带可执行内容，未落盘）", f.Name))
		}
		// 其余条目（LICENSE/说明等）按规范 §1 一律忽略。
	}
	var missing []string
	for _, a := range th.Assets {
		if !found[a] {
			missing = append(missing, a)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: assets 声明了但包内缺失: %s", ErrInvalidPackage, strings.Join(missing, ", "))
	}
	return nil
}

// assetEntryOpener 打开 zip 条目的读取器（生产恒为 f.Open，零行为差异）。
//
// RV-20261213 F6：提成包内变量只为让单测能注入"声明大小 ≠ 实际写入字节"的条目。
// Go 的 archive/zip 读取侧会用 UncompressedSize64 与 CRC 把这种包整体挡掉
// （多写 io.ErrUnexpectedEOF、少写 io.ErrUnexpectedEOF/校验错），因此"声明造假"
// 无法从磁盘构造出可读样本；要证明总量取的是实际写入字节，只能靠替身注入。
var assetEntryOpener = func(f *zip.File) (io.ReadCloser, error) { return f.Open() }

// extractFile 落盘单个资产，返回**实际写入的字节数**（RV-20261213 F6：调用方按它
// 累加总量）。limit 仍以 LimitReader(limit+1) 硬顶，不采信声明大小。
func extractFile(f *zip.File, dst string, limit int64) (int64, error) {
	rc, err := assetEntryOpener(f)
	if err != nil {
		return 0, fmt.Errorf("%w: 打开条目 %q: %v", ErrInvalidPackage, f.Name, err)
	}
	defer rc.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, fmt.Errorf("安装失败: 创建资产目录: %v", err)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, fmt.Errorf("安装失败: 写出资产条目 %q: %v", f.Name, err)
	}
	n, cpErr := io.Copy(out, io.LimitReader(rc, limit+1))
	closeErr := out.Close()
	if cpErr != nil {
		return n, fmt.Errorf("安装失败: 写出资产条目 %q: %v", f.Name, cpErr)
	}
	if closeErr != nil {
		return n, fmt.Errorf("安装失败: 关闭资产条目 %q: %v", f.Name, closeErr)
	}
	if n > limit {
		return n, fmt.Errorf("%w: 条目 %q 解压后超过 %d 字节上限（实测 %d）",
			ErrInvalidPackage, f.Name, limit, n)
	}
	return n, nil
}

// cleanZipPath 规范化 zip 条目名；不安全即返回 ErrUnsafePath（整包拒绝）。
func cleanZipPath(name string) (string, error) {
	raw := strings.ReplaceAll(name, `\`, "/")
	if strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("%w: 条目名含 NUL 字节", ErrUnsafePath)
	}
	if strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("%w: 绝对路径条目 %q", ErrUnsafePath, name)
	}
	if len(raw) >= 2 && raw[1] == ':' {
		return "", fmt.Errorf("%w: 盘符路径条目 %q", ErrUnsafePath, name)
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: 路径穿越条目 %q", ErrUnsafePath, name)
		}
	}
	p := path.Clean(raw)
	if p == "." || p == "" {
		return "", nil
	}
	if p == ".." || strings.HasPrefix(p, "../") {
		return "", fmt.Errorf("%w: 路径穿越条目 %q", ErrUnsafePath, name)
	}
	return p, nil
}

var executableExts = map[string]struct{}{
	".exe": {}, ".dll": {}, ".sys": {}, ".scr": {}, ".com": {}, ".msi": {}, ".msix": {},
	".bat": {}, ".cmd": {}, ".ps1": {}, ".psm1": {}, ".vbs": {}, ".vbe": {}, ".wsf": {}, ".hta": {},
	".js": {}, ".jse": {}, ".py": {}, ".pl": {}, ".rb": {}, ".sh": {}, ".bash": {},
	".jar": {}, ".so": {}, ".dylib": {}, ".bin": {}, ".apk": {},
}

func isExecutableName(p string) bool {
	_, ok := executableExts[strings.ToLower(path.Ext(p))]
	return ok
}

// isAssetFileName 判断文件名是否为规范允许的资产类型（png/jpg/webp）。
func isAssetFileName(p string) bool {
	return assetRe.MatchString(path.Base(p))
}

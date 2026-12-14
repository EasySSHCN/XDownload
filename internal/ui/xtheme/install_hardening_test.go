package xtheme

// RV-20261213 F6/F7/F10 回归（复审报告-20261213-代码 §3）：
//   F6  资产总量按 io.Copy **实际写入字节**累加（不再采信 UncompressedSize64）；
//       超限即中止并删除临时目录。
//   F7  List() 跳过点号目录；安装前清理超过 1 小时的 .xtheme-tmp-*。
//   F10 拒绝 Windows 保留设备名（CON/PRN/AUX/NUL/COM1-9/LPT1-9，含带扩展名形式）。
//
// 抽验方法（"故意弄坏就会红"，见报告 §5 口径）：
//   - F6：把 extractPackage 改回 `total += int64(f.UncompressedSize64)` 并去掉
//     `total += written` → TestInstallTotalBudgetCountsActualBytes 变绿（红→绿），
//     即该用例确实守住了修复；
//   - F7：删掉 List 里的 `strings.HasPrefix(e.Name(), ".")` 跳过分支 →
//     TestListSkipsDotDirs 红；删掉 cleanupStaleTmp(dataDir) 调用 → TestInstallCleansStaleTmp 红；
//   - F10：删掉 Validate 里的 isReservedDeviceName 判定 → TestParseRejectsReservedDeviceNames 红。

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// F6：单文件都在 2MB 以内，但 20 个资产的实际写入量累计超过 32MB 总量上限。
//
// Go 的 zip reader 会用 UncompressedSize64 + CRC 挡住"声明 ≠ 实际"的包，无法从磁盘
// 构造样本，故用包内可替换的 assetEntryOpener 注入"每个条目实际写出 1.7MB"的读取器
// （主题声明里每个资产只有 20 字节）。旧实现按声明累加 → 20×20B 远低于上限 → 安装
// 成功；修复后按实际字节累加 → 34MB 超限 → 中止。
func TestInstallTotalBudgetCountsActualBytes(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")

	assets := make(map[string][]byte, MaxAssets)
	names := make([]string, 0, MaxAssets)
	for i := 0; i < MaxAssets; i++ { // 20 个资产 = 条目数上限
		name := fmt.Sprintf("a%d.png", i)
		names = append(names, name)
		assets[name] = pngBytes()
	}
	pkg := makePkg(t, dir, "total.xtheme", map[string]any{"assets": names}, assets)

	orig := assetEntryOpener
	defer func() { assetEntryOpener = orig }()
	const actual = 1700 * 1024 // 单文件 < MaxAssetBytes(2MB)；20 个 = 34MB > 32MB
	assetEntryOpener = func(*zip.File) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(make([]byte, actual))), nil
	}

	_, err := Install(pkg, dataDir, "1.4.19")
	if err == nil {
		t.Fatalf("实际写入 %d 字节（> 上限 %d）应中止安装，实际成功", MaxAssets*int64(actual), MaxTotalAssetBytes)
	}
	if !errors.Is(err, ErrInvalidPackage) || !strings.Contains(err.Error(), "总量上限") {
		t.Fatalf("应按实际写入字节报总量上限错误，实际: %v", err)
	}
	assertNotInstalled(t, dataDir, "aurora")
}

// F7：崩溃残留的 .xtheme-tmp-* 不得作为"坏皮肤"列进 List()。
func TestListSkipsDotDirs(t *testing.T) {
	dataDir := t.TempDir()
	root := filepath.Join(dataDir, "themes")
	if err := os.MkdirAll(filepath.Join(root, ".xtheme-tmp-crash"), 0o755); err != nil {
		t.Fatalf("创建残留临时目录: %v", err)
	}
	// 残留目录里放一份"半成品"（无 theme.json）——旧实现会把它当坏皮肤列出。
	if err := os.WriteFile(filepath.Join(root, ".xtheme-tmp-crash", OverrideCSSName), []byte("x"), 0o644); err != nil {
		t.Fatalf("写残留文件: %v", err)
	}

	pkg := makePkg(t, t.TempDir(), "aurora.xtheme", nil, map[string][]byte{"bg.png": pngBytes()})
	if _, err := Install(pkg, dataDir, "1.4.19"); err != nil {
		t.Fatalf("安装正常包失败: %v", err)
	}

	items, err := List(dataDir)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, it := range items {
		if strings.HasPrefix(filepath.Base(it.Dir), ".") {
			t.Fatalf("点号目录被当成皮肤列出: %s（err=%v）", it.Dir, it.Err)
		}
	}
	if len(items) != 1 || items[0].Theme == nil || items[0].Theme.ID != "aurora" {
		t.Fatalf("List 结果异常: %+v", items)
	}
}

// F7：安装前清理超过 1 小时的 .xtheme-tmp-*；未超期的保留（可能是并发安装在用）。
func TestInstallCleansStaleTmp(t *testing.T) {
	dataDir := t.TempDir()
	stale := filepath.Join(dataDir, ".xtheme-tmp-stale")
	fresh := filepath.Join(dataDir, ".xtheme-tmp-fresh")
	for _, d := range []string{stale, fresh} {
		if err := os.MkdirAll(filepath.Join(d, "assets"), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, past, past); err != nil {
		t.Fatalf("Chtimes stale: %v", err)
	}

	pkg := makePkg(t, t.TempDir(), "aurora.xtheme", nil, map[string][]byte{"bg.png": pngBytes()})
	if _, err := Install(pkg, dataDir, "1.4.19"); err != nil {
		t.Fatalf("安装失败: %v", err)
	}

	if _, err := os.Stat(stale); err == nil {
		t.Fatalf("超过 %v 的临时目录应在安装前被清理: %s", staleTmpTTL, stale)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("未超期的临时目录不应被清理: %v", err)
	}
	_ = os.RemoveAll(fresh) // 清理测试自身残留，保持 dataDir 干净
}

// F10：资产名与主题 id 命中 Windows 保留设备名即拒绝，并给出可读原因。
func TestParseRejectsReservedDeviceNames(t *testing.T) {
	// 资产名：都符合 assetRe（[A-Za-z0-9][A-Za-z0-9._-]*.(png|jpg|webp)），
	// 但会被 Windows 解析成设备 → 必须拒绝。
	badAssets := []string{
		"CON.png", "con.png", "PRN.png", "AUX.png", "NUL.png",
		"COM1.png", "COM9.jpg", "LPT1.webp", "lpt9.png", "Nul.png",
	}
	for _, a := range badAssets {
		t.Run("asset/"+a, func(t *testing.T) {
			m := themeMap("aurora")
			m["assets"] = []string{a}
			_, err := ParseThemeJSON(mustJSON(t, m))
			if err == nil {
				t.Fatalf("资产名 %q 是 Windows 保留设备名，应拒绝", a)
			}
			if !errors.Is(err, ErrInvalidPackage) || !strings.Contains(err.Error(), "保留设备名") {
				t.Fatalf("应报可读的保留设备名错误，实际: %v", err)
			}
		})
	}

	// 主题 id 会直接当目录名（themes/<id>），同样要拒绝。
	for _, id := range []string{"con", "nul", "aux", "com1", "lpt9"} {
		t.Run("id/"+id, func(t *testing.T) {
			_, err := ParseThemeJSON(mustJSON(t, themeMap(id)))
			if err == nil {
				t.Fatalf("主题 id %q 是 Windows 保留设备名，应拒绝", id)
			}
			if !errors.Is(err, ErrInvalidPackage) || !strings.Contains(err.Error(), "保留设备名") {
				t.Fatalf("应报可读的保留设备名错误，实际: %v", err)
			}
		})
	}

	// 反向保护：名字里只是"以保留名开头/包含保留名"的正常文件名不得误杀。
	goodAssets := []string{"console.png", "null.png", "con1.png", "com10.png", "lpt10.png", "aux-1.png", "nul_2.png"}
	for _, a := range goodAssets {
		t.Run("ok/"+a, func(t *testing.T) {
			m := themeMap("aurora")
			m["assets"] = []string{a}
			if _, err := ParseThemeJSON(mustJSON(t, m)); err != nil {
				t.Fatalf("正常资产名 %q 不应被拒: %v", a, err)
			}
		})
	}
	for _, id := range []string{"console", "null", "con1", "com10"} {
		t.Run("okid/"+id, func(t *testing.T) {
			if _, err := ParseThemeJSON(mustJSON(t, themeMap(id))); err != nil {
				t.Fatalf("正常 id %q 不应被拒: %v", id, err)
			}
		})
	}
}

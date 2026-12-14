// smoke_helper_test.go：M3 判据 scripts/xtheme-smoke.ps1 的驱动器（2026-12-13）。
//
// 为什么用测试文件而不是临时 Go 程序：internal/ui/xtheme 是 internal 包，
// 仓库外（%TEMP%）的临时程序受 Go 的 internal 可见性规则限制无法 import；
// 因此由本用例直接调用真实 Install/List/Remove，既不复制实现，也不改生产代码。
//
// 只在环境变量齐备时执行，常规 `go test ./...` 直接 Skip（不产生任何副作用）：
//
//	XTHEME_SMOKE_ZIP     皮肤包绝对路径（zip）
//	XTHEME_SMOKE_DATADIR 临时 dataDir（由脚本创建与清理）
//	XTHEME_SMOKE_APPVER  入口 app 版本（默认 1.4.19）
//	XTHEME_SMOKE_ID      期望的皮肤包 id（默认 smoke-aurora）
//
// 输出协议（脚本逐行解析，一行一步）：
//
//	XTHEME-STEP=<install|list|reinstall|remove|list-empty> result=PASS|FAIL reason=…
package xtheme

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestXthemeSmokeHelper(t *testing.T) {
	zipPath := strings.TrimSpace(os.Getenv("XTHEME_SMOKE_ZIP"))
	dataDir := strings.TrimSpace(os.Getenv("XTHEME_SMOKE_DATADIR"))
	if zipPath == "" || dataDir == "" {
		t.Skip("XTHEME_SMOKE_ZIP/XTHEME_SMOKE_DATADIR 未设置：本用例只由 scripts/xtheme-smoke.ps1 驱动")
	}
	appVer := strings.TrimSpace(os.Getenv("XTHEME_SMOKE_APPVER"))
	if appVer == "" {
		appVer = "1.4.19"
	}
	wantID := strings.TrimSpace(os.Getenv("XTHEME_SMOKE_ID"))
	if wantID == "" {
		wantID = "smoke-aurora"
	}

	step := func(name string, pass bool, reason string) {
		if pass {
			fmt.Printf("XTHEME-STEP=%s result=PASS\n", name)
			return
		}
		fmt.Printf("XTHEME-STEP=%s result=FAIL reason=%s\n", name, oneLine(reason))
		t.Errorf("step %s failed: %s", name, reason)
	}

	// 1) install：真实 Install（默认 force=false）
	th, err := Install(zipPath, dataDir, appVer)
	if err != nil {
		step("install", false, err.Error())
		// 安装失败后续步骤没有意义，仍显式补齐以免脚本把"缺行"当通过。
		step("list", false, "install-failed")
		step("reinstall", false, "install-failed")
		step("remove", false, "install-failed")
		step("list-empty", false, "install-failed")
		return
	}
	if th.ID != wantID {
		step("install", false, fmt.Sprintf("id=%q want=%q", th.ID, wantID))
	} else {
		step("install", true, "")
		fmt.Printf("XTHEME-NOTE=dir=%s\n", th.Dir)
	}

	// 安装产物核对（override.css / installed.json 由安装器生成，不是包内自带）。
	for _, name := range []string{ThemeFileName, OverrideCSSName, InstalledMetaName} {
		if _, statErr := os.Stat(filepath.Join(th.Dir, name)); statErr != nil {
			fmt.Printf("XTHEME-NOTE=missing-artifact name=%s err=%s\n", name, oneLine(statErr.Error()))
		}
	}

	// 2) list：枚举里应出现该 id 且解析成功
	items, lerr := List(dataDir)
	listHit := false
	if lerr != nil {
		step("list", false, lerr.Error())
	} else {
		for _, it := range items {
			if it.Theme != nil && it.Theme.ID == wantID {
				listHit = true
				fmt.Printf("XTHEME-NOTE=list id=%s version=%s dir=%s\n", it.Theme.ID, it.Theme.Version, it.Dir)
			}
		}
		step("list", listHit, fmt.Sprintf("want id %q among %d item(s)", wantID, len(items)))
	}

	// 3) reinstall：同 id 再装应被拒绝（ErrAlreadyInstalled）
	_, dupErr := Install(zipPath, dataDir, appVer)
	rejected := errors.Is(dupErr, ErrAlreadyInstalled)
	if rejected {
		fmt.Printf("XTHEME-NOTE=reinstall rejected=%s\n", oneLine(dupErr.Error()))
	} else {
		fmt.Printf("XTHEME-NOTE=reinstall err=%v\n", dupErr)
	}
	step("reinstall", rejected, fmt.Sprintf("expected ErrAlreadyInstalled, got %v", dupErr))

	// 4) remove
	if rerr := Remove(dataDir, wantID); rerr != nil {
		step("remove", false, rerr.Error())
	} else {
		step("remove", true, "")
	}

	// 5) list-empty：卸载后 themes/ 下应为空
	items2, lerr2 := List(dataDir)
	if lerr2 != nil {
		step("list-empty", false, lerr2.Error())
	} else {
		step("list-empty", len(items2) == 0, fmt.Sprintf("want 0 item(s), got %d", len(items2)))
	}
}

// oneLine 把多行错误压成一行，保证脚本按行解析不被换行打断。
func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

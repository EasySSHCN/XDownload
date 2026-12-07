package main

// extload.go —— R-20261207-008 ③：扩展启动加载接线（终审遗留收敛 A3 分步交付
// 的装载段）。
//
// 启动扫描 <dataDir>/extensions/ 下已装扩展目录（每目录一份 manifest.json +
// index.js），逐个经 author/name 白名单校验后 LoadExtensionWithStorage 装载到
// 进程级 Engine。单个扩展失败只记日志、不阻断主程序启动；存储子目录
// <dataDir>/ext/<author@name>/ 在拼路径前必须先过路径安全校验（终审 A3：
// manifest 的 author/name 当前未校验，伪造值可携带 ../ 做路径穿越）。
// 本文件只负责装载；RunOnResolve/RunOnDone 挂点由后续接线批次接入。
//
// 分层口径：internal/ext 的 ParseManifest 只管 manifest 结构合法（author/name
// 非空即可，引擎本身不拼路径）；"哪些字符能进存储路径"是接线层的职责，故
// validExtID 留在本文件，manifest 解析则复用 ext.ParseManifest——不另立一份
// 只认 name/author 的私有结构体去和权威 schema 抢漂移。
//
// 注意：author/name 白名单校验在调用层（接线层）完成，internal/ext 包零改动。

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/xdownload/xdownload/internal/ext"
)

// extEngine 进程级扩展运行引擎（启动加载一次；后续挂点批次直接取用）。
var extEngine *ext.Engine

// windowsReservedNames Windows 保留设备名（不分大小写；可带扩展名，如 CON.txt）。
var windowsReservedNames = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true,
	"com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true,
	"lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

// validExtID 扩展标识白名单（终审 A3 路径安全校验）：仅允许字母数字与 . _ -
// （分隔符、盘符、空白、Win32 非法字符由白名单字符集天然排除），且不得为
// "." / ".."、Windows 保留设备名、末尾为点（Win32 剥离语义会静默改写目录名）。
// name/author 任一不过即拒绝装载，绝不进路径推导。
func validExtID(part string) bool {
	if part == "" || part == "." || part == ".." {
		return false
	}
	for _, r := range part {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	if strings.HasSuffix(part, ".") {
		return false
	}
	base := strings.ToLower(part)
	if i := strings.IndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	return !windowsReservedNames[base]
}

// logWriter 把扩展引擎的行式输出（console.log 等）接进主程序日志
// （xdownload.log，经 logf）——与"ext: 加载失败"等接线日志同一个落点；
// 桌面模式下 os.Stdout 无人可见，扩展自带的诊断信息会直接丢失。
type logWriter struct {
	log func(string, ...any)
}

func (w logWriter) Write(p []byte) (int, error) {
	w.log("ext: %s", strings.TrimRight(string(p), "\r\n"))
	return len(p), nil
}

// loadExtensions 扫描并装载已装扩展，返回成功装载个数。目录不存在 = 未安装
// 任何扩展，静默零行为；单个扩展失败只记日志、不阻断启动。
func loadExtensions(dataDir string, log func(string, ...any)) int {
	extDir := filepath.Join(dataDir, "extensions")
	entries, err := os.ReadDir(extDir)
	if err != nil {
		return 0
	}
	if extEngine == nil {
		extEngine = ext.NewEngine(logWriter{log: log})
	}
	loaded := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(extDir, e.Name())
		// manifest 用 ext.ParseManifest 解析+校验（权威 schema，单一来源）；
		// 装载阶段引擎会再读一次（启动期一次性小文件，不值得为省一次读盘
		// 给引擎新开"传入已解析 manifest"的 API）。
		raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
		if err != nil {
			log("ext: 跳过 %s（读 manifest 失败）: %v", e.Name(), err)
			continue
		}
		m, err := ext.ParseManifest(raw)
		if err != nil {
			log("ext: 跳过 %s（manifest 校验失败）: %v", e.Name(), err)
			continue
		}
		// 终审 A3：author/name 进存储路径 <dataDir>/ext/<author@name>/ 前置白名单校验
		if !validExtID(m.Author) || !validExtID(m.Name) {
			log("ext: 跳过 %s（author/name 含路径非法字符）: author=%q name=%q", e.Name(), m.Author, m.Name)
			continue
		}
		store := filepath.Join(dataDir, "ext", m.Author+"@"+m.Name)
		if _, err := extEngine.LoadExtensionWithStorage(dir, store); err != nil {
			log("ext: 加载失败 %s: %v", e.Name(), err)
			continue
		}
		loaded++
		log("ext: 已加载扩展 author=%q name=%q dir=%s", m.Author, m.Name, e.Name())
	}
	return loaded
}

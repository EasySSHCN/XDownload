package ext

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
)

// ResourceRequest is the resolve-phase input handed to extensions.
type ResourceRequest struct {
	URL     string
	Headers map[string]string
}

// ResourceFile is one concrete download candidate produced by onResolve.
type ResourceFile struct {
	URL  string
	Name string
	Size int64
}

// Resource is the resolve-phase output.
type Resource struct {
	Files []ResourceFile
}

// Task describes a finished download handed to onDone. Matching for the
// onDone event uses Name.
type Task struct {
	ID   string
	Name string
	Path string
	Size int64
}

// Extension is one loaded extension directory: parsed manifest, compiled
// index.js and its dedicated goja runtime. Settings starts as the manifest
// defaults; the host may overwrite entries before running hooks.
type Extension struct {
	Dir      string
	Manifest *Manifest
	Settings map[string]interface{}

	logger  *Logger
	runtime *goja.Runtime
	// rules 按事件预编译的 match 正则（LoadExtension 一次编译，钩子调用零重编译；
	// R-20261207 终审修正：此前 matchHit 每次调用都重新 regexp.Compile）。
	rules map[string][]*regexp.Regexp
	// cookies 是本扩展私有的 cookie jar（R-20261207-010）：fetch 自动携带/
	// 回写，ctx.cookies 手动读写；持久化位置随数据目录绑定（见
	// LoadExtensionWithStorage），跨扩展结构性隔离。
	cookies *CookieStore
	// fetchTimeout 是 ctx.fetch 的整次交换超时（连接+响应头+读体）。实例级
	// 字段（R-20261207-008）：测试收窄单实例超时不再需要可变的包级全局，
	// 消除包级测试缝；生产路径恒为 defaultFetchTimeout。
	fetchTimeout time.Duration
	// mu 串行化钩子调用：goja.Runtime 非线程安全，并发 RunOnResolve/RunOnDone
	// 是数据竞争（R-20261207 终审补强；宿主覆写 Settings 仍须避开钩子执行期）。
	mu sync.Mutex
}

// Engine loads extensions and dispatches hook calls. Each Extension owns a
// single goja.Runtime reused across hook invocations, so extensions are
// isolated from one another while keeping their own globals warm.
type Engine struct {
	out io.Writer
}

// NewEngine returns an engine that writes extension logs to out (nil means
// io.Discard).
func NewEngine(out io.Writer) *Engine {
	if out == nil {
		out = io.Discard
	}
	return &Engine{out: out}
}

// LoadExtension reads dir/manifest.json and dir/index.js, validates both
// and compiles the script into a fresh goja runtime. The extension gets an
// in-memory cookie jar (no persistence); use LoadExtensionWithStorage to
// bind a data directory.
func (e *Engine) LoadExtension(dir string) (*Extension, error) {
	return e.loadExtension(dir, "")
}

// LoadExtensionWithStorage loads an extension bound to a persistent data
// directory: the cookie jar hydrates from dataDir/cookie-store.json and
// every jar mutation is persisted back (atomic tmp+rename, same scheme as
// the KV Storage). dataDir is created on demand by the first save.
func (e *Engine) LoadExtensionWithStorage(dir, dataDir string) (*Extension, error) {
	if dataDir == "" {
		return nil, fmt.Errorf("ext: LoadExtensionWithStorage: dataDir is required (use LoadExtension for memory-only jars)")
	}
	return e.loadExtension(dir, filepath.Join(dataDir, "cookie-store.json"))
}

func (e *Engine) loadExtension(dir, cookiePath string) (*Extension, error) {
	manifestRaw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("ext: load extension %s: %w", dir, err)
	}
	m, err := ParseManifest(manifestRaw)
	if err != nil {
		return nil, fmt.Errorf("ext: load extension %s: %w", dir, err)
	}
	rules, err := compileMatchRules(m)
	if err != nil {
		return nil, fmt.Errorf("ext: load extension %s: %w", dir, err)
	}
	scriptRaw, err := os.ReadFile(filepath.Join(dir, "index.js"))
	if err != nil {
		return nil, fmt.Errorf("ext: load extension %s: %w", dir, err)
	}

	ext := &Extension{
		Dir:          dir,
		Manifest:     m,
		Settings:     defaultSettings(m),
		logger:       NewLogger(e.out, m.Author, m.Name),
		rules:        rules,
		cookies:      NewCookieStore(cookiePath),
		fetchTimeout: defaultFetchTimeout,
	}
	if cookiePath != "" {
		if err := ext.cookies.Load(); err != nil {
			return nil, err
		}
	}
	ext.runtime, err = e.initRuntime(ext)
	if err != nil {
		return nil, err
	}
	prog, err := goja.Compile(filepath.ToSlash(filepath.Join(dir, "index.js")), string(scriptRaw), false)
	if err != nil {
		return nil, fmt.Errorf("ext: load extension %s: compile index.js: %w", dir, err)
	}
	if _, err := ext.runtime.RunProgram(prog); err != nil {
		return nil, fmt.Errorf("ext: load extension %s: run index.js: %w", dir, err)
	}
	return ext, nil
}

func defaultSettings(m *Manifest) map[string]interface{} {
	out := make(map[string]interface{}, len(m.Settings))
	for _, s := range m.Settings {
		out[s.Name] = s.Default
	}
	return out
}

// initRuntime builds the extension runtime and injects console.log backed
// by the extension's prefixed logger.
func (e *Engine) initRuntime(ext *Extension) (*goja.Runtime, error) {
	rt := goja.New()
	console := rt.NewObject()
	if err := console.Set("log", func(call goja.FunctionCall) goja.Value {
		parts := make([]string, 0, len(call.Arguments))
		for _, a := range call.Arguments {
			parts = append(parts, a.String())
		}
		ext.logger.Println(strings.Join(parts, " "))
		return goja.Undefined()
	}); err != nil {
		return nil, fmt.Errorf("ext: init console: %w", err)
	}
	if err := rt.Set("console", console); err != nil {
		return nil, fmt.Errorf("ext: init console: %w", err)
	}
	return rt, nil
}

// matchHit reports whether any precompiled rule for event matches target.
// 无该事件的规则 = 不命中（钩子 skip）。
func matchHit(ext *Extension, event, target string) bool {
	for _, re := range ext.rules[event] {
		if re.MatchString(target) {
			return true
		}
	}
	return false
}

// hookFunc resolves the named hook from the extension runtime.
func (ext *Extension) hookFunc(name string) (goja.Callable, error) {
	v := ext.runtime.Get(name)
	fn, ok := goja.AssertFunction(v)
	if !ok {
		return nil, fmt.Errorf("ext: %s: index.js does not define function %s", ext.dirLabel(), name)
	}
	return fn, nil
}

func (ext *Extension) dirLabel() string {
	return ext.Manifest.Author + "@" + ext.Manifest.Name
}

// setStringMap copies a Go map into a fresh JS object attached to target.
func setStringMap(rt *goja.Runtime, target *goja.Object, key string, m map[string]string) {
	obj := rt.NewObject()
	for k, v := range m {
		_ = obj.Set(k, v)
	}
	_ = target.Set(key, obj)
}

// buildCtx assembles the hook context object. R-20261207-010 adds the
// network surface: ctx.fetch(url, opts) and ctx.cookies {get,set}.
func (ext *Extension) buildCtx() *goja.Object {
	rt := ext.runtime
	ctx := rt.NewObject()
	ctx.Set("settings", func() *goja.Object {
		st := rt.NewObject()
		for k, v := range ext.Settings {
			_ = st.Set(k, v)
		}
		return st
	}())
	ctx.Set("fetch", func(call goja.FunctionCall) goja.Value {
		return ext.jsFetch(call)
	})
	ctx.Set("cookies", ext.buildCookiesAPI())
	return ctx
}

// buildCookiesAPI exposes the manual cookie surface: get(name) -> value|null
// and set(name, value, opts{domain,path,maxAge}).
func (ext *Extension) buildCookiesAPI() *goja.Object {
	rt := ext.runtime
	api := rt.NewObject()
	_ = api.Set("get", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 1 {
			return goja.Null()
		}
		if v, ok := ext.cookies.Get(jsString(call.Arguments[0].Export())); ok {
			return rt.ToValue(v)
		}
		return goja.Null()
	})
	_ = api.Set("set", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 2 {
			jsThrow(rt, errors.New("cookies.set: name and value are required"))
		}
		name := jsString(call.Arguments[0].Export())
		value := jsString(call.Arguments[1].Export())
		var opts ManualCookieOpts
		if len(call.Arguments) >= 3 && !goja.IsUndefined(call.Arguments[2]) && !goja.IsNull(call.Arguments[2]) {
			raw, ok := call.Arguments[2].Export().(map[string]interface{})
			if !ok {
				jsThrow(rt, errors.New("cookies.set: opts must be an object"))
			}
			opts.Domain = jsString(raw["domain"])
			opts.Path = jsString(raw["path"])
			opts.MaxAge = jsInt64(raw["maxAge"])
		}
		if err := ext.cookies.SetManual(name, value, opts); err != nil {
			jsThrow(rt, err)
		}
		return goja.Undefined()
	})
	return api
}

// exportFiles converts res.files (JS array of {url,name,size}) into Go
// ResourceFiles. Entries without a usable URL are skipped; a non-array
// value is an error.
func (ext *Extension) exportFiles(res *goja.Object) ([]ResourceFile, error) {
	filesVal := res.Get("files")
	if filesVal == nil || goja.IsUndefined(filesVal) || goja.IsNull(filesVal) {
		return nil, nil
	}
	raw := filesVal.Export()
	arr, ok := raw.([]interface{})
	if !ok {
		return nil, fmt.Errorf("ext: %s: res.files must be an array, got %T", ext.dirLabel(), raw)
	}
	var files []ResourceFile
	for _, item := range arr {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		url := jsString(m["url"])
		if url == "" {
			continue
		}
		files = append(files, ResourceFile{
			URL:  url,
			Name: jsString(m["name"]),
			Size: jsInt64(m["size"]),
		})
	}
	return files, nil
}

// RunOnResolve dispatches the onResolve hook. When no onResolve rule
// matches req.URL the call is skipped: (nil, true, nil). When rules match
// but the script lacks the hook, an error is returned.
func (e *Engine) RunOnResolve(ext *Extension, req *ResourceRequest) (res *Resource, skipped bool, err error) {
	if req == nil {
		return nil, false, fmt.Errorf("ext: RunOnResolve: req is nil")
	}
	if !matchHit(ext, EventOnResolve, req.URL) {
		return nil, true, nil
	}

	// 同一扩展的 goja.Runtime 全程持锁串行使用（含 hookFunc 的 runtime.Get）。
	ext.mu.Lock()
	defer ext.mu.Unlock()

	fn, err := ext.hookFunc(EventOnResolve)
	if err != nil {
		return nil, false, err
	}

	ctx := ext.buildCtx()
	reqObj := ext.runtime.NewObject()
	reqObj.Set("url", req.URL)
	setStringMap(ext.runtime, reqObj, "headers", req.Headers)
	ctx.Set("req", reqObj)
	resObj := ext.runtime.NewObject()
	resObj.Set("files", ext.runtime.NewArray())
	ctx.Set("res", resObj)

	if _, err := fn(goja.Undefined(), ctx); err != nil {
		return nil, false, fmt.Errorf("ext: %s: onResolve: %w", ext.dirLabel(), err)
	}
	files, err := ext.exportFiles(resObj)
	if err != nil {
		return nil, false, err
	}
	return &Resource{Files: files}, false, nil
}

// RunOnDone dispatches the onDone hook. Matching uses task.Name; a
// non-match is skipped: (true, nil). The hook is log-semantics only: its
// outcome does not alter the download result.
func (e *Engine) RunOnDone(ext *Extension, task *Task) (skipped bool, err error) {
	if task == nil {
		return false, fmt.Errorf("ext: RunOnDone: task is nil")
	}
	if !matchHit(ext, EventOnDone, task.Name) {
		return true, nil
	}

	ext.mu.Lock()
	defer ext.mu.Unlock()

	fn, err := ext.hookFunc(EventOnDone)
	if err != nil {
		return false, err
	}

	ctx := ext.buildCtx()
	taskObj := ext.runtime.NewObject()
	taskObj.Set("id", task.ID)
	taskObj.Set("name", task.Name)
	taskObj.Set("path", task.Path)
	taskObj.Set("size", task.Size)
	ctx.Set("task", taskObj)

	if _, err := fn(goja.Undefined(), ctx); err != nil {
		return false, fmt.Errorf("ext: %s: onDone: %w", ext.dirLabel(), err)
	}
	return false, nil
}

// jsString coerces an exported JS value to a string.
func jsString(v interface{}) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", t)
	}
}

// jsInt64 coerces an exported JS number to int64 (JS numbers are float64).
func jsInt64(v interface{}) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case int:
		return int64(t)
	case float64:
		return int64(t)
	case float32:
		return int64(t)
	case nil:
		return 0
	default:
		return 0
	}
}

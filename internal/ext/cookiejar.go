package ext

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// StoredCookie is one jar entry: a simplified RFC 6265 subset (name/value,
// domain, path, expires, secure). HttpOnly/SameSite are intentionally not
// modeled in this phase: HttpOnly only restricts browser-side script access
// and SameSite governs browser cross-site sends — neither has a meaning for
// a per-extension fetch jar.
//
// Domain semantics:
//   - ""          : manual-only cookie (ctx.cookies.set without domain) —
//     retrievable via cookies.get, never auto-sent by fetch;
//   - HostOnly    : exact host match only (Set-Cookie without Domain attr);
//   - !HostOnly   : exact host or any subdomain match (Domain attr present).
type StoredCookie struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Domain   string `json:"domain,omitempty"`
	HostOnly bool   `json:"host_only,omitempty"`
	Path     string `json:"path,omitempty"`
	// Secure：仅随 https 请求携带（RFC 6265 §4.1.2.5）。终审补建模——原实现
	// 未建模，https 响应种下的 Secure 会话 cookie 会被明文 http 请求带出。
	Secure  bool      `json:"secure,omitempty"`
	Expires time.Time `json:"expires,omitempty"` // zero = session cookie
}

// ManualCookieOpts are the optional scope arguments of ctx.cookies.set.
type ManualCookieOpts struct {
	Domain string // required for fetch auto-send; "" = get-only cookie
	Path   string // default "/"
	MaxAge int64  // seconds; >0 sets Expires, <0 expires immediately
}

// maxJarCookies bounds runaway jars (a hostile site can only grow one
// extension's jar to this many live entries).
const maxJarCookies = 512

// CookieStore is a per-extension cookie jar with optional JSON persistence.
// Isolation between extensions is structural: every Extension owns its own
// store instance, so one extension's login state can never leak into
// another extension's fetches.
//
// CookieStore 实现 net/http 的 http.CookieJar：挂到 http.Client.Jar 后，
// 携带与回写全部交给标准库的重定向机制——重定向链的**每一跳**请求前按该跳
// 的域/路径取 cookie、每一跳响应（含 302 等中间跳）后回写 Set-Cookie
// （R-20261207-010 终审修正：此前 fetch 手工"首跳携带 + 仅最终响应回写"，
// 登录 POST 302 + Set-Cookie 这一最常见形态的会话 cookie 直接丢失）。
type CookieStore struct {
	mu      sync.Mutex
	cookies []*StoredCookie
	path    string // persistence file; "" = memory only
	// saveErr 记录最近一次 best-effort 持久化失败：CookieJar.SetCookies 无
	// 返回值，fetch 侧经 takeSaveError 取走上报日志。
	saveErr error
}

var _ http.CookieJar = (*CookieStore)(nil)

// NewCookieStore returns an empty jar. path names the backing file
// (cookie-store.json in the extension data dir); empty disables persistence.
func NewCookieStore(path string) *CookieStore {
	return &CookieStore{path: path}
}

// Load hydrates the jar from disk. A missing file is not an error; a
// corrupt one is (callers decide policy, mirroring Storage.Load).
func (s *CookieStore) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			s.cookies = nil
			return nil
		}
		return fmt.Errorf("ext: cookie store load %s: %w", s.path, err)
	}
	var cookies []*StoredCookie
	if err := json.Unmarshal(raw, &cookies); err != nil {
		return fmt.Errorf("ext: cookie store load %s: %w", s.path, err)
	}
	// 过期条目在载入时即丢弃，避免僵尸登录态复活。
	now := time.Now()
	live := make([]*StoredCookie, 0, len(cookies))
	for _, c := range cookies {
		if c == nil || c.Name == "" || (!c.Expires.IsZero() && !now.Before(c.Expires)) {
			continue
		}
		live = append(live, c)
	}
	s.cookies = live
	return nil
}

// Save persists the jar atomically (tmp + rename, shared with Storage).
// Memory-only stores are a no-op.
func (s *CookieStore) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

func (s *CookieStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	return atomicWriteJSON(s.path, s.cookies)
}

// SetCookies implements http.CookieJar: net/http calls it once per response
// in the redirect chain (intermediate 3xx hops included), with Set-Cookie
// lines already parsed by the standard library (http.ParseSetCookie).
// Persistence is best-effort: a save failure never rolls back the in-memory
// state and is reported via takeSaveError.
func (s *CookieStore) SetCookies(u *url.URL, cookies []*http.Cookie) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.mergeLocked(u, cookies) {
		return
	}
	if err := s.saveLocked(); err != nil {
		s.saveErr = err
	}
}

// Cookies implements http.CookieJar: net/http consults it before every hop
// of the redirect chain, so only cookies matching that hop's host+path go
// out (a cross-domain redirect never carries the origin's host-only cookie).
func (s *CookieStore) Cookies(u *url.URL) []*http.Cookie {
	return s.CookiesForURL(u)
}

// HandleResponse merges every Set-Cookie header of one response into the jar
// and persists when anything changed. For callers feeding responses outside
// the http.Client.Jar path (and tests); fetch itself goes through SetCookies.
func (s *CookieStore) HandleResponse(u *url.URL, header http.Header) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.mergeLocked(u, (&http.Response{Header: header}).Cookies()) {
		return nil
	}
	return s.saveLocked()
}

// mergeLocked merges parsed Set-Cookie cookies of the response to u into
// the jar and reports whether anything changed.
//
// 解析复用标准库（RFC 6265 §5.2：带引号的值解包、非法 cookie 名整条丢弃、
// 无法解析的 Expires 忽略该属性）。jar 只负责作用域裁定：
//   - 域：响应 Set-Cookie 无 Domain 属性 → host-only（严格等值）；带 Domain
//     → 允许子域后缀匹配；host 既非该域也非其子域 → 整条拒绝（防跨站种
//     cookie 的同源卫生底线）；
//   - path：显式 Path 以 "/" 开头则照用，否则取 "/"（简化：未按 RFC 的
//     请求目录默认）；
//   - 过期：Max-Age 优先于 Expires（RFC 6265 §4.1.2.2；标准库把 Max-Age<=0
//     归一为 -1 即删除语义）。
func (s *CookieStore) mergeLocked(u *url.URL, cookies []*http.Cookie) bool {
	changed := false
	for _, c := range cookies {
		if c == nil || c.Name == "" {
			continue
		}
		if sc, ok := storedCookie(u, c); ok {
			s.upsertLocked(sc)
			changed = true
		}
	}
	return changed
}

// storedCookie scopes one parsed Set-Cookie to a jar entry, refusing
// cookies planted for a domain unrelated to the responding host.
func storedCookie(u *url.URL, c *http.Cookie) (*StoredCookie, bool) {
	host := strings.ToLower(u.Hostname())
	sc := &StoredCookie{Name: c.Name, Value: c.Value, Secure: c.Secure, Path: "/"}
	if c.Path != "" && c.Path[0] == '/' {
		sc.Path = c.Path
	}
	if d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(c.Domain)), "."); d != "" {
		if d != host && !strings.HasSuffix(host, "."+d) {
			return nil, false // 拒绝为不相关域种 cookie
		}
		sc.Domain, sc.HostOnly = d, false
	} else {
		sc.Domain, sc.HostOnly = host, true // host-only cookie 固定绑定响应主机
	}
	switch {
	case c.MaxAge < 0:
		sc.Expires = time.Now().Add(-time.Second)
	case c.MaxAge > 0:
		sc.Expires = time.Now().Add(time.Duration(c.MaxAge) * time.Second)
	case !c.Expires.IsZero():
		sc.Expires = c.Expires
	}
	return sc, true
}

// upsertLocked replaces an entry with the same (name, domain, path) key in
// place, or appends. The jar is compacted when the cap is exceeded.
func (s *CookieStore) upsertLocked(c *StoredCookie) {
	now := time.Now()
	for i, old := range s.cookies {
		if old.Name == c.Name && old.Domain == c.Domain && old.Path == c.Path {
			s.cookies[i] = c
			return
		}
	}
	s.cookies = append(s.cookies, c)
	if len(s.cookies) <= maxJarCookies {
		return
	}
	// 先清过期，仍超限再从头截断（最旧的先淘汰）。
	live := s.cookies[:0]
	for _, old := range s.cookies {
		if old.Expires.IsZero() || now.Before(old.Expires) {
			live = append(live, old)
		}
	}
	s.cookies = live
	if len(s.cookies) > maxJarCookies {
		s.cookies = s.cookies[len(s.cookies)-maxJarCookies:]
	}
}

// CookiesForURL returns the cookies that match host+path of u, dropping
// expired entries. Secure cookies only go out over https. Ordering is jar
// insertion order (simplified; RFC path specificity ordering is not
// implemented in this phase).
func (s *CookieStore) CookiesForURL(u *url.URL) []*http.Cookie {
	s.mu.Lock()
	defer s.mu.Unlock()
	host := strings.ToLower(u.Hostname())
	path := u.Path
	if path == "" {
		path = "/"
	}
	https := u.Scheme == "https"
	now := time.Now()
	out := make([]*http.Cookie, 0, 4)
	live := s.cookies[:0]
	for _, c := range s.cookies {
		expired := !c.Expires.IsZero() && !now.Before(c.Expires)
		if !expired && (!c.Secure || https) && cookieMatches(c, host, path) {
			out = append(out, &http.Cookie{Name: c.Name, Value: c.Value})
		}
		if !expired {
			live = append(live, c)
		}
	}
	s.cookies = live
	return out
}

func cookieMatches(c *StoredCookie, host, path string) bool {
	if c.Domain == "" { // manual get-only cookie
		return false
	}
	if !cookieDomainMatches(c, host) {
		return false
	}
	return cookiePathMatches(c.Path, path)
}

func cookieDomainMatches(c *StoredCookie, host string) bool {
	if c.Domain == host {
		return true
	}
	// host-only 严格等值；IP 主机不做后缀匹配（127.0.0.1 不会命中 .0.1）。
	if c.HostOnly || isIPHost(host) || isIPHost(c.Domain) {
		return false
	}
	return strings.HasSuffix(host, "."+c.Domain)
}

func cookiePathMatches(cookiePath, reqPath string) bool {
	if cookiePath == "" {
		cookiePath = "/"
	}
	if reqPath == "" {
		reqPath = "/"
	}
	if reqPath == cookiePath || strings.HasPrefix(reqPath, cookiePath) {
		if strings.HasSuffix(cookiePath, "/") || (len(reqPath) > len(cookiePath) && reqPath[len(cookiePath)] == '/') {
			return true
		}
	}
	return false
}

func isIPHost(host string) bool {
	return net.ParseIP(host) != nil
}

// Get returns the most recently set live value stored under name (any
// scope). Expired entries are skipped — they are invisible here exactly as
// they are for fetch auto-send (终审修正：原实现不看过期，会读出已失效的值).
func (s *CookieStore) Get(name string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	var found string
	ok := false
	for _, c := range s.cookies {
		if c.Name != name || (!c.Expires.IsZero() && !now.Before(c.Expires)) {
			continue
		}
		found, ok = c.Value, true
	}
	return found, ok
}

// SetManual stores a cookie via the ctx.cookies.set surface and persists.
// Domain="" keeps the cookie get-only (never auto-sent by fetch). The
// domain is normalized to url.Hostname() form: a host:port suffix is
// stripped and an IPv6 literal loses its brackets (cookie scoping is
// port-agnostic per RFC 6265; Hostname() returns the bare literal).
func (s *CookieStore) SetManual(name, value string, opts ManualCookieOpts) error {
	if name == "" {
		return fmt.Errorf("ext: cookies.set: name is required")
	}
	d := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(opts.Domain), "."))
	if host, _, err := net.SplitHostPort(d); err == nil {
		d = host // host:port / "[::1]:8080" → 裸主机
	} else {
		d = strings.Trim(d, "[]") // 带方括号的 IPv6 字面量 "[::1]" → "::1"
	}
	c := &StoredCookie{
		Name:     name,
		Value:    value,
		Domain:   d,
		HostOnly: false,
		Path:     opts.Path,
	}
	if opts.MaxAge > 0 {
		c.Expires = time.Now().Add(time.Duration(opts.MaxAge) * time.Second)
	} else if opts.MaxAge < 0 {
		c.Expires = time.Now().Add(-time.Second) // 立即过期 = 删除语义
	}
	if c.Path == "" {
		c.Path = "/"
	}
	// 手动 cookie 一律 HostOnly=false：显式给出 domain 时允许子域共享；
	// domain 为空则保持 get-only（CookieHost 匹配直接拒绝）。
	s.mu.Lock()
	defer s.mu.Unlock()
	s.upsertLocked(c)
	return s.saveLocked()
}

// Len returns the number of live entries (test/diagnostic helper).
func (s *CookieStore) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.cookies)
}

// takeSaveError returns and clears the last best-effort persistence
// failure recorded by the CookieJar callbacks (fetch logs it).
func (s *CookieStore) takeSaveError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.saveErr
	s.saveErr = nil
	return err
}

// Package indexhub implements the R-20261129-014 (P8 IDXHUB) client for the
// self-hosted mirror index service. With endpoint configured, AddURI
// queries {endpoint}/v1/mirrors?url=… in the background and merges the
// returned mirrors into the task's multiuri pool as TrustSuggested sources
// (below user-entered trusted sources). Failures are silent: the download
// degrades to the exact pre-P8 behaviour. Empty endpoint = disabled.
package indexhub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// Defaults
const (
	// Timeout bounds one lookup request (requirement: 3s).
	Timeout = 3 * time.Second
	// CacheTTL keeps lookup results to avoid repeated queries per URL.
	CacheTTL = 10 * time.Minute
)

// timeout is a test hook mirroring Timeout.
var timeout = Timeout

// cacheEntry holds one URL's mirror list with its sampling time.
type cacheEntry struct {
	mirrors []string
	at      time.Time
}

// Client queries the mirror index service. Safe for concurrent use.
type Client struct {
	endpoint string
	http     *http.Client
	mu       sync.Mutex
	cache    map[string]cacheEntry
}

// New builds a client; endpoint "" (or whitespace) returns a disabled
// client whose Lookup is a no-op — zero behaviour difference (P8 acceptance).
func New(endpoint string) *Client {
	return &Client{
		endpoint: trimSpace(endpoint),
		http:     &http.Client{Timeout: timeout},
		cache:    map[string]cacheEntry{},
	}
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}

// Enabled reports whether lookups are configured.
func (c *Client) Enabled() bool { return c != nil && c.endpoint != "" }

// Lookup returns known mirrors for url (excluding url itself), or nil when
// disabled / on any error / on timeout — callers degrade silently.
// Results are cached for CacheTTL.
func (c *Client) Lookup(ctx context.Context, target string) []string {
	if !c.Enabled() {
		return nil
	}
	c.mu.Lock()
	if e, ok := c.cache[target]; ok && time.Since(e.at) < CacheTTL {
		c.mu.Unlock()
		return e.mirrors
	}
	c.mu.Unlock()

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	u := c.endpoint + "/v1/mirrors?url=" + url.QueryEscape(target)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil // silent degrade: timeout / connection refused / DNS
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var payload struct {
		Mirrors []string `json:"mirrors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil
	}
	var out []string
	for _, m := range payload.Mirrors {
		if m == "" || m == target {
			continue
		}
		out = append(out, m)
	}
	c.mu.Lock()
	c.cache[target] = cacheEntry{mirrors: out, at: time.Now()}
	c.mu.Unlock()
	return out
}

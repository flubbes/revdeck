package apiclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

// retryDelays are the pauses before a request that hit a short outage is sent again.
var retryDelays = []time.Duration{200 * time.Millisecond, time.Second}

// maxCacheBytes bounds the response bodies kept for conditional requests.
const maxCacheBytes = 64 << 20

// ParseInstanceURL validates a forge web URL. The name prefixes error messages,
// which never echo the URL because it may contain credentials.
func ParseInstanceURL(name, raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New(name + " url is required")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("invalid " + name + " url")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, errors.New(name + " url must use http or https")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.ForceQuery {
		return nil, errors.New(name + " url must not contain credentials, query or fragment")
	}
	if parsed.Scheme == "http" && !isLoopbackHost(parsed.Hostname()) {
		return nil, errors.New(name + " url must use https outside loopback")
	}
	if parsed.Hostname() == "" {
		return nil, errors.New(name + " url has no host")
	}
	return parsed, nil
}

func isLoopbackHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || net.ParseIP(host).IsLoopback()
}

// Config describes one forge API.
type Config struct {
	BaseURL    string
	Token      string
	AuthScheme string
	Header     map[string]string
	HTTPClient *http.Client
}

type cachedResponse struct {
	etag   string
	header http.Header
	body   []byte
}

// Client issues GET requests against one forge API. It never follows redirects
// and revalidates responses that carry an ETag.
type Client struct {
	config Config
	http   *http.Client

	mu         sync.Mutex
	cache      map[string]cachedResponse
	cacheBytes int
}

// NewClient creates a client for a validated base URL.
func NewClient(config Config) *Client {
	httpClient := http.Client{Timeout: 20 * time.Second}
	if config.HTTPClient != nil {
		httpClient = *config.HTTPClient
	}
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{config: config, http: &httpClient, cache: map[string]cachedResponse{}}
}

// BaseURL returns the API root without a trailing slash.
func (c *Client) BaseURL() string { return c.config.BaseURL }

// GetJSON decodes the response of a GET request into out and returns the
// response headers. It repeats the request when a proxy reports an outage or
// the connection breaks, but not after a timeout or a refusal.
func (c *Client) GetJSON(ctx context.Context, path string, query url.Values, out any) (http.Header, error) {
	for attempt := 0; ; attempt++ {
		header, err := c.getJSON(ctx, path, query, out)
		if err == nil || attempt == len(retryDelays) || !shortOutage(err) {
			return header, err
		}
		select {
		case <-time.After(retryDelays[attempt]):
		case <-ctx.Done():
			return nil, err
		}
	}
}

func shortOutage(err error) bool {
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode >= http.StatusBadGateway && httpErr.StatusCode <= http.StatusGatewayTimeout
	}
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED)
}

func (c *Client) getJSON(ctx context.Context, path string, query url.Values, out any) (http.Header, error) {
	endpoint := c.config.BaseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if c.config.Token != "" {
		req.Header.Set("Authorization", c.config.AuthScheme+" "+c.config.Token)
	}
	req.Header.Set("User-Agent", "revdeck")
	for key, value := range c.config.Header {
		req.Header.Set(key, value)
	}
	cached, hasCached := c.lookup(endpoint)
	if hasCached {
		req.Header.Set("If-None-Match", cached.etag)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	header, body := resp.Header, []byte(nil)
	switch {
	case hasCached && resp.StatusCode == http.StatusNotModified:
		// GitHub omits Link on 304, so pagination relies on the stored headers.
		header, body = cached.header, cached.body
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		body, _ = io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return nil, newError(path, resp, body, c.config.Token, time.Now())
	default:
		if body, err = io.ReadAll(resp.Body); err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	if resp.StatusCode != http.StatusNotModified {
		c.store(endpoint, cachedResponse{etag: resp.Header.Get("ETag"), header: header, body: body})
	}
	return header, nil
}

func (c *Client) lookup(endpoint string) (cachedResponse, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cached, ok := c.cache[endpoint]
	return cached, ok
}

func (c *Client) store(endpoint string, response cachedResponse) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cacheBytes -= len(c.cache[endpoint].body)
	delete(c.cache, endpoint)
	if response.etag == "" || len(response.body) > maxCacheBytes {
		return
	}
	// Clearing everything also drops entries of closed pull requests; the next
	// refresh fills the cache again.
	if c.cacheBytes+len(response.body) > maxCacheBytes {
		clear(c.cache)
		c.cacheBytes = 0
	}
	c.cache[endpoint] = response
	c.cacheBytes += len(response.body)
}

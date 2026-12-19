package apiclient

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return NewClient(Config{BaseURL: server.URL, Token: "test-token", AuthScheme: "Bearer", HTTPClient: server.Client()})
}

func TestGetJSONRevalidatesWithETag(t *testing.T) {
	version, notModified := 1, 0
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		etag := fmt.Sprintf(`"v%d"`, version)
		if r.Header.Get("If-None-Match") == etag {
			notModified++
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		w.Header().Set("Link", `<https://example.test/?page=2>; rel="next"`)
		_, _ = fmt.Fprintf(w, "[%d]", version)
	})
	for _, want := range []struct{ value, notModified int }{{1, 0}, {1, 1}, {2, 1}, {2, 2}} {
		version = want.value
		var got []int
		header, err := client.GetJSON(t.Context(), "/items", nil, &got)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != want.value || notModified != want.notModified {
			t.Fatalf("got %v after %d revalidations, want %+v", got, notModified, want)
		}
		if !strings.Contains(header.Get("Link"), "next") {
			t.Fatal("pagination header lost on revalidation")
		}
	}
}

func TestCacheStaysBounded(t *testing.T) {
	client := NewClient(Config{})
	body := make([]byte, maxCacheBytes/2)
	for i := range 5 {
		client.store(fmt.Sprint(i), cachedResponse{etag: "x", body: body})
		client.store(fmt.Sprint(i), cachedResponse{etag: "y", body: body})
		total := 0
		for _, entry := range client.cache {
			total += len(entry.body)
		}
		if total != client.cacheBytes || total > maxCacheBytes {
			t.Fatalf("cache holds %d bytes, accounted %d", total, client.cacheBytes)
		}
	}
	client.store("4", cachedResponse{body: body})
	if _, ok := client.lookup("4"); ok {
		t.Fatal("response without ETag kept a stale entry")
	}
}

func TestRateLimitErrors(t *testing.T) {
	reset := time.Date(2026, 12, 19, 15, 4, 0, 0, time.Local)
	tests := []struct {
		name    string
		status  int
		header  map[string]string
		want    string
		limited bool
	}{
		{"exhausted quota", 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": fmt.Sprint(reset.Unix())}, "API rate limit reached, retry after 15:04", true},
		{"secondary limit", 403, map[string]string{"Retry-After": "60", "X-RateLimit-Remaining": "4000"}, "API rate limit reached, retry after ", true},
		{"too many requests", 429, nil, "API rate limit reached (GET /items: 429", true},
		{"missing permission", 403, map[string]string{"X-RateLimit-Remaining": "4000"}, "check token", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				for key, value := range test.header {
					w.Header().Set(key, value)
				}
				w.WriteHeader(test.status)
			})
			_, err := client.GetJSON(t.Context(), "/items", nil, nil)
			var httpErr *HTTPError
			if !errors.As(err, &httpErr) || httpErr.RateLimited != test.limited || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v", err)
			}
			if test.limited && strings.Contains(err.Error(), "check token") {
				t.Fatalf("rate limit blamed on the token: %v", err)
			}
		})
	}
}

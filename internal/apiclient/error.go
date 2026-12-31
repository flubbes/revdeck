// Package apiclient is the read-only HTTP layer shared by the forge clients.
package apiclient

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// maxErrorBody limits how much response body is read for an API error.
const maxErrorBody = 64 << 10

// HTTPError is a non-successful API response.
type HTTPError struct {
	Method     string
	Path       string
	StatusCode int
	Status     string
	Message    string
	// RateLimited is set when the API refused the request because of a limit.
	RateLimited bool
	// RetryAt is when a rate limit ends; zero when the API does not say.
	RetryAt time.Time
}

func (e *HTTPError) Error() string {
	if e.RateLimited {
		hint := ""
		if !e.RetryAt.IsZero() {
			hint = ", retry after " + e.RetryAt.Local().Format("15:04")
		}
		return fmt.Sprintf("API rate limit reached%s (%s %s: %s)", hint, e.Method, e.Path, e.Status)
	}
	msg := fmt.Sprintf("%s %s: %s", e.Method, e.Path, e.Status)
	if e.Message != "" {
		msg += ": " + e.Message
	}
	if e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden {
		msg += " (check token, scopes and instance url)"
	}
	return msg
}

// newError builds a sanitized, token-redacted HTTP error.
func newError(path string, resp *http.Response, body []byte, token string, now time.Time) *HTTPError {
	message := errorMessage(body, resp.Header.Get("Content-Type"))
	if token != "" {
		message = strings.ReplaceAll(message, token, "[redacted]")
	}
	limited, retryAt := rateLimit(resp, now)
	return &HTTPError{
		Method:      http.MethodGet,
		Path:        path,
		StatusCode:  resp.StatusCode,
		Status:      fmt.Sprintf("%d %s", resp.StatusCode, http.StatusText(resp.StatusCode)),
		Message:     truncateMessage(message),
		RateLimited: limited,
		RetryAt:     retryAt,
	}
}

// rateLimit tells a rate limit apart from missing permissions: GitHub uses 403
// for both and marks limits with Retry-After or an exhausted quota.
func rateLimit(resp *http.Response, now time.Time) (bool, time.Time) {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return false, time.Time{}
	}
	if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds >= 0 {
		return true, now.Add(time.Duration(seconds) * time.Second)
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			return true, time.Unix(reset, 0)
		}
		return true, time.Time{}
	}
	return resp.StatusCode == http.StatusTooManyRequests, time.Time{}
}

// CleanMessage makes text from a server safe to print on one terminal line.
func CleanMessage(message string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, message)
	return strings.Join(strings.Fields(cleaned), " ")
}

// errorMessage extracts a short human-readable message from an API error.
// HTML error pages (for example a proxy or login 403) are not echoed; the
// HTTP status line is enough and a full page would bury the CLI error.
func errorMessage(body []byte, contentType string) string {
	var payload struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(body, &payload) == nil {
		message := CleanMessage(payload.Message)
		if message == "" {
			message = CleanMessage(payload.Error)
		}
		if message != "" {
			return message
		}
	}
	text := strings.TrimSpace(string(body))
	if text == "" {
		return ""
	}
	lower := strings.ToLower(text)
	if strings.Contains(contentType, "text/html") || strings.HasPrefix(lower, "<!doctype html") || strings.HasPrefix(lower, "<html") {
		return ""
	}
	return CleanMessage(text)
}

func truncateMessage(message string) string {
	const maxRunes = 200
	runes := []rune(message)
	if len(runes) <= maxRunes {
		return message
	}
	return string(runes[:maxRunes]) + "…"
}

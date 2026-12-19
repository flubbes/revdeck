// Package apiclient sanitizes errors returned by forge HTTP APIs.
package apiclient

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode"
)

// MaxErrorBody limits how much response body is read for an API error.
const MaxErrorBody = 64 << 10

// HTTPError is a non-successful API response.
type HTTPError struct {
	Method     string
	Path       string
	StatusCode int
	Status     string
	Message    string
}

func (e *HTTPError) Error() string {
	msg := fmt.Sprintf("%s %s: %s", e.Method, e.Path, e.Status)
	if e.Message != "" {
		msg += ": " + e.Message
	}
	if e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden {
		msg += " (check token, scopes and instance url)"
	}
	return msg
}

// NewError builds a sanitized, token-redacted HTTP error.
func NewError(method, path string, statusCode int, contentType string, body []byte, token string) *HTTPError {
	message := errorMessage(body, contentType)
	if token != "" {
		message = strings.ReplaceAll(message, token, "[redacted]")
	}
	message = truncateMessage(message)
	status := fmt.Sprintf("%d %s", statusCode, http.StatusText(statusCode))
	return &HTTPError{Method: method, Path: path, StatusCode: statusCode, Status: status, Message: message}
}

func cleanMessage(message string) string {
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
		message := cleanMessage(payload.Message)
		if message == "" {
			message = cleanMessage(payload.Error)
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
	return cleanMessage(text)
}

func truncateMessage(message string) string {
	const maxRunes = 200
	runes := []rune(message)
	if len(runes) <= maxRunes {
		return message
	}
	return string(runes[:maxRunes]) + "…"
}

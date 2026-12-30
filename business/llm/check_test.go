package llm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	anthropicopt "github.com/anthropics/anthropic-sdk-go/option"
	openaiopt "github.com/openai/openai-go/v3/option"
)

const testKey = "sk-test-secret"

// checkServer answers every request with status and body, and fails the test on
// anything but the one free GET that Check is allowed to make.
func checkServer(t *testing.T, path string, status int, body string) string {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodGet || r.URL.Path != path {
			t.Errorf("request: got %s %s, want GET %s", r.Method, r.URL.Path, path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(func() {
		srv.Close()
		if calls != 1 {
			t.Errorf("requests: got %d, want 1", calls)
		}
	})
	return srv.URL
}

// wantCheckErr compares err with the expected outcome: "" means success,
// otherwise the message must contain want and match sentinel if one is given.
func wantCheckErr(t *testing.T, err, sentinel error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("got %v, want no error", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got %v, want an error containing %q", err, want)
	}
	if sentinel != nil && !errors.Is(err, sentinel) {
		t.Errorf("got %v, want errors.Is %v", err, sentinel)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Errorf("error leaks the key: %v", err)
	}
}

// The error body echoes the key to prove that Check drops it.
const echoBody = `{"error":{"message":"bad key ` + testKey + `"}}`

func TestClaudeCheck(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		body     string
		sentinel error
		want     string
	}{
		{name: "ok", status: 200, body: `{"id":"claude-x","type":"model"}`},
		{name: "bad key", status: 401, body: echoBody, sentinel: ErrKeyRejected, want: "401"},
		{name: "forbidden", status: 403, body: echoBody, sentinel: ErrKeyRejected, want: "403"},
		{name: "unknown model", status: 404, body: echoBody, sentinel: ErrModelNotFound, want: "model not found"},
		{name: "server error", status: 500, body: echoBody, want: "HTTP 500"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url := checkServer(t, "/v1/models/claude-x", tt.status, tt.body)
			c := NewClaude(testKey, anthropicopt.WithBaseURL(url), anthropicopt.WithMaxRetries(0))
			wantCheckErr(t, c.Check(context.Background(), "claude-x"), tt.sentinel, tt.want)
		})
	}
}

func TestOpenRouterCheck(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		body     string
		sentinel error
		want     string
	}{
		{name: "no limit", status: 200, body: `{"data":{"label":"x","limit_remaining":null}}`},
		{name: "limit left", status: 200, body: `{"data":{"limit_remaining":0.5}}`},
		{name: "limit used up", status: 200, body: `{"data":{"limit_remaining":0}}`,
			sentinel: ErrKeyLimitExhausted, want: "used up"},
		{name: "bad key", status: 401, body: echoBody, sentinel: ErrKeyRejected, want: "401"},
		{name: "not found", status: 404, body: echoBody, want: "HTTP 404"},
		{name: "server error", status: 502, body: echoBody, want: "HTTP 502"},
		{name: "not JSON", status: 200, body: `<html>`, want: "decoding response"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url := checkServer(t, "/api/v1/key", tt.status, tt.body)
			o := NewOpenRouter(testKey, openaiopt.WithBaseURL(url+"/api/v1"), openaiopt.WithMaxRetries(0))
			wantCheckErr(t, o.Check(context.Background(), "vendor/model"), tt.sentinel, tt.want)
		})
	}
}

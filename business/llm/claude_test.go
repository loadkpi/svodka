package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

func TestExtractText(t *testing.T) {
	// The SDK's AsText() reads from the captured raw JSON, so build messages by
	// unmarshaling wire-shaped payloads rather than struct literals.
	msg := func(t *testing.T, contentJSON string) *anthropic.Message {
		t.Helper()
		var m anthropic.Message
		if err := json.Unmarshal([]byte(`{"content":`+contentJSON+`}`), &m); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return &m
	}

	tests := []struct {
		name    string
		content string
		want    string
	}{
		{"empty content", `[]`, ""},
		{"single text", `[{"type":"text","text":"hello"}]`, "hello"},
		{
			"multiple text blocks concatenated",
			`[{"type":"text","text":"a"},{"type":"text","text":"b"}]`,
			"ab",
		},
		{
			"thinking blocks ignored",
			`[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"answer"}]`,
			"answer",
		},
		{
			"only thinking yields empty",
			`[{"type":"thinking","thinking":"hmm"}]`,
			"",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := extractText(msg(t, tt.content)); got != tt.want {
				t.Errorf("extractText = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestClaudeSummarizeUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"content": [{"type":"text","text":"hello"}],
			"stop_reason": "max_tokens",
			"usage": {"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":7,"cache_creation_input_tokens":2}
		}`))
	}))
	t.Cleanup(srv.Close)
	c := NewClaude(testKey, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))

	got, err := c.Summarize(context.Background(), Input{User: "u", Model: "claude-x", MaxTokens: 5})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	want := Result{Text: "hello", InputTokens: 10, OutputTokens: 5,
		CacheReadTokens: 7, CacheWriteTokens: 2, Truncated: true}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

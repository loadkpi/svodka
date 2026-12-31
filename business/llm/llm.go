// Package llm wraps the summarization LLM behind a small interface so the rest
// of the app does not depend on a specific vendor or transport.
package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// Failures of a provider's Check that the caller can give a specific hint for.
// Check is deliberately not part of Provider: only doctor needs it.
var (
	ErrKeyRejected       = errors.New("API key rejected")
	ErrModelNotFound     = errors.New("model not found")
	ErrKeyLimitExhausted = errors.New("the key's credit limit is used up")
)

// statusError describes a failed Check by status code alone: the response body
// and the request are dropped so that no key material can reach the output.
// 403 counts as a rejected key: the key is valid but may not be used.
func statusError(status int) error {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return fmt.Errorf("%w (HTTP %d)", ErrKeyRejected, status)
	}
	return fmt.Errorf("provider answered HTTP %d", status)
}

// Provider turns a system+user prompt into a summarization Result.
type Provider interface {
	Summarize(ctx context.Context, in Input) (Result, error)
}

// Input is a single summarization request. System is stable across calls within
// a run (so that it can be cached); User carries the per-call content. Model and MaxTokens
// come from config.
type Input struct {
	System    string
	User      string
	Model     string
	MaxTokens int
}

// Result is one summarization response plus accounting the caller logs (token
// counts for cost, Truncated so a clipped output is not mistaken for a complete
// one). It never carries message content beyond Text (NFR-2).
//
// The providers count differently: Anthropic's InputTokens exclude the tokens
// read from or written to the prompt cache, OpenRouter's include them.
type Result struct {
	Text             string
	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
	Truncated        bool // output stopped at MaxTokens, so Text is likely incomplete
}

package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// Claude is a Provider backed by the Anthropic Messages API via the official
// SDK (retries on 429/5xx are handled inside the SDK).
type Claude struct {
	client anthropic.Client
}

// NewClaude builds a Claude provider with the given API key. Extra SDK options
// are applied last (tests point the client at a local server).
func NewClaude(apiKey string, opts ...option.RequestOption) *Claude {
	opts = append([]option.RequestOption{option.WithAPIKey(apiKey)}, opts...)
	return &Claude{client: anthropic.NewClient(opts...)}
}

// Check verifies that the API accepts the key and knows the model. It reads the
// model's metadata, which costs nothing (ADR-23).
func (c *Claude) Check(ctx context.Context, model string) error {
	_, err := c.client.Models.Get(ctx, model, anthropic.ModelGetParams{})
	var apiErr *anthropic.Error
	if !errors.As(err, &apiErr) {
		if err != nil {
			return fmt.Errorf("claude check: %w", err)
		}
		return nil
	}
	if apiErr.StatusCode == http.StatusNotFound {
		return ErrModelNotFound
	}
	return statusError(apiErr.StatusCode)
}

// Summarize sends one request and returns the concatenated text output plus
// token usage and whether the output was cut off at MaxTokens.
func (c *Claude) Summarize(ctx context.Context, in Input) (Result, error) {
	params := anthropic.MessageNewParams{
		Model:     in.Model,
		MaxTokens: int64(in.MaxTokens),
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(in.User)),
		},
	}
	if in.System != "" {
		// Meant for the map calls of one run, which share this system prompt.
		// It does not fire today: our prompts are below the model's minimum
		// cacheable length, which the API skips silently (ADR-9).
		params.System = []anthropic.TextBlockParam{{
			Text:         in.System,
			CacheControl: anthropic.NewCacheControlEphemeralParam(),
		}}
	}

	resp, err := c.client.Messages.New(ctx, params)
	if err != nil {
		return Result{}, fmt.Errorf("claude messages: %w", err)
	}

	text := extractText(resp)
	if text == "" {
		return Result{}, errors.New("claude returned no text content")
	}
	return Result{
		Text:             text,
		InputTokens:      int(resp.Usage.InputTokens),
		OutputTokens:     int(resp.Usage.OutputTokens),
		CacheReadTokens:  int(resp.Usage.CacheReadInputTokens),
		CacheWriteTokens: int(resp.Usage.CacheCreationInputTokens),
		Truncated:        resp.StopReason == anthropic.StopReasonMaxTokens,
	}, nil
}

// extractText concatenates the text blocks of a response, ignoring any
// non-text blocks (e.g. thinking). Pure helper, unit-tested.
func extractText(resp *anthropic.Message) string {
	var b strings.Builder
	for _, block := range resp.Content {
		if t, ok := block.AsAny().(anthropic.TextBlock); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

package summarize

import (
	"strings"
	"testing"
	"time"

	"svodka/business/telegram"
)

func TestWindowStart(t *testing.T) {
	now := time.Date(2026, 6, 6, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		hours int
		want  time.Time
	}{
		{24, time.Date(2026, 6, 5, 12, 0, 0, 0, time.UTC)},
		{2, time.Date(2026, 6, 6, 10, 0, 0, 0, time.UTC)},
		{0, now},
	}
	for _, tt := range tests {
		if got := windowStart(now, tt.hours); !got.Equal(tt.want) {
			t.Errorf("windowStart(now, %d) = %v, want %v", tt.hours, got, tt.want)
		}
	}
}

func TestChatChars(t *testing.T) {
	cm := telegram.ChatMessages{
		Title: "ignored",
		Messages: []telegram.Message{
			{Author: "long author name", Text: "hi"}, // author excluded
			{Text: "привет"},                         // 6 runes, 12 bytes
		},
	}
	if got, want := chatChars(cm), 2+6; got != want {
		t.Fatalf("chatChars = %d, want %d", got, want)
	}
}

func TestChatCharsEmpty(t *testing.T) {
	if got := chatChars(telegram.ChatMessages{Title: "x"}); got != 0 {
		t.Fatalf("chatChars(empty) = %d, want 0", got)
	}
}

func TestMarkTruncated(t *testing.T) {
	tests := []struct {
		name      string
		lang      string
		truncated bool
		want      string // prefix of the appended note; empty = text unchanged
	}{
		{"not truncated", "ru", false, ""},
		{"ru", "ru", true, "⚠ Сводка обрезана"},
		{"en", "en", true, "⚠ The digest was cut off"},
		{"other language falls back to English", "de", true, "⚠ The digest was cut off"},
		{"empty language", "", true, "⚠ The digest was cut off"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := markTruncated("digest", tt.lang, tt.truncated)
			if tt.want == "" {
				if got != "digest" {
					t.Fatalf("got %q, want the text unchanged", got)
				}
				return
			}
			if !strings.HasPrefix(got, "digest\n\n"+tt.want) || !strings.Contains(got, "max_output_tokens") {
				t.Fatalf("got %q, want the text, a blank line and a note starting %q", got, tt.want)
			}
		})
	}
}

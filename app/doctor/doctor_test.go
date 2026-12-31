package doctor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/tgerr"

	"svodka/business/llm"
	"svodka/business/telegram"
	"svodka/config"
)

// fakeTG is both the connection and the session.
type fakeTG struct {
	hang       bool          // never connects: Run returns only when ctx ends
	runErr     error         // fails to connect
	authorized bool          //
	authErr    error         //
	delay      time.Duration // duration of each history request
	resolveErr map[string]error
	resolved   []string
	since      []time.Time
}

func (f *fakeTG) Run(ctx context.Context, fn func(context.Context, Session) error) error {
	if f.hang {
		<-ctx.Done()
		return nil // as gotd does for a cancelled context
	}
	if f.runErr != nil {
		return f.runErr
	}
	return fn(ctx, f)
}

func (f *fakeTG) Authorized(context.Context) (bool, error) { return f.authorized, f.authErr }

func (f *fakeTG) Resolve(_ context.Context, ref string) (telegram.Peer, error) {
	f.resolved = append(f.resolved, ref)
	return telegram.Peer{Title: "Secret Title"}, f.resolveErr[ref]
}

func (f *fakeTG) FetchWindow(ctx context.Context, _ telegram.Peer, since time.Time) (telegram.ChatMessages, error) {
	f.since = append(f.since, since)
	select {
	case <-time.After(f.delay):
		return telegram.ChatMessages{}, nil
	case <-ctx.Done():
		return telegram.ChatMessages{}, ctx.Err()
	}
}

type fakeLLM struct {
	err    error
	called bool
}

func (f *fakeLLM) Check(context.Context, string) error {
	f.called = true
	return f.err
}

func testConfig(routes ...config.Route) *config.Config {
	cfg := &config.Config{}
	cfg.Telegram.Session = "session"
	cfg.LLMProvider = "anthropic"
	cfg.SourceChats, cfg.TargetChat = []string{"@alpha", "@beta"}, "me"
	cfg.Routes = routes
	return cfg
}

func runDoctor(t *testing.T, d Deps) (string, error) {
	t.Helper()
	var out strings.Builder
	d.Out = &out
	err := Run(context.Background(), d)
	return out.String(), err
}

func wantLines(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("report: got\n%s\nwant it to contain %q", out, w)
		}
	}
}

func TestRunAllOK(t *testing.T) {
	tg := &fakeTG{authorized: true}
	start := time.Now()
	out, err := runDoctor(t, Deps{Cfg: testConfig(), Telegram: tg, LLM: &fakeLLM{}})
	if err != nil {
		t.Fatalf("got %v, want no error; report:\n%s", err, out)
	}
	wantLines(t, out, "[ok] config\n", "[ok] telegram", "[ok] source_chats[0]\n", "[ok] source_chats[1]\n",
		"[ok] target_chat (posting rights not checked)", "[ok] llm", "all checks passed")
	if want := []string{"@alpha", "@beta"}; !slices.Equal(tg.resolved, want) {
		t.Errorf("resolved: got %v, want %v (no request for \"me\")", tg.resolved, want)
	}
	for _, since := range tg.since {
		if since.Before(start) {
			t.Errorf("since: got %v, want an empty window starting now", since)
		}
	}
}

func TestRunChatFailures(t *testing.T) {
	leaky := errors.New("resolve @private_ref: Secret Title")
	tg := &fakeTG{authorized: true, resolveErr: map[string]error{
		"@private_ref": leaky,
		"@gone":        fmt.Errorf("resolve chat: %w", tgerr.New(400, "USERNAME_NOT_OCCUPIED")),
		"t.me/+x":      telegram.ErrInviteLink,
		"@target":      leaky,
	}}
	cfg := testConfig(
		config.Route{SourceChats: []string{"@ok"}},
		config.Route{SourceChats: []string{"@private_ref", "@gone", "t.me/+x"}, TargetChat: "@target"},
	)
	out, err := runDoctor(t, Deps{Cfg: cfg, Telegram: tg, LLM: &fakeLLM{}})
	if err == nil {
		t.Fatal("got no error, want one")
	}
	wantLines(t, out, "[ok] routes[0].source_chats[0]", "[ok] routes[0].target_chat",
		"[FAIL] routes[1].source_chats[0]: cannot open the chat\n       fix: ",
		"[FAIL] routes[1].source_chats[1]: cannot open the chat (USERNAME_NOT_OCCUPIED)",
		"[FAIL] routes[1].source_chats[2]: invite link",
		"[FAIL] routes[1].target_chat", "[ok] llm", "failed checks: 4")
	for _, secret := range []string{"private_ref", "Secret Title", "@gone", "t.me/+x", "@target"} {
		if strings.Contains(out, secret) {
			t.Errorf("report leaks %q:\n%s", secret, out)
		}
	}
}

func TestRunTelegramFailures(t *testing.T) {
	tests := []struct {
		name string
		tg   *fakeTG
		// Zero (the default) unless the case is about the timeout: a short one
		// would race with the fake's instant sign-in.
		loginTimeout time.Duration
		want         []string
	}{
		{name: "not authorized", tg: &fakeTG{},
			want: []string{"no authorized Telegram session\n       fix: run `go run ./api/cmd/login`"}},
		{name: "revoked session", tg: &fakeTG{authErr: tgerr.New(401, "SESSION_REVOKED")},
			want: []string{"SESSION_REVOKED", "fix: run `go run ./api/cmd/login`"}},
		{name: "duplicated key", tg: &fakeTG{runErr: tgerr.New(406, "AUTH_KEY_DUPLICATED")},
			want: []string{"AUTH_KEY_DUPLICATED", "fix: run `go run ./api/cmd/login`"}},
		{name: "network", tg: &fakeTG{runErr: errors.New("dial failed")},
			want: []string{"dial failed\n       fix: check SVODKA_TELEGRAM_API_ID"}},
		{name: "hangs", tg: &fakeTG{hang: true}, loginTimeout: 10 * time.Millisecond,
			want: []string{"[FAIL] telegram: timed out"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checker := &fakeLLM{}
			out, err := runDoctor(t, Deps{Cfg: testConfig(), Telegram: tt.tg, LLM: checker,
				LoginTimeout: tt.loginTimeout})
			if err == nil || !checker.called {
				t.Errorf("got err %v, llm checked %v, want an error and a checked llm", err, checker.called)
			}
			wantLines(t, out, append(tt.want, "[skip] chats", "failed checks: 1")...)
		})
	}
}

// The sign-in deadline must not cut the chat checks that follow it on the same
// connection, while each of those has a deadline of its own.
func TestRunTimeouts(t *testing.T) {
	tg := &fakeTG{authorized: true, delay: 300 * time.Millisecond}
	out, err := runDoctor(t, Deps{Cfg: testConfig(), Telegram: tg, LoginTimeout: 250 * time.Millisecond})
	if err != nil {
		t.Errorf("got %v, want chats to outlive the login timeout; report:\n%s", err, out)
	}
	// A cancelled chat check is dropped silently and fails nothing, so only its
	// "ok" line shows that it ran to the end.
	wantLines(t, out, "[ok] source_chats[0]\n", "[ok] source_chats[1]\n",
		"[ok] target_chat (posting rights not checked)\n")

	tg = &fakeTG{authorized: true, delay: time.Minute}
	out, _ = runDoctor(t, Deps{Cfg: testConfig(), Telegram: tg, ChatTimeout: 10 * time.Millisecond})
	wantLines(t, out, "[FAIL] source_chats[0]: timed out", "[FAIL] source_chats[1]: timed out", "failed checks: 2")
}

func TestRunMissingData(t *testing.T) {
	noSession := testConfig()
	noSession.Telegram.Session = ""

	out, err := runDoctor(t, Deps{Cfg: noSession, ConfigErrs: []error{errors.New("no Telegram session")}})
	if err == nil {
		t.Error("got no error, want one")
	}
	wantLines(t, out, "[FAIL] config: no Telegram session", "[skip] telegram and chats", "[skip] llm", "failed checks: 1")

	out, _ = runDoctor(t, Deps{ConfigErrs: []error{errors.New("config file not found")}})
	wantLines(t, out, "[FAIL] config: config file not found", "[skip] telegram, chats and llm")
}

func TestRunLLMFailures(t *testing.T) {
	tests := []struct {
		provider string
		err      error
		want     string
	}{
		{"anthropic", llm.ErrKeyRejected, "fix: update the SVODKA_ANTHROPIC_KEY"},
		{"openrouter", llm.ErrKeyRejected, "fix: update the SVODKA_OPENROUTER_KEY"},
		{"anthropic", llm.ErrModelNotFound, "fix: set `model`"},
		{"openrouter", llm.ErrKeyLimitExhausted, "fix: raise the key's limit"},
		{"anthropic", errors.New("HTTP 500"), "fix: check the network"},
	}
	for _, tt := range tests {
		cfg := testConfig()
		cfg.LLMProvider = tt.provider
		out, err := runDoctor(t, Deps{Cfg: cfg, Telegram: &fakeTG{authorized: true}, LLM: &fakeLLM{err: tt.err}})
		if err == nil {
			t.Errorf("%s %v: got no error, want one", tt.provider, tt.err)
		}
		wantLines(t, out, "[FAIL] llm: ", tt.want)
	}
}

func TestRunInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(10*time.Millisecond, cancel)
	checker := &fakeLLM{}

	err := Run(ctx, Deps{Out: io.Discard, Cfg: testConfig(), Telegram: &fakeTG{hang: true}, LLM: checker})
	if !errors.Is(err, context.Canceled) || checker.called {
		t.Errorf("got err %v, llm checked %v, want context.Canceled and no llm check", err, checker.called)
	}
}

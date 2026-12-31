// Package doctor is the preflight use case: it checks the configuration, the
// Telegram sign-in, access to every chat of every route and the LLM key, and
// sends nothing (ADR-23). The report names chats by position only, never by ref
// or title: it ends up in Actions logs (NFR-2).
package doctor

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tgerr"

	"svodka/business/llm"
	"svodka/business/telegram"
	"svodka/config"
)

// Telegram connects to Telegram for the duration of one callback.
type Telegram interface {
	Run(ctx context.Context, fn func(ctx context.Context, s Session) error) error
}

// Session is what doctor asks of a connected account. All of it is read-only.
type Session interface {
	Authorized(ctx context.Context) (bool, error)
	Resolve(ctx context.Context, ref string) (telegram.Peer, error)
	FetchWindow(ctx context.Context, p telegram.Peer, since time.Time) (telegram.ChatMessages, error)
}

// LLM verifies the selected provider's credentials without a paid request.
type LLM interface {
	Check(ctx context.Context, model string) error
}

// Default deadlines of the individual checks.
const (
	defaultLoginTimeout = time.Minute     // connect + auth status
	defaultChatTimeout  = 2 * time.Minute // as in the digest run, so both agree
	defaultLLMTimeout   = 30 * time.Second
)

// Deps are the collaborators of Run, injected by main.
type Deps struct {
	Out io.Writer
	// Cfg is nil when the configuration could not be parsed at all.
	Cfg        *config.Config
	ConfigErrs []error
	Telegram   Telegram // required when Cfg is set
	LLM        LLM      // nil when the settings do not allow a check

	// Zero means the default.
	LoginTimeout, ChatTimeout, LLMTimeout time.Duration
}

const loginHint = "run `go run ./api/cmd/login` to create a new SVODKA_TELEGRAM_SESSION"

var (
	errNotAuthorized = errors.New("no authorized Telegram session")
	errLoginTimeout  = errors.New("timed out while connecting and checking the session")
)

// Run performs every check there is data for, writing each result as soon as it
// is known. It returns non-nil if any check failed or ctx was cancelled.
func Run(ctx context.Context, d Deps) error {
	if d.LoginTimeout == 0 {
		d.LoginTimeout = defaultLoginTimeout
	}
	if d.ChatTimeout == 0 {
		d.ChatTimeout = defaultChatTimeout
	}
	if d.LLMTimeout == 0 {
		d.LLMTimeout = defaultLLMTimeout
	}
	r := &report{out: d.Out}

	for _, err := range d.ConfigErrs {
		r.fail("config: "+err.Error(), "correct config.yml, or set the variable or secret named above")
	}
	if d.Cfg == nil {
		r.skip("telegram, chats and llm: the configuration could not be read")
	} else {
		if len(d.ConfigErrs) == 0 {
			r.ok("config")
		}
		r.telegram(ctx, d)
		if ctx.Err() == nil {
			r.llm(ctx, d)
		}
	}

	if err := ctx.Err(); err != nil {
		r.printf("\ninterrupted\n")
		return err
	}
	if r.failed > 0 {
		r.printf("\nfailed checks: %d\n", r.failed)
		return fmt.Errorf("failed checks: %d", r.failed)
	}
	r.printf("\nall checks passed\n")
	return nil
}

// report writes result lines and counts the failures.
type report struct {
	out    io.Writer
	failed int
}

func (r *report) printf(format string, args ...any) { _, _ = fmt.Fprintf(r.out, format, args...) }
func (r *report) ok(what string)                    { r.printf("[ok] %s\n", what) }
func (r *report) skip(what string)                  { r.printf("[skip] %s\n", what) }
func (r *report) fail(what, fix string) {
	r.failed++
	r.printf("[FAIL] %s\n       fix: %s\n", what, fix)
}

// telegram checks the sign-in and then, on the same connection, the chats.
func (r *report) telegram(ctx context.Context, d Deps) {
	if d.Cfg.Telegram.Session == "" {
		r.skip("telegram and chats: no session")
		return
	}

	// gotd keeps reconnecting until its context ends, so the sign-in needs a
	// deadline around Run itself. A timer, not context.WithTimeout: the chat
	// checks run inside the same Run and must not inherit that deadline.
	runCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(d.LoginTimeout, func() { cancel(errLoginTimeout) })
	defer timer.Stop()

	signedIn := false
	err := d.Telegram.Run(runCtx, func(ctx context.Context, s Session) error {
		authorized, err := s.Authorized(ctx)
		if !timer.Stop() {
			cancel(errLoginTimeout)
			return errLoginTimeout
		}
		if err != nil {
			return fmt.Errorf("auth status: %w", err)
		}
		if !authorized {
			return errNotAuthorized
		}
		signedIn = true
		r.ok("telegram: signed in")
		r.chats(ctx, d, s)
		return nil
	})

	switch {
	case ctx.Err() != nil: // interrupted; Run reports it
	case !signedIn:
		// Run returns nil when its context is cancelled before the callback.
		if errors.Is(context.Cause(runCtx), errLoginTimeout) {
			r.fail("telegram: "+errLoginTimeout.Error(), "check the network and run doctor again")
		} else {
			if err == nil {
				err = errors.New("connection closed before sign-in")
			}
			r.fail("telegram: "+err.Error(), telegramHint(err))
		}
		r.skip("chats: not signed in to Telegram")
	case err != nil:
		r.fail("telegram connection: "+err.Error(), telegramHint(err))
	}
}

// telegramHint tells a dead session apart from other connection failures.
func telegramHint(err error) string {
	var badBase64 base64.CorruptInputError
	if errors.Is(err, errNotAuthorized) || errors.As(err, &badBase64) || auth.IsUnauthorized(err) ||
		tgerr.Is(err, "AUTH_KEY_UNREGISTERED", "AUTH_KEY_DUPLICATED", "SESSION_REVOKED", "SESSION_EXPIRED") {
		return loginHint
	}
	return "check SVODKA_TELEGRAM_API_ID, SVODKA_TELEGRAM_API_HASH and the network; if they are fine, " + loginHint
}

// chats checks every chat of every route. Positions are zero-based, matching
// route and chat_index in the run's logs.
func (r *report) chats(ctx context.Context, d Deps, s Session) {
	for i, route := range d.Cfg.EffectiveRoutes() {
		prefix := ""
		if len(d.Cfg.Routes) > 0 {
			prefix = fmt.Sprintf("routes[%d].", i)
		}
		for j, ref := range route.SourceChats {
			label := fmt.Sprintf("%ssource_chats[%d]", prefix, j)
			r.chat(ctx, d.ChatTimeout, label, "", func(ctx context.Context) error {
				p, err := s.Resolve(ctx, ref)
				if err != nil {
					return err
				}
				// An empty window: one history request proves read access.
				_, err = s.FetchWindow(ctx, p, time.Now())
				return err
			})
		}
		r.chat(ctx, d.ChatTimeout, prefix+"target_chat", " (posting rights not checked)", func(ctx context.Context) error {
			if telegram.IsSelf(route.TargetChat) {
				return nil
			}
			_, err := s.Resolve(ctx, route.TargetChat)
			return err
		})
	}
}

// chat runs one chat check under its own deadline and reports it. The error text
// is never printed: it comes from libraries that may quote the chat ref.
func (r *report) chat(ctx context.Context, timeout time.Duration, label, note string, check func(context.Context) error) {
	if ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	err := check(ctx)
	switch {
	case err == nil:
		r.ok(label + note)
	case errors.Is(ctx.Err(), context.Canceled): // interrupted or disconnected
	case ctx.Err() != nil:
		r.fail(label+": timed out", "Telegram did not answer in time; run doctor again")
	default:
		reason := "cannot open the chat"
		if errors.Is(err, telegram.ErrInviteLink) {
			reason = "invite link"
		} else if rpc, ok := tgerr.As(err); ok {
			reason += " (" + rpc.Type + ")"
		}
		r.fail(label+": "+reason, "check the spelling and that the signed-in account can open this chat; "+
			"a numeric id works only for chats in your dialog list; invite links are not supported; if all that is right, run doctor again")
	}
}

// llm checks the selected provider's key.
func (r *report) llm(ctx context.Context, d Deps) {
	if d.LLM == nil {
		r.skip("llm: no key or unknown llm_provider (see the config check)")
		return
	}
	secret, passed := "SVODKA_ANTHROPIC_KEY", "llm: anthropic key and model accepted"
	if d.Cfg.LLMProvider == "openrouter" {
		secret, passed = "SVODKA_OPENROUTER_KEY", "llm: openrouter key accepted (model name and account balance not checked)"
	}

	ctx, cancel := context.WithTimeout(ctx, d.LLMTimeout)
	defer cancel()

	err := d.LLM.Check(ctx, d.Cfg.Model)
	var fix string
	switch {
	case err == nil:
		r.ok(passed)
		return
	case errors.Is(ctx.Err(), context.Canceled):
		return
	case ctx.Err() != nil:
		fix = "the provider did not answer in time; run doctor again"
	case errors.Is(err, llm.ErrKeyRejected):
		fix = "update the " + secret + " secret or variable with a valid key"
	case errors.Is(err, llm.ErrModelNotFound):
		fix = "set `model` in config.yml to an existing model id"
	case errors.Is(err, llm.ErrKeyLimitExhausted):
		fix = "raise the key's limit at openrouter.ai/keys, or put another key into " + secret
	default:
		fix = "check the network and the provider's status page, then run doctor again"
	}
	r.fail("llm: "+err.Error(), fix)
}

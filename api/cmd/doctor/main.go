// doctor checks a deployment before its first run: config, Telegram sign-in,
// access to every configured chat and the LLM key. It sends nothing (ADR-23).
package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gotd/td/tg"

	"svodka/app/doctor"
	"svodka/business/llm"
	"svodka/business/telegram"
	"svodka/config"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	cfg, errs := config.LoadForCheck()
	if cfg == nil && errors.Is(errs[0], config.ErrHelp) {
		return
	}
	deps := doctor.Deps{Out: os.Stdout, Cfg: cfg, ConfigErrs: errs}
	if cfg != nil {
		deps.Telegram = account{cfg}
		deps.LLM = newChecker(cfg)
	}
	if err := doctor.Run(ctx, deps); err != nil {
		os.Exit(1) // the report already says what failed
	}
}

// newChecker returns nil when there is no key or no known provider to check.
func newChecker(cfg *config.Config) doctor.LLM {
	switch {
	case cfg.LLMProvider == "anthropic" && cfg.Anthropic.Key != "":
		return llm.NewClaude(cfg.Anthropic.Key)
	case cfg.LLMProvider == "openrouter" && cfg.OpenRouter.Key != "":
		return llm.NewOpenRouter(cfg.OpenRouter.Key)
	default:
		return nil
	}
}

// account adapts the telegram package to doctor.Telegram.
type account struct{ cfg *config.Config }

func (a account) Run(ctx context.Context, fn func(context.Context, doctor.Session) error) error {
	client, err := telegram.New(ctx, a.cfg)
	if err != nil {
		return err
	}
	return client.Run(ctx, func(ctx context.Context, api *tg.Client) error {
		return fn(ctx, session{client: client, api: api, resolver: telegram.NewResolver(api)})
	})
}

type session struct {
	client   *telegram.Client
	api      *tg.Client
	resolver *telegram.Resolver
}

func (s session) Authorized(ctx context.Context) (bool, error) {
	status, err := s.client.Auth().Status(ctx)
	if err != nil {
		return false, err
	}
	return status.Authorized, nil
}

func (s session) Resolve(ctx context.Context, ref string) (telegram.Peer, error) {
	return s.resolver.Resolve(ctx, ref)
}

func (s session) FetchWindow(ctx context.Context, p telegram.Peer, since time.Time) (telegram.ChatMessages, error) {
	return telegram.FetchWindow(ctx, s.api, p, since)
}

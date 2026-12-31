# svodka

A Telegram daily-digest userbot: it reads the history of the chats you pick over a
time window, summarizes it with Claude, and posts the digest back to Telegram. It
runs as a scheduled GitHub Actions job — no servers, no database.

> 🇷🇺 На русском: [README.ru.md](README.ru.md)

## How it works (at a glance)

svodka signs in to Telegram **as you** (an MTProto userbot, not a bot), because a
regular bot cannot read the history of arbitrary chats. You sign in once,
interactively; that produces a base64 *session* which is stored as a GitHub secret
and reused by every scheduled run. Each run reads the configured chats over the last
`window_hours`, summarizes them with Claude (map-reduce when the volume is large), and
posts the digest to your `target_chat`.

## Deploy

### Prerequisites
- A Telegram account.
- `api_id` and `api_hash` from <https://my.telegram.org> → **API development tools**.
- An Anthropic API key from <https://console.anthropic.com>.

### Why a private repository
A public repo would expose your Actions logs and the account they run under. Create
the project from this template as a **private** repository.

### Steps

1. [![Use this template](https://img.shields.io/badge/Use_this_template-2ea44f?style=for-the-badge&logo=github&logoColor=white)](https://github.com/new?template_name=svodka&template_owner=loadkpi) — set visibility to **Private**, click **Create repository**.
2. Get `api_id` / `api_hash` at <https://my.telegram.org>.
3. **Sign in to Telegram** (one time). Open a Codespace — a browser terminal, so you
   need no local toolchain — make `api_id`/`api_hash` available with the `SVODKA_`
   prefix, and run the login command. The Codespace may take a few minutes to start
   ("Building codespace…") before a terminal is available — this is normal, just wait.
   ```sh
   export SVODKA_TELEGRAM_API_ID=<api_id>
   export SVODKA_TELEGRAM_API_HASH=<api_hash>
   go run ./api/cmd/login
   ```
   Enter your phone number, the code Telegram sends you, and your 2FA password if you
   have one. On success the session is saved:
   - If the `gh` CLI is present and allowed to write secrets, login stores it
     automatically as the `SVODKA_TELEGRAM_SESSION` secret.
   - Otherwise login prints the session string with a warning. Copy it into
     **Settings → Secrets and variables → Actions** as `SVODKA_TELEGRAM_SESSION`
     yourself, then clear your terminal.

   It always signs in afresh, ignoring an already set `SVODKA_TELEGRAM_SESSION`.

   The login command never logs your phone, code or password, and prints the session
   only in the manual-fallback case.
4. **Add your Anthropic key** as a repository Actions secret `SVODKA_ANTHROPIC_KEY`
   (Settings → Secrets and variables → Actions). If you also want to test-run from the
   Codespace, export it there too.
5. **Edit `config.yml`** (the web UI is fine): list your `source_chats` and keep
   `target_chat: "me"` for now. See [Configuration](#configuration) below.
6. **Check before the first run.** **Actions** tab (enable workflows if prompted) →
   **Doctor** → **Run workflow**. A green run means the config, the Telegram session,
   every chat and the LLM key are fine; nothing is sent. See
   [Check before the first run](#check-before-the-first-run).
7. **Test it.** Open the **Actions** tab, pick
   **Daily digest** → **Run workflow**. With `target_chat: "me"` the digest lands in
   your **Saved Messages**. Confirm the run logs are clean (only metrics — no message
   content or secrets).
8. **Go live.** Change `target_chat` to a group/channel you can post to. Adjust the
   schedule if you like — see [Schedule](#schedule).

### Check before the first run

`doctor` checks a setup without sending anything. Run it from the **Actions** tab
(**Doctor** → **Run workflow**) — a secret cannot be read back, so that is usually the
only place that has your session — or locally with the same `SVODKA_` variables as the
job:

```sh
make doctor                                          # uses config.yml
go run ./api/cmd/doctor --config config.local.yml    # or another file
```

Do not run it locally while a scheduled run is in progress: one Telegram session used
from two places at once is invalidated (`AUTH_KEY_DUPLICATED`). In Actions the two
workflows take turns, but only one run can wait: starting Doctor again while a digest is
waiting cancels that digest.

| Checked | Not checked |
|---|---|
| `config.yml` and required secrets | — |
| the Telegram session | — |
| every source chat can be resolved and its history read | — |
| every target chat can be resolved | whether you may **post** there |
| the LLM key; with `anthropic` also the model | with `openrouter`: the model name and the account balance (only the key's own credit limit) |

Chats are named by their position, never by name, and positions start at **0**:
`source_chats[1]` is the second chat of the list, `routes[0].target_chat` is the target of
the first route. A failed check makes the run red, for example:

```
[ok] config
[ok] telegram: signed in
[ok] source_chats[0]
[FAIL] source_chats[1]: cannot open the chat (USERNAME_NOT_OCCUPIED)
       fix: check the spelling and that the signed-in account can open this chat; a numeric id works only for chats in your dialog list; invite links are not supported; if all that is right, run doctor again
[ok] target_chat (posting rights not checked)
[ok] llm: anthropic key and model accepted

failed checks: 1
```

## Configuration

Non-secret settings live in `config.yml` (edit it in the web UI). Secrets never go
here. See [`config.example.yml`](config.example.yml) for a documented example.

| Setting | Default | Meaning |
|---|---|---|
| `source_chats` | — (required) | Chats to read: `@username`, a `t.me/<name>` link, or a numeric id for private chats without a username. |
| `target_chat` | `"me"` | Where to post. `"me"` = your Saved Messages (safe preview); `"@group"` = a group/channel (go live). |
| `window_hours` | `24` | How far back to read, in hours. `0` in the file means the default; `--window-hours 0` is an error. |
| `output_lang` | `"ru"` | Digest language (ISO 639-1, e.g. `ru`, `en`). |
| `timezone` | `"UTC"` | IANA timezone for time wording in the digest (the example uses `Europe/Belgrade`). Checked at startup: an unknown name stops the run before it connects to Telegram. |
| `llm_provider` | `"anthropic"` | LLM backend: `anthropic` (direct API, default) or `openrouter` (one key, hundreds of models via OpenRouter's OpenAI-compatible API; needs `SVODKA_OPENROUTER_KEY`). |
| `model` | `"claude-sonnet-4-6"` | With `anthropic` — an Anthropic model id (cheaper ↔ better): `claude-haiku-4-5` (cheapest/fastest, fine for most digests) · `claude-sonnet-4-6` (balanced) · `claude-opus-4-8` (highest quality). With `openrouter` — **required**, a `vendor/model` slug from [openrouter.ai/models](https://openrouter.ai/models) (e.g. `openai/gpt-5`). |
| `max_output_tokens` | `2000` | Output token budget for the summary. If the digest is cut off at this limit, a note at its end says so. |
| `extra_instructions` | `""` | Optional free-text guidance appended to the digest prompt (tone, structure, what to emphasize). Empty = default; Telegram formatting rules still win. |
| `backlinks` | `true` | Add source links to digest items so you can jump to the original message. Channels/supergroups only. A channel with a public @username gets a public `t.me/<username>/<msg>` link, openable by anyone; without one, a private `t.me/c/<id>/<msg>` link that opens **only for members** of that chat. Set `false` to disable. |
| `routes` | — (optional) | Fan out several digests in one run: a list of `{source_chats, target_chat}`. See [Multiple digests](#multiple-digests-routes) below. |

### Choosing the LLM provider

`anthropic` (default) talks to the Anthropic API directly and works out of the box with
`SVODKA_ANTHROPIC_KEY`. Set `llm_provider: openrouter` to route the same summarization
through [OpenRouter](https://openrouter.ai) instead: one `SVODKA_OPENROUTER_KEY` secret
unlocks hundreds of models, which is handy for experimenting with quality vs cost. With
OpenRouter, `model` is required and uses the `vendor/model` slug format (e.g.
`openai/gpt-5`, `google/gemini-2.5-pro`).

### Multiple digests (`routes`)

By default svodka builds **one** digest from `source_chats` and posts it to one
`target_chat`. To send different chats to different targets in a single run, add a
`routes` list — each route is its own `source_chats` → `target_chat`:

```yaml
routes:
  - target_chat: "@team_one"
    source_chats: ["@chat_a", "@chat_b"]
  - target_chat: "@team_two"   # omit or "" -> Saved Messages
    source_chats: ["@chat_c"]
```

When `routes` is set, the top-level `source_chats`/`target_chat` are ignored, but all
other settings (`window_hours`, `output_lang`, `model`, `backlinks`, …) stay **global**
across every route. Leave `routes` out for the default single-digest behavior. Routes run
independently: if one fails the others still go out, and the run is reported as failed.

### Local one-off overrides (flags)

For a single local run you can override any setting with a flag instead of editing
`config.yml` — handy for tuning the prompt or model and previewing into Saved Messages:

```sh
go run ./api/cmd/svodka \
  --target-chat me --window-hours 2 \
  --model claude-haiku-4-5 \
  --source-chats "@chat_one,@chat_two" \
  --extra-instructions "Keep it to 5 bullets."
```

Precedence is **flag > `config.yml` > default**, and only flags you actually pass take
effect (an unset flag changes nothing). Every setting has a kebab-case flag
(`--window-hours`, `--target-chat`, `--output-lang`, `--timezone`, `--model`,
`--max-output-tokens`, `--extra-instructions`, `--backlinks`, `--source-chats`); run with `--help` to
list them. The **scheduled run in GitHub Actions uses `config.yml`** — flags are a local
convenience only.

### Comparing models locally (eval)

`go run ./api/cmd/eval` compares digest quality/cost across models on an identical input,
entirely locally — it never posts to Telegram. `capture` reuses the same Telegram
session/config as the main job (no LLM key needed) to freeze the current window into a
snapshot file; `run` then builds a digest per candidate model from that snapshot, so every
model sees byte-identical input:

```sh
go run ./api/cmd/eval capture --config config.local.yml --window-hours 24

SVODKA_OPENROUTER_KEY=... go run ./api/cmd/eval run \
  --snapshot eval/capture-20260711-120000.json \
  --models "openai/gpt-5,google/gemini-2.5-pro,anthropic/claude-sonnet-4-6"
```

`run` needs `SVODKA_OPENROUTER_KEY`: every candidate goes through OpenRouter regardless of
vendor, including Anthropic models via the `anthropic/...` namespace. All output —
snapshots, per-model digests, and the summary table — lands in the gitignored `eval/`
directory and is never committed.

## Secrets

All secrets are GitHub Actions secrets, prefixed with `SVODKA_`. They never appear in
`config.yml`, the code, logs or output.

| Secret | Where from | Notes |
|---|---|---|
| `SVODKA_TELEGRAM_API_ID` | my.telegram.org | integer |
| `SVODKA_TELEGRAM_API_HASH` | my.telegram.org | keep private |
| `SVODKA_TELEGRAM_SESSION` | produced by `login` | **full access to your account** — never share |
| `SVODKA_ANTHROPIC_KEY` | console.anthropic.com | Anthropic API key (needed with the default `llm_provider: anthropic`) |
| `SVODKA_OPENROUTER_KEY` | openrouter.ai/keys | *optional* — only when `llm_provider: openrouter` |

> **Heads-up on the variable name.** The config reader adds the `SVODKA_` prefix
> automatically, so a missing-value error may print the bare tag, e.g.
> `required field APIID (env: TELEGRAM_API_ID)`. The variable you actually set is
> **`SVODKA_TELEGRAM_API_ID`** — with the prefix.

## Schedule

The job runs daily at **06:00 UTC** by default. Edit the `cron` line in
[`.github/workflows/daily.yml`](.github/workflows/daily.yml) to change it, or use
**Run workflow** for a manual run any time.

- **GitHub cron is always UTC.** Subtract your UTC offset to pick a local time
  (e.g. 08:00 Europe/Belgrade in summer = 06:00 UTC).
- Scheduled runs are **best-effort** and may be delayed.
- A scheduled workflow is **disabled after 60 days** without repository activity —
  push a commit or re-enable it to resume.
- Runner IPs change between runs, so Telegram may occasionally show a **"new login"**
  notification; your existing session keeps working.

## If a run fails

A failed run of **Daily digest** (scheduled or manual) shows up in three places:

- **Issues** — an issue titled `Daily digest failed`, assigned to you (in an
  organization repository it has no assignee, so only people watching the repository
  are notified). It holds only a link to the run and
  what to do next, never error text, settings or chat names. While it stays open,
  further failures are added to it as comments; once you close it, the next failure
  opens a new one. **Issues must be enabled** (Settings → General → Features).
- **Actions** tab — the run and its log.
- GitHub's own notification email about the failed workflow, if your notification
  settings allow it.

Open the run log first (**Actions → Doctor → Run workflow** also tells which part of
the setup is broken). A dead Telegram session shows up as `no authorized Telegram
session`, `AUTH_KEY_UNREGISTERED`, `AUTH_KEY_DUPLICATED` or `SESSION_REVOKED`. To
refresh it, sign in again as in [step 3](#steps): open a Codespace and run

```sh
export SVODKA_TELEGRAM_API_ID=<api_id>
export SVODKA_TELEGRAM_API_HASH=<api_hash>
go run ./api/cmd/login
```

If login does not store the `SVODKA_TELEGRAM_SESSION` secret itself, paste the printed
string into it. Then run **Actions → Daily digest → Run workflow** and close the
issue once the run is green. `AUTH_KEY_DUPLICATED` means the session was used from two
places at once: don't run it locally while the workflow is running.

## Updating from the template

A repository created from a template has **no link** to it, so there's no
one-click "update" button — you pull new versions over a git remote. Do it in a
Codespace terminal (or any local clone). One-time setup:

```sh
git remote add template https://github.com/loadkpi/svodka.git
```

Then, whenever you want the latest version:

```sh
git fetch template
git merge template/main --allow-unrelated-histories   # --allow-unrelated-histories is only needed the first time
git push
```

- **The first merge conflicts a lot — that's normal.** With unrelated histories
  git treats every file both sides ever changed as an add/add conflict. Resolve
  in bulk: take the **template** side for everything except the files you
  customized:
  ```sh
  git diff --name-only --diff-filter=U | while read f; do
    case "$f" in
      config.yml|.github/workflows/daily.yml) git checkout --ours -- "$f";;
      *) git checkout --theirs -- "$f";;
    esac; git add "$f"
  done
  git commit
  ```
  Later merges share history and only conflict where you actually diverge.
- **Keep your own `config.yml`.** It's the file you customized, so a merge will
  usually conflict there — resolve it by keeping **your** chats/targets while
  taking any new keys the update introduces (`git checkout --ours config.yml`
  keeps your version wholesale). Your **secrets are untouched** — they live in
  GitHub Secrets, not in the repo.
- **If you changed the cron in `daily.yml`, it conflicts too.** Keep your
  schedule, but compare against the template version afterwards: updates may add
  new secret lines to the `Run digest` step's `env:` (e.g.
  `SVODKA_OPENROUTER_KEY` appeared this way) — without them a newly configured
  provider can't see its key.
- **If you keep your own `daily.yml`, bring over two things by hand:** the
  `report-failure` job (opens an issue when a run fails) and the `concurrency`
  block of the `digest` job.
- Re-run the acceptance gate after merging (`make build && make vet && make test`)
  and trigger **Run workflow** to confirm the update works before the next scheduled
  run. To keep the test out of your real chats, first set `target_chat: "me"` in
  `config.yml` — **in every route** if you use `routes`, because the top-level
  `target_chat` is ignored then. Commit and push that change before running (the
  workflow reads `config.yml` from the repo), and restore your targets afterwards.
- If the histories have diverged badly and you don't have local changes worth
  keeping besides `config.yml`, you can instead cherry-pick specific commits
  (`git log template/main` to see them, then `git cherry-pick <sha>`).

## Security & privacy
- The session grants full access to your Telegram account. Keep the repo private and
  never commit or share the session string.
- Secrets live only in GitHub Secrets — never in `config.yml` or the code.
- The logger records only metrics and your numeric user id, never message content;
  the underlying MTProto logger is disabled.

## License
MIT — see [LICENSE](LICENSE).

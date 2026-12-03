```
███████╗███████╗███████╗██╗  ██╗██╗   ██╗
██╔════╝██╔════╝██╔════╝██║  ██║╚██╗ ██╔╝
███████╗█████╗  ███████╗███████║ ╚████╔╝
╚════██║██╔══╝  ╚════██║██╔══██║  ╚██╔╝
███████║███████╗███████║██║  ██║   ██║
╚══════╝╚══════╝╚══════╝╚═╝  ╚═╝   ╚═╝
```

# seshy

**Find and resume any past coding-agent session, in any directory.**

Every coding agent stores its history in its own place, in its own format. Yesterday's
session is in there somewhere — you just can't get back to it. Run `seshy` in a repo and
get a terminal UI of every past agent session that ran there, newest first, color-coded by
agent. Fuzzy-find it, press **Enter**, and you're dropped straight back into that
conversation via the agent's own native resume.

A single static Go binary. Zero dependencies. Works with no config — with a small optional
config when you want to hide headless runs.

- One fuzzy-searchable list per directory, newest first, color-coded by agent
- Resume the **real** conversation via each agent's own native command — never a summary
- Search the *contents* of every past session across every agent
- Browse the most recent sessions across **every repo** on your machine
- See every agent's retention policy — and stop the ones that silently delete your history
- Scriptable: JSON out, with the exact resume command on every session
- Read-only on your sessions — it never touches history; `retention set`/`protect` edit
  agent *settings* files only when you ask, with a `.bak` backup first

> Website: **[seshy.dev](https://seshy.dev)** · Repo: **github.com/buddyh/seshy**

## Supported agents

seshy reads sessions from eight coding agents and shows them in one unified list:

| Agent | Vendor | Resume command |
| --- | --- | --- |
| Claude Code | Anthropic | `claude --resume <id>` |
| Codex | OpenAI | `codex resume <id>` |
| Grok | xAI | `grok --resume <id>` |
| pi | coding agent | `pi --session <path>` |
| OpenCode | opencode | `opencode -s <id>` |
| Antigravity | Google | `agy --conversation=<id>` |
| Gemini CLI | Google | `gemini --resume <id>` |
| Droid | Factory | `droid --resume <id>` |

Each agent's session store is read natively, concurrently, and read-only.

Antigravity conversations are found through the CLI's last-conversation map and through
`brain/<id>/.system_generated/logs/transcript.jsonl` in the CLI (`~/.gemini/antigravity-cli`)
and IDE (`~/.gemini/antigravity`, `~/.gemini/antigravity-ide`) stores. Search covers the user
and assistant text of those transcripts, not tool steps. Conversations known only from the
transcript have no working directory unless the CLI map names one, so they appear in
machine-wide searches but not in per-directory listings.

Gemini CLI chats (`~/.gemini/tmp/*/chats/session-*.json`) are searched by message text.
The working directory comes from the project's `.project_root`, or from `~/.gemini/projects.json`.
`gemini --resume <id>` takes the session UUID and looks it up among the chats of the current
project, so seshy runs it from the session's directory. Sessions without a known directory
cannot be resumed this way. The MCP/ChatGPT plugin does not serve Gemini CLI chats.

`seshy retention` covers two more stores (Cursor CLI, Copilot CLI) that
don't have session support yet.

## Install

**Homebrew**

```sh
brew install buddyh/tap/seshy
```

**Go**

```sh
go install github.com/buddyh/seshy@latest
```

## Quick start

```sh
seshy            # interactive picker for the current directory
seshy last       # resume the most recent session here, no questions asked
seshy all        # picker of the most recent sessions across every repo
seshy search "force push"   # find sessions whose contents mention something
```

Run `seshy` in a repo to open the interactive picker:

| Key | Action |
| --- | --- |
| `↑` / `↓` | move |
| `/` or type | fuzzy-filter (by prompt, agent, or repo) |
| `p` | toggle preview pane (first prompt · last message · resume command) |
| `y` | copy the selected session's full ID |
| `a` | choose another installed agent and launch it with a handoff prompt |
| `h` | hide/show headless & automated runs (`claude -p` / SDK, `codex exec`); persists to config |
| `↵` | resume the selected session in its native agent |
| `q` | quit |

## Commands

```sh
seshy [path]            # interactive picker for a directory (default: cwd)
seshy list [path]       # table for humans; JSON when piped
seshy summary [path]    # compact digest of a project's sessions (agent-friendly)
seshy last [path]       # resume the most recent session in the directory
seshy all               # most recent sessions across every repo (paged as you scroll)
seshy sessions          # every session across all agents/repos as JSON (an index for tooling)
seshy search <pattern>  # search session contents across agents (excerpt + resume per hit)
seshy retention         # per-agent session stores, disk usage, and deletion policies
seshy config            # show settings (and where they live)
```

### `seshy all` — across every repo, paged

`seshy all` opens a picker of the most recent sessions across **every** repo on the
machine, newest first, showing the repo each session belongs to. It loads a page at a time
and pulls in more as you scroll — the header shows `showing N of M` — so it stays instant
even with thousands of sessions on disk. Repo names are fuzzy-filterable.

### `seshy search` — search the contents of past sessions

```sh
seshy search "react ink"                 # everywhere, every agent
seshy search "xterm" --agent codex       # one agent
seshy search '"rate limiter" retry'       # exact phrase and another term
seshy search --literal -i "rate limiter"  # case-insensitive raw substring
seshy search --regex "seshy|recall"      # regex
seshy search "TUI" ~/repos/myapp         # scope to one repo
seshy search "handoff" --days 7           # limit the search to recent sessions
```

Search finds messages that contain every term, ignoring case. Quoted phrases must appear together.
Results combine relevance and recency by default. Use `--sort recent` for newest-first order,
or `--literal` and `--regex` to search raw records. Each hit includes an excerpt and the native
command to resume the session. JSON is the default when piped.

### `seshy view` — read a conversation window

```sh
seshy view <id> --around '"rate limiter" retry' -C 3 -o json
seshy view <id> -C 3                     # latest turn and three preceding turns
```

Use a full ID from a search result, a unique prefix, or `agent:id` to resolve an ambiguous ID.
`--around` uses the same terms and quoted phrases as search and selects the first matching turn.
Search excerpts, search previews, and view text redact common credentials by default. Use `--raw`
to include them in the output.

### `seshy sessions` — the full index

`seshy sessions` prints every discovered session across all agents and directories as JSON
— path, agent, dir, mtime, id, and resume command — uncapped and **without** reading file
contents. It's a fast index for search skills and pipelines. Scope it with `--agent`.

`search`, `list`, and `sessions` accept `--since`, `--until`, and `--days` to filter by session
modification time. Use a local date such as `2026-11-30`, `today`, or `yesterday`, an RFC3339
timestamp, or a relative time such as `-7d` or `24h`. `--until` includes the whole day when given
a date. Use `--days N` as a shorthand for `--since -Nd`.

### `seshy retention` — who is deleting your history

Some agents keep every session forever. Two of them quietly don't: **Claude Code** and
**Gemini CLI** both delete sessions older than **30 days by default**, on a sweep that
runs at startup. `seshy retention` puts every agent's store, disk usage, and deletion
policy in one table:

```
  AGENT     STORE                       SIZE  SESSIONS   OLDEST   POLICY
  Claude    ~/.claude/projects        1.3 GB     5,797  29d ago   [!] auto-deletes after 30d (default)
  Codex     ~/.codex/sessions         5.2 GB     2,203  9mo ago   keeps sessions forever
  Gemini    ~/.gemini/tmp/*/chats     6.6 MB        32  7mo ago   [!] auto-deletes after 30d (default)
  ...
  [!] 2 agents delete old sessions. Keep a year of history: seshy retention protect
```

That `OLDEST` column is the tell: a store whose oldest session is 29 days old is a store
being actively emptied. Ten agents are covered — the seven resumable ones plus Gemini CLI,
Cursor CLI, and Copilot CLI.

Fix the deleters, one agent at a time or in one shot:

```sh
seshy retention                      # the table above (-o json / ndjson for tooling)
seshy retention set claude 365      # ~/.claude/settings.json  cleanupPeriodDays = 365
seshy retention set claude off      # keep indefinitely (writes 99999; there is no off switch)
seshy retention set gemini 365d     # ~/.gemini/settings.json  sessionRetention.maxAge
seshy retention set gemini off      # sessionRetention.enabled = false
seshy retention protect             # raise every auto-deleting agent to >= 365 days
seshy retention protect --days 730 --yes
```

Safety, since these edit files owned by other tools:

- Every write backs the file up to `<file>.bak` first, preserves unknown keys, and
  refuses to touch a file that isn't valid JSON.
- `protect` shows the exact before -> after edits and asks before writing (`--yes` to
  skip; required when non-interactive).
- seshy never writes `0` for Claude's `cleanupPeriodDays` — old versions treated it as
  "never save sessions at all".
- seshy reads/writes the user-level settings file; a project-level or managed policy can
  still override it. Gemini durations: `d`/`h`/`w`/`m` — `m` is **months**, not minutes.
- Droid's `sessionRetentionDays` governs Factory **cloud** copies; local files are never
  deleted, so seshy reports it but doesn't manage it. Codex, Grok, pi, OpenCode,
  Antigravity, Cursor, and Copilot keep everything with no retention setting to manage.

## Config

seshy works with no config. When you want to hide non-interactive (headless) runs — `claude
-p` / Agent-SDK sessions and `codex exec` sessions — toggle them off:

```sh
seshy config                               # show current settings + file path
seshy config set hideClaudeHeadless true   # hide claude -p / Agent-SDK sessions
seshy config set hideCodexExec true        # hide `codex exec` sessions
```

Settings live in `~/.config/seshy/config.json` (or `$XDG_CONFIG_HOME/seshy/config.json`)
and apply to every listing — the picker, `list`, `all`, `sessions`, and `search`. Both
filters are **off by default**, so interactive sessions and headless runs all show until
you opt out.

| Key | Hides |
| --- | --- |
| `hideClaudeHeadless` | Claude sessions started with `claude -p` / the Agent SDK (`entrypoint: sdk-cli`) |
| `hideCodexExec` | Codex sessions started via `codex exec` (`source: exec`) |

## Flags

```
-C, --cwd <dir>       target directory (default: current dir)
    --all             include subdirectories
    --agent <name>    filter to one agent (claude|codex|grok|pi|opencode|agy|droid|gemini)
-n, --num <int>       max sessions per agent (default 10; 'all' defaults to 20)
-o, --format <fmt>    output: table | json | ndjson
```

## Scriptable

`seshy list`, `seshy sessions`, and `seshy search` print JSON when their output is piped,
and every session includes the exact native command to resume it:

```sh
seshy list ~/repos/myapp | jq -r '.sessions[] | "\(.agent)\t\(.resume)"'
# claude   claude --resume e95bcb24-5f2d-4a11-b604-cc8cef437c2c
# codex    codex resume 019e41f5-ece9-73f3-858e-56aa1901baab

# resume the latest Codex session in a repo from a script
cd "$(seshy list ~/repos/api --agent codex -o json | jq -r '.sessions[0].dir')" \
  && eval "$(seshy list ~/repos/api --agent codex -o json | jq -r '.sessions[0].resume')"
```

## How resume works

seshy never reformats or summarizes your history. When you pick a session it execs the
agent's own resume command (`claude --resume …`, `codex resume …`, etc.) in the right
directory — so you continue the **real** conversation with the agent's full native context,
not a lossy summary.

Everything runs locally against the session files the agents already write. seshy reads
them read-only; it never modifies your history.

The picker also supports cross-agent handoff without pretending that one agent can natively
resume another agent's conversation. Press `a`, choose an installed target, and seshy opens it
in the source session's working directory with a prompt containing the source agent, session ID,
transcript path, and working directory. The receiving agent is told to recover the prior context
and verify the current workspace before continuing. Press `y` when you only need the raw session ID.

## Claude Code skills

This repo ships two [Claude Code](https://claude.com/claude-code) skills under
[`.claude/skills/`](.claude/skills) so an agent can search and resume your history
conversationally:

- **`conversation-search`** — search the contents of past sessions across every agent and
  surface each hit with its resume command ("find where we discussed the album thing").
- **`seshy`** — operate the seshy CLI: list, summarize, find the last session, browse
  across repos, and configure headless filtering.

To use them globally, copy them into your skills directory:

```sh
cp -r .claude/skills/seshy .claude/skills/conversation-search ~/.claude/skills/
```

Or, when working inside a clone of this repo, Claude Code discovers them automatically.

## Local conversation recovery plugin

The [Seshy plugin](plugins/seshy/README.md) adds local MCP tools, a session library UI,
and a recovery skill for ChatGPT desktop Work / Codex. It searches coding-agent history,
returns sourced excerpts, and prepares context for the current chat. Native resume commands
are displayed for the user to run. The plugin does not launch agents or modify history.

Build it with `tools/build-plugin.sh` using the declared Go toolchain and cached dependencies.
See [verification boundaries](docs/chatgpt-plugin-verification.md) before treating source,
an archive, an installed plugin, or native host behavior as the same result.

## Build from source

```sh
git clone https://github.com/buddyh/seshy
cd seshy
go build -o seshy .
./seshy --help
```

Requires Go 1.27.3+. The codebase lives in `internal/` — `agents/` (per-agent collectors and
the resume model), `render/` (table/JSON/summary output), `tui/` (the Bubble Tea picker),
`retention/` (per-agent stores, policies, and the settings writers), `store/` (shared read
helpers), and `config/` (settings). `go test ./...` runs the suite; the JSON contract for
`retention -o json` is golden-tested (regenerate with `UPDATE_GOLDEN=1`).

## License

MIT — see [LICENSE](LICENSE).
```

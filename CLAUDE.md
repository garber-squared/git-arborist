# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

git-arborist is a Go terminal dashboard (TUI) for monitoring Git worktrees in tmux environments. It shows branch, PR status, git status, and agent state for each worktree, with event-driven updates via filesystem watching.

## Build & Run

```bash
make go-build           # Build binary to ./arborist (repo root)
make dashboard          # Build and run (alias: make tui)
make install            # Build and (re)link ~/bin/arborist -> ./arborist
go build -o arborist ./cmd/arborist  # Direct build
```

Build to the **repo root**, not `./bin/`. The `arborist` on PATH (`~/bin`,
`~/.local/bin`, `~/.dotfiles/local/bin`) is a symlink to `./arborist`, so
building there refreshes the installed binary. A stale `./bin/arborist` may
exist from older builds; nothing points at it.

**External tool dependencies:** git, gh (GitHub CLI), tmux
**Platform:** Linux only — agent detection reads `/proc/<pid>/comm`, `/proc/<pid>/cmdline`, and `/proc/<pid>/task/<pid>/children`

## Testing

Mostly manual — build, launch in a repo with worktrees, and verify keyboard
navigation and live updates. The worktree-creation logic has hermetic tests
(`internal/worktree/create_test.go` builds throwaway repos in `t.TempDir()`,
`internal/tui/create_test.go` drives the picker's state machine); run them with
`go test ./...`. Nothing else is covered.

## Architecture

**Entry point:** `cmd/arborist/main.go` — detects git repo root, creates Bubble Tea program, wires `p.Send` as the callback for the file watcher to inject `FileChangedMsg` into the event loop.

**Core packages under `internal/`:**

- **tui/** — Bubble Tea UI layer:
  - `model.go` — Model struct with rows (one per worktree), cursor, watcher, layout state
  - `view.go` — Renders horizontal tile layout (up to 3 visible) with borders, embedded tmux pane content, scroll indicators
  - `update.go` — Handles keyboard input, periodic timers (agent detection every 3s, pane content every 2s), file watcher events, and row refresh logic
  - `create.go` — The `c` create-worktree flow: a two-stage fuzzy picker (branch, then base branch when the branch does not exist yet) plus the background command that creates the worktree
- **port/** — The dev-port registry (`<main repo root>/.worktree-ports`, `<dir> <port>` lines, base 8080, main checkout holds the base). Deliberately format-compatible with the `worktree-port.sh` helper a repo may already have, so both can read and write it; opt-in via an existing registry or `git config arborist.portBase`
- **worktree/** — Parses `git worktree list --porcelain` to discover worktrees; also handles prune, remove, and creation (`create.go`: branch candidates, base branches, `git worktree add`, `.git/info/exclude`, sharing `.env*`/`.claude` config with the new worktree)
- **gitstatus/** — Runs `git status --porcelain` and `git rev-list --left-right --count` for clean/dirty and ahead/behind
- **pr/** — Uses `gh pr view` to fetch PR number, title, state, draft status
- **agent/** — Two detection mechanisms: (1) reads `.sideby/agent/state.json` for explicit agent state, (2) walks process trees from tmux pane PIDs via `/proc` to find running Claude/Codex processes and classify activity (running vs waiting)
- **tmux/** — Jump to pane, find window by path, list panes, capture pane content, send keys, kill window
- **watcher/** — Uses fsnotify to watch `.sideby/agent/` and `.git/` dirs per worktree, plus each worktree's Claude Code transcript dir (`~/.claude/projects/<path with non-alphanumerics as ->/`, names over 200 chars truncated + hashed) so a session working without touching files still flashes `⚡claude`; derives worktree path from changed file path, sends typed `FileChangedMsg` to Bubble Tea for targeted row refreshes

**Data flow:** Discover worktrees → fetch all row data in parallel (git status + PR + agent state) → auto-remove worktrees with merged PRs → set up per-worktree file watchers → render tiles → event loop handles keyboard input, periodic ticks, and file change events for targeted refreshes.

## Key Patterns

- All external data (git, gh, tmux) is gathered by shelling out to CLI commands, not via libraries
- Anything network-bound (PR lookups, `git fetch`, `gh issue develop`, worktree creation) runs as a `tea.Cmd` and reports back as a message, never inline in `Update`
- arborist finds its own tmux pane via `TMUX_PANE`, not `tmux display-message`: the latter reports the session's *active* window, which stops being ours as soon as we create a window elsewhere
- File watchers handle both normal repos (`.git` as directory) and linked worktrees (`.git` as file with `gitdir:` reference)
- Worktrees whose PR is **merged** are automatically deleted (tmux window killed + Docker containers removed + worktree force-removed) on every full refresh — see `applyPR` in `internal/tui/update.go`. A PR closed *without* merging does not trigger teardown: the branch usually still holds work, so its tile stays and removal is manual via `d`
- What a new worktree's tmux window runs is composed by `worktree.WindowCommand(wt, mode)` from three repo-supplied pieces, so no framework is hardcoded in arborist — resist adding one. **setup**: `git config arborist.setup`, else the worktree's own `scripts/worktree-setup.sh` / `worktree-setup.sh` (called with the worktree path as `$1`). **start**: `git config arborist.start`. **watch**: `git config arborist.watch`, defaulting to a colored `git status` watcher. `ModeWork` = `setup && start` (no agent into a half-installed tree), `ModeWatch` = `setup ; watch` (a failed setup is when the status matters most). This mirrors `worktree.sh` / `worktree.sh --watch` in the user's main repo
- `c` creates in work mode, `C` in watch mode (the picker title shows which); `n`/`N` open windows in work mode. Cwd is the worktree, `ARBORIST_WORKTREE`/`ARBORIST_BRANCH`/`ARBORIST_ISSUE` are exported, and `exec $SHELL` follows so the pane survives a failed command. Deliberately *not* run by refreshAll's window creation: that fires unprompted for every pane-less worktree on every refresh, so it would re-run installs and relaunch agents
- New worktrees are created at `<repo root>/worktrees/<branch>` by `c`. An existing branch is checked out as-is (or created from its remote); a new branch or an issue number (`gh issue develop`) needs a base branch, so the picker asks for one. New branches always target the superproject, never a submodule
- `git config arborist.issueLabel` (opt-in, since it writes to GitHub) makes worktree creation label the linked issue, creating the label if the repo lacks it. Note the two issue-number rules in `internal/pr`: `LinkedIssueNumber` is strict (leading `<number>-` of the last path segment) because it drives that write — `release-1.6.0` must not resolve to #1 — while `IssueNumberFromBranch` stays loose for `I` and `ARBORIST_ISSUE`. `gh label list --search` matches loosely, so label existence is checked by exact name
- Worktree **families** (`internal/tui/family.go`): a worktree whose issue is a GitHub sub-issue (`gh issue view <n> --json parent`, fetched with the PR in `fetchPRCmd`, issue from the strict `LinkedIssueNumber`) belongs to its parent issue's worktree. Roles come from that link, not from activity, so they hold while idle: the parent shows `◆ N subs`, each sub `↳ #<parent>` (dimmed when the parent has no worktree here), and a family shares a border colour (`familyPalette`; submodule tint wins). The runtime half is inferred: a sub that changes on disk with no agent of its own while its parent has one is "driven" — its activity label reads `⚡file←#<parent>` and the parent's badge gains `→#<sub>`. Matching is per `RepoRoot`, since issue numbers are per repository. `m` cycles the grid through all / masters (parents) / masters + stand-alone (neither role) / masters + slaves / slaves / stand-alone (`familyView`), filtering on role alone and combining with `f`
- `R` pastes the focused worktree's PR's AI review comments into its own pane; `P` on a sub pastes them into its parent issue's worktree's pane (the session that drives a sub-issue worktree, see families), and `P` on a parent pastes every sub's PR comments there as one prompt (lookups in parallel; subs without a PR skipped, a failed lookup reported without blocking the rest). Both refuse unless the destination pane has an agent (`AgentPresent`): the paste ends with Enter, and in a shell Copilot's backticked titles would run as commands. The comments come from `internal/review/ai-review-comments.sh`, embedded with `go:embed` and run with `bash -c` (not on stdin, which the gh calls inside would inherit) in the PR's worktree, so gh resolves the repository from that checkout — never hardcode `owner/repo`, a submodule's PR lives in another repository. It lists only review threads (GraphQL `reviewThreads`) that a bot opened, that are unresolved, and that no non-bot has replied to; review ids, when passed, narrow that to threads those reviews opened. Copilot's inline comments carry no title, so the script takes it from the link text in Copilot's review summary. The text goes in as one bracketed paste (`tmux.PasteText`), because `send-keys` would turn each newline into Enter
- Pruning merged local branches (`gh poi`, which `worktree.sh` runs before listing) is deliberately **not** part of arborist — asked and declined 2026-09-04. The create picker instead hides branches that already have a worktree and sorts by commit recency, which buries stale ones without deleting anything
- Dev ports are assigned when arborist opens a worktree's window (exported as `ARBORIST_PORT`), shown on the tile, and released when arborist tears the worktree down — after its containers are removed, so the port is genuinely free. Entries for worktrees removed outside arborist are left alone: it cannot know whether something still holds their ports (`worktree-port.sh --cleanup` is for that)
- On startup arborist updates itself in the background (`internal/selfupdate`, fired from `Init`): it resolves its own executable through the PATH symlink back to the checkout, fetches, and if the branch is behind its upstream runs `git pull --ff-only` and `make go-build`, then says "restart to use it" in the status line. A binary outside a checkout, a branch with no upstream, or a failed fetch (offline) is skipped silently; a diverged branch or failed build is reported. Rebuilding under the running process is safe because `go build` replaces the file rather than writing into it
- Cursor position and view persist across sessions via `.git/arborist-state` (`internal/tui/state.go`): the focused worktree path on line 1 (the whole file in older versions, still readable), then `scope=`/`family=`/`active=` lines for `s`, `m` and `f`, stored by name. Written on every quit path (they all funnel into the `q` case), read in `NewModel`, so arborist starts in the view it was left in. The expanded tile is deliberately not restored
- Navigation is horizontal (h/l or left/right arrows) across tiles, not vertical
- There is no footer key help: the title line carries a bright `? keybindings` badge right after the title (`renderTitle` in `internal/tui/keys.go`; the expanded view puts it above the tile), and `?` opens the overlay built from `keySections`, the one list of keys — a new key belongs there. `g` opens a second overlay with the focused worktree's colored `git status` (`internal/tui/overlay.go`). Both overlays swallow every key except their close keys (`?` or `g`, `esc`, `q`), `j`/`k` to scroll when too tall, and `ctrl+c` (quit), and share `renderScrollBox`, so neither can run off the screen. `footerH()` (scroll indicator + wrapped status message) feeds `computeLayout`, so tiles never run off the screen
- The Makefile contains many targets from a parent project — only `go-build`, `dashboard`, and `tui` targets are relevant to this Go codebase

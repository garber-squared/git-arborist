package tui

import (
	"fmt"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/garber-squared/git-arborist/internal/activity"
	"github.com/garber-squared/git-arborist/internal/agent"
	"github.com/garber-squared/git-arborist/internal/gitstatus"
	"github.com/garber-squared/git-arborist/internal/port"
	"github.com/garber-squared/git-arborist/internal/watcher"
	"github.com/garber-squared/git-arborist/internal/worktree"
)

// Tiles follow worktrees one way only. One that is added anywhere gets a tile
// by itself; one that is deleted keeps its tile, veiled in grey, until the
// user clears it with r. So nothing ever vanishes from the grid unasked.

// worktreesListedMsg carries the current worktrees after the watcher saw the
// list change.
type worktreesListedMsg struct {
	worktrees []worktree.Worktree
	err       error
	attempt   int
}

const (
	// initRetry is how often a worktree that git is still checking out is
	// looked at again, and initAttempts how many times: an interrupted
	// `git worktree add` can leave one initializing for good.
	initRetry    = 2 * time.Second
	initAttempts = 150
)

func listWorktreesCmd(repoRoot string, attempt int) tea.Cmd {
	return func() tea.Msg {
		wts, err := worktree.ListAll(repoRoot)
		return worktreesListedMsg{worktrees: wts, err: err, attempt: attempt}
	}
}

// applyWorktrees adds a tile for every worktree that has none and veils those
// of deleted ones. Being unprompted, it does less than a refresh: it opens no
// tmux window (whatever added the worktree may be about to; n opens one), and
// it never tears a worktree down, even when its branch's PR is merged.
func (m *Model) applyWorktrees(msg worktreesListedMsg) tea.Cmd {
	m.markGone()
	if msg.err != nil {
		return nil // r reports it
	}

	var cmds []tea.Cmd
	var added []Row
	initializing := false
	for _, wt := range msg.worktrees {
		// Gone: deleted since it was listed, or a stale entry not yet pruned.
		if wt.IsMain || worktree.Gone(wt.Path) {
			continue
		}
		if row, ok := m.rowByPath(wt.Path); ok && !row.Gone {
			continue
		}
		if wt.Initializing {
			initializing = true
			continue
		}
		delete(m.gone, wt.Path) // recreated at the same path
		m.register.RecordOpen(wt.Path, wt.Branch)
		if !m.inScope(wt) {
			continue
		}
		m.allRows = slices.DeleteFunc(m.allRows, func(r Row) bool { return r.Worktree.Path == wt.Path })
		row := loadRow(wt, Row{}, port.Load(wt.RepoRoot).Port(wt.Path))
		m.allRows = append(m.allRows, row)
		added = append(added, row)
		// Creating it wrote its files, so the active-only filter shows it.
		m.activity.Record(wt.Path, activity.KindFile, time.Now())
		if m.watcher != nil {
			m.watcher.Watch(watcher.Target{Path: wt.Path, Branch: wt.Branch})
		}
		fetch := fetchPRCmd(wt)
		cmds = append(cmds, func() tea.Msg {
			msg, _ := fetch().(prFetchedMsg)
			msg.keep = true
			return msg
		})
	}
	if len(added) > 0 {
		_ = m.register.Save()
		m.refreshPaneTargets()
		m.applyFilter()
		m.announce("Added " + rowNames(added))
	}
	if initializing && msg.attempt < initAttempts {
		next := listWorktreesCmd(m.repoRoot, msg.attempt+1)
		cmds = append(cmds, tea.Tick(initRetry, func(time.Time) tea.Msg { return next() }))
	}
	return tea.Batch(cmds...)
}

// markGone veils the tiles of worktrees whose directory has been deleted. It
// costs one lstat per tile, so the agent tick can run it.
func (m *Model) markGone() {
	changed := false
	for i := range m.allRows {
		row := &m.allRows[i]
		if !row.Gone && worktree.Gone(row.Worktree.Path) {
			row.Gone = true
			m.gone[row.Worktree.Path] = *row
			changed = true
		}
	}
	if changed {
		m.applyFilter()
	}
}

// goneRows returns the veiled tiles a refresh carries over: those of every
// worktree that had a tile and is not in listed any more. Without keep they
// are forgotten instead.
func (m *Model) goneRows(listed map[string]bool, keep bool) []Row {
	if !keep {
		m.gone = make(map[string]Row)
		return nil
	}
	for _, row := range m.allRows {
		row.Gone = true
		m.gone[row.Worktree.Path] = row
	}
	var out []Row
	for path, row := range m.gone {
		if listed[path] {
			delete(m.gone, path)
		} else if m.inScope(row.Worktree) {
			out = append(out, row)
		}
	}
	return out
}

// loadRow gathers a worktree's fast, local data. The network-bound parts are
// carried over from its previous row until their lookups return.
func loadRow(wt worktree.Worktree, prev Row, devPort int) Row {
	if prev.Gone {
		prev = Row{} // a new worktree at an old path
	}
	issue, override := localIssue(wt, prev.Issue)
	parent := branchParent(wt)
	if parent == 0 {
		parent = prev.ParentIssue
	}
	return Row{
		Worktree:      wt,
		GitStatus:     gitstatus.Get(wt.Path),
		AgentState:    agent.ReadState(wt.Path),
		PR:            prev.PR,
		Issue:         issue,
		IssueOverride: override,
		ParentIssue:   parent,
		Copilot:       prev.Copilot,
		Port:          devPort,
		PRChecked:     prev.PRChecked,
		Brief:         prev.Brief,
		BriefErr:      prev.BriefErr,
		// A locked worktree stays listed after its directory is deleted.
		Gone: worktree.Gone(wt.Path),
	}
}

// inScope reports whether the current scope (s) shows a worktree.
func (m *Model) inScope(wt worktree.Worktree) bool {
	switch m.scope {
	case ScopeRoot:
		return wt.Repo == ""
	case ScopeSubmodules:
		return wt.Repo != ""
	default:
		return true
	}
}

// blockedByGone refuses the keys that need the focused tile's worktree to
// exist. Its tmux pane may well still be there, so the pane keys work.
func (m *Model) blockedByGone(key string) bool {
	if m.cursorIdx >= len(m.rows) || !m.rows[m.cursorIdx].Gone {
		return false
	}
	if !slices.Contains([]string{"n", "d", "g", "o", "I", "R", "P"}, key) {
		return false
	}
	m.message = goneMessage(m.rows[m.cursorIdx])
	return true
}

func goneMessage(row Row) string {
	return fmt.Sprintf("Worktree '%s' has been deleted; press r to clear its tile", rowNames([]Row{row}))
}

// announce sets the status line for something that happened by itself, unless
// it is showing a question the user has yet to answer.
func (m *Model) announce(text string) {
	if !m.confirming && !m.forceConfirming {
		m.message = text
	}
}

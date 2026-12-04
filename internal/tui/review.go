package tui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/garber-squared/git-arborist/internal/review"
	"github.com/garber-squared/git-arborist/internal/tmux"
)

// reviewSentMsg reports how sending a PR's AI review comments to a pane went.
type reviewSentMsg struct {
	pr     int
	branch string // the PR's branch
	dest   string // branch of the worktree whose pane received them
	empty  bool   // no unresolved, unanswered AI review comments
	err    error
}

// sendReviewComments gathers the AI review comments on the focused worktree's
// PR and pastes them into a pane as one prompt: the worktree's own pane, or,
// with toParent, the pane of its parent issue's worktree — the session that
// makes the changes in a sub-issue's worktree (see family.go).
func (m *Model) sendReviewComments(toParent bool) tea.Cmd {
	if m.cursorIdx >= len(m.rows) {
		return nil
	}
	row := m.rows[m.cursorIdx]
	if row.PR == nil {
		m.message = "No PR for this branch"
		return nil
	}

	dest := row
	if toParent {
		f := m.family[row.Worktree.Path]
		switch {
		case f.Role != roleSub:
			m.message = fmt.Sprintf("'%s' is not a sub-issue worktree; R sends to its own pane", row.Worktree.Branch)
			return nil
		case f.ParentPath == "":
			m.message = fmt.Sprintf("Parent issue #%d has no worktree here", f.Issue)
			return nil
		}
		parent, ok := m.rowByPath(f.ParentPath)
		if !ok {
			m.message = fmt.Sprintf("Parent issue #%d has no worktree here", f.Issue)
			return nil
		}
		dest = parent
	}
	if dest.PaneTarget == "" {
		m.message = fmt.Sprintf("No tmux pane found for '%s'", dest.Worktree.Branch)
		return nil
	}

	m.message = fmt.Sprintf("Fetching AI review comments on #%d…", row.PR.Number)
	wtPath, prNum, target := row.Worktree.Path, row.PR.Number, dest.PaneTarget
	msg := reviewSentMsg{pr: prNum, branch: row.Worktree.Branch, dest: dest.Worktree.Branch}
	return func() tea.Msg {
		text, err := review.Comments(wtPath, prNum)
		switch {
		case err != nil:
			msg.err = err
		case text == "":
			msg.empty = true
		default:
			msg.err = tmux.PasteText(target, text)
		}
		return msg
	}
}

// applyReviewSent reports the outcome in the status line.
func (m *Model) applyReviewSent(msg reviewSentMsg) tea.Cmd {
	switch {
	case msg.err != nil:
		m.message = fmt.Sprintf("AI review comments on #%d: %v", msg.pr, msg.err)
	case msg.empty:
		m.message = fmt.Sprintf("No unresolved, unanswered AI review comments on #%d", msg.pr)
	case msg.dest != msg.branch:
		m.message = fmt.Sprintf("Sent AI review comments on #%d to parent '%s'", msg.pr, msg.dest)
		return paneRefreshCmd()
	default:
		m.message = fmt.Sprintf("Sent AI review comments on #%d to '%s'", msg.pr, msg.dest)
		return paneRefreshCmd()
	}
	return nil
}

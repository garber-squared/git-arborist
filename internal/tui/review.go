package tui

import (
	"fmt"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/garber-squared/git-arborist/internal/review"
	"github.com/garber-squared/git-arborist/internal/tmux"
)

// reviewJob is one PR whose AI review comments are to be gathered, read in
// the worktree of its branch so gh resolves the right repository.
type reviewJob struct {
	path string
	pr   int
}

// reviewSentMsg reports how sending AI review comments to a pane went.
type reviewSentMsg struct {
	prs    []int
	dest   string   // branch of the worktree whose pane received them
	sent   bool     // something was pasted (or tried to be: see err)
	failed []string // "#<pr>: <error>" for each PR whose lookup failed
	err    error    // the paste itself failed
	// auto is the worktree whose Copilot monitor sent this (W), "" for R/P.
	auto string
}

// sendReviewComments gathers AI review comments and pastes them into an
// agent's pane as one prompt. R (toParent false) sends the focused worktree's
// PR to its own pane. P on a sub-issue worktree sends its PR to the pane of
// its parent issue's worktree, the session that drives it (see family.go);
// P on a parent worktree sends every sub's PR there at once.
//
// The paste ends with Enter, so it only goes to a pane with an agent in it: a
// shell would run the text, and Copilot's titles carry backticks.
func (m *Model) sendReviewComments(toParent bool) tea.Cmd {
	if m.cursorIdx >= len(m.rows) {
		return nil
	}
	return m.sendReviewCommentsFor(m.rows[m.cursorIdx], toParent)
}

// sendReviewCommentsFor is R (toParent false) or P for any tile, not only the
// focused one: the Copilot monitor's auto-send (W) runs it from a poll.
func (m *Model) sendReviewCommentsFor(row Row, toParent bool) tea.Cmd {
	f := m.family[row.Worktree.Path]

	dest := row
	var jobs []reviewJob
	switch {
	case toParent && f.Role == roleParent:
		var missing int
		for _, sub := range m.allRows {
			if m.family[sub.Worktree.Path].ParentPath != row.Worktree.Path {
				continue
			}
			if sub.PR == nil || sub.Gone {
				missing++
				continue
			}
			jobs = append(jobs, reviewJob{sub.Worktree.Path, sub.PR.Number})
		}
		if len(jobs) == 0 {
			m.message = fmt.Sprintf("None of the %d sub-issue worktrees of '%s' has a PR", missing, row.Worktree.Branch)
			return nil
		}

	case toParent && f.Role == roleSub:
		if row.PR == nil {
			m.message = "No PR for this branch"
			return nil
		}
		parent, ok := m.rowByPath(f.ParentPath)
		if f.ParentPath == "" || !ok {
			m.message = fmt.Sprintf("Parent issue #%d has no worktree here", f.Issue)
			return nil
		}
		dest = parent
		jobs = []reviewJob{{row.Worktree.Path, row.PR.Number}}

	case toParent:
		m.message = fmt.Sprintf("'%s' is neither a parent nor a sub-issue worktree; R sends to its own pane", row.Worktree.Branch)
		return nil

	default:
		if row.PR == nil {
			m.message = "No PR for this branch"
			return nil
		}
		jobs = []reviewJob{{row.Worktree.Path, row.PR.Number}}
	}

	switch {
	case dest.PaneTarget == "":
		m.message = fmt.Sprintf("No tmux pane found for '%s'", dest.Worktree.Branch)
		return nil
	case !dest.AgentPresent:
		m.message = fmt.Sprintf("No agent running in the pane of '%s'; not pasting into a shell", dest.Worktree.Branch)
		return nil
	}

	prs := make([]int, len(jobs))
	for i, j := range jobs {
		prs[i] = j.pr
	}
	m.message = fmt.Sprintf("Fetching AI review comments on %s…", prList(prs))
	target := dest.PaneTarget
	msg := reviewSentMsg{prs: prs, dest: dest.Worktree.Branch}
	return func() tea.Msg {
		texts := make([]string, len(jobs))
		errs := make([]error, len(jobs))
		var wg sync.WaitGroup
		for i, j := range jobs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				texts[i], errs[i] = review.Comments(j.path, j.pr)
			}()
		}
		wg.Wait()

		var parts []string
		for i, j := range jobs {
			if errs[i] != nil {
				msg.failed = append(msg.failed, fmt.Sprintf("#%d: %v", j.pr, errs[i]))
			} else if texts[i] != "" {
				parts = append(parts, texts[i])
			}
		}
		if len(parts) == 0 {
			return msg
		}
		msg.sent = true
		msg.err = tmux.PasteText(target, strings.Join(parts, "\n\n"))
		return msg
	}
}

// prList renders PR numbers as "#1, #2".
func prList(prs []int) string {
	s := make([]string, len(prs))
	for i, n := range prs {
		s[i] = fmt.Sprintf("#%d", n)
	}
	return strings.Join(s, ", ")
}

// applyReviewSent reports the outcome in the status line. An auto-send that
// pasted nothing forgets what it sent, so the next poll tries again.
func (m *Model) applyReviewSent(msg reviewSentMsg) tea.Cmd {
	if msg.auto != "" && (msg.err != nil || !msg.sent) {
		delete(m.copilotSent, msg.auto)
	}
	failed := ""
	if len(msg.failed) > 0 {
		failed = " · failed " + strings.Join(msg.failed, "; ")
	}
	switch {
	case msg.err != nil:
		m.message = fmt.Sprintf("Pasting AI review comments into '%s' failed: %v", msg.dest, msg.err)
	case msg.sent:
		m.message = fmt.Sprintf("Sent AI review comments on %s to '%s'%s", prList(msg.prs), msg.dest, failed)
		return paneRefreshCmd()
	case len(msg.failed) == len(msg.prs):
		m.message = "AI review comments" + failed
	default:
		m.message = fmt.Sprintf("No unresolved, unanswered AI review comments on %s%s", prList(msg.prs), failed)
	}
	return nil
}

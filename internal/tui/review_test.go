package tui

import (
	"strings"
	"testing"

	"github.com/garber-squared/git-arborist/internal/pr"
)

// TestSendReviewCommentsRouting checks which pane R and P pick, and that each
// refusal is explained instead of sending anywhere. The fetch itself is not
// run: it would go to GitHub.
func TestSendReviewCommentsRouting(t *testing.T) {
	withPR := func(r Row, pane string) Row {
		r.PR = &pr.PullRequest{Number: 42}
		r.PaneTarget = pane
		return r
	}
	parent := withPR(famRow("/r", "/r/wt/2611", "2611-parent", 0), "s:1.0")
	sub := withPR(famRow("/r", "/r/wt/2613", "2613-sub", 2611), "")
	orphan := withPR(famRow("/r", "/r/wt/2700", "2700-orphan", 2699), "s:3.0")
	alone := withPR(famRow("/r", "/r/wt/2439", "2439-alone", 0), "s:4.0")
	noPR := famRow("/r", "/r/wt/2500", "2500-nopr", 0)
	noPR.PaneTarget = "s:5.0"

	m := NewModel("/r", "")
	m.allRows = []Row{parent, sub, orphan, alone, noPR}
	m.rows = m.allRows
	m.family = buildFamilies(m.allRows)

	for _, tc := range []struct {
		name     string
		idx      int
		toParent bool
		sends    bool
		msg      string
	}{
		{"own pane", 3, false, true, "Fetching"},
		{"sub has no pane of its own", 1, false, false, "No tmux pane found for '2613-sub'"},
		{"sub to its parent's pane", 1, true, true, "Fetching"},
		{"P on a worktree with no parent", 3, true, false, "not a sub-issue worktree"},
		{"P when the parent has no worktree", 2, true, false, "#2699 has no worktree here"},
		{"no PR", 4, false, false, "No PR for this branch"},
	} {
		m.cursorIdx, m.message = tc.idx, ""
		cmd := m.sendReviewComments(tc.toParent)
		if (cmd != nil) != tc.sends {
			t.Errorf("%s: sends = %v, want %v", tc.name, cmd != nil, tc.sends)
		}
		if !strings.Contains(m.message, tc.msg) {
			t.Errorf("%s: message %q, want it to contain %q", tc.name, m.message, tc.msg)
		}
	}
}

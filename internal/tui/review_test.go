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
	tile := func(r Row, prNum int, pane string, agent bool) Row {
		if prNum != 0 {
			r.PR = &pr.PullRequest{Number: prNum}
		}
		r.PaneTarget, r.AgentPresent = pane, agent
		return r
	}
	rows := []Row{
		0: tile(famRow("/r", "/r/wt/2611", "2611-parent", 0), 40, "s:1.0", true),
		1: tile(famRow("/r", "/r/wt/2613", "2613-sub", 2611), 41, "s:2.0", false), // a shell
		2: tile(famRow("/r", "/r/wt/2614", "2614-sub", 2611), 0, "", false),       // no PR
		3: tile(famRow("/r", "/r/wt/2700", "2700-orphan", 2699), 42, "s:3.0", true),
		4: tile(famRow("/r", "/r/wt/2439", "2439-alone", 0), 43, "s:4.0", true),
		5: tile(famRow("/r", "/r/wt/2500", "2500-nopr", 0), 0, "s:5.0", true),
		6: tile(famRow("/r", "/r/wt/2800", "2800-idle-parent", 0), 44, "s:6.0", false),
		7: tile(famRow("/r", "/r/wt/2801", "2801-sub", 2800), 45, "", false),
		8: tile(famRow("/r", "/r/wt/2900", "2900-parent", 0), 46, "s:7.0", true),
		9: tile(famRow("/r", "/r/wt/2901", "2901-sub", 2900), 0, "", false),
	}

	m := NewModel("/r", "")
	m.allRows = rows
	m.rows = rows
	m.family = buildFamilies(rows)

	for _, tc := range []struct {
		name     string
		idx      int
		toParent bool
		sends    bool
		msg      string
	}{
		{"own pane", 4, false, true, "Fetching AI review comments on #43"},
		{"own pane is a shell", 1, false, false, "No agent running in the pane of '2613-sub'"},
		{"sub to its parent's agent", 1, true, true, "Fetching AI review comments on #41"},
		{"sub without a PR", 2, true, false, "No PR for this branch"},
		{"parent's subs that have PRs", 0, true, true, "Fetching AI review comments on #41…"},
		{"parent with no agent", 7, true, false, "No agent running in the pane of '2800-idle-parent'"},
		{"parent's subs have no PR", 8, true, false, "None of the 1 sub-issue worktrees"},
		{"P on a stand-alone worktree", 4, true, false, "neither a parent nor a sub-issue"},
		{"P when the parent has no worktree", 3, true, false, "#2699 has no worktree here"},
		{"no PR", 5, false, false, "No PR for this branch"},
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

// TestApplyReviewSent checks the status line for each outcome.
func TestApplyReviewSent(t *testing.T) {
	m := NewModel("/r", "")
	for _, tc := range []struct {
		msg  reviewSentMsg
		want string
	}{
		{reviewSentMsg{prs: []int{1, 2}, dest: "p", sent: true}, "Sent AI review comments on #1, #2 to 'p'"},
		{reviewSentMsg{prs: []int{1, 2}, dest: "p", sent: true, failed: []string{"#2: offline"}}, "to 'p' · failed #2: offline"},
		{reviewSentMsg{prs: []int{1}}, "No unresolved, unanswered AI review comments on #1"},
		{reviewSentMsg{prs: []int{1}, failed: []string{"#1: offline"}}, "AI review comments · failed #1: offline"},
	} {
		m.applyReviewSent(tc.msg)
		if !strings.Contains(m.message, tc.want) {
			t.Errorf("%+v: message %q, want %q", tc.msg, m.message, tc.want)
		}
	}
}

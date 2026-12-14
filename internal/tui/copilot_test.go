package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/garber-squared/git-arborist/internal/pr"
	"github.com/garber-squared/git-arborist/internal/review"
	"github.com/garber-squared/git-arborist/internal/worktree"
)

func copilotModel() Model {
	rows := []Row{
		famRow("/r", "/r/wt/10", "10-open", 0),
		famRow("/r", "/r/wt/11", "11-closed", 0),
		famRow("/r", "/r/wt/12", "12-nopr", 0),
	}
	rows[0].PR = &pr.PullRequest{Number: 100, State: "OPEN"}
	rows[1].PR = &pr.PullRequest{Number: 101, State: "CLOSED"}
	m := NewModel("/r", "")
	m.allRows = rows
	m.applyFilter()
	return m
}

func watchingModel() Model {
	m := copilotModel()
	m.copilotWatch["/r/wt/10"] = true
	m.copilotWatch["/r/wt/11"] = true
	return m
}

// Only open PRs are polled: a closed or missing PR has no review to wait for.
func TestPollAllCopilotOnlyOpenPRs(t *testing.T) {
	m := watchingModel()
	if m.pollAllCopilot() == nil {
		t.Fatal("open PR not polled")
	}
	m.allRows[0].PR.State = "MERGED"
	if m.pollAllCopilot() != nil {
		t.Fatal("polled with no open PR")
	}
}

// pending -> done is announced; a failed poll keeps the last known status; a
// poll for a PR the tile no longer has is dropped.
func TestApplyCopilot(t *testing.T) {
	m := watchingModel()
	m.applyCopilot(copilotPolledMsg{path: "/r/wt/10", pr: 100, status: review.CopilotStatus{State: review.CopilotPending}})
	if m.message != "" {
		t.Fatalf("first poll announced: %q", m.message)
	}
	m.applyCopilot(copilotPolledMsg{path: "/r/wt/10", pr: 100, err: errors.New("offline")})
	if got := m.allRows[0].Copilot; got == nil || got.State != review.CopilotPending {
		t.Fatalf("failed poll lost status: %+v", got)
	}
	m.applyCopilot(copilotPolledMsg{path: "/r/wt/10", pr: 100, status: review.CopilotStatus{State: review.CopilotDone, Unanswered: 3}})
	if !strings.Contains(m.message, "Copilot finished reviewing #100") || !strings.Contains(m.message, "3 unanswered") {
		t.Fatalf("completion not announced: %q", m.message)
	}
	m.message = ""
	m.applyCopilot(copilotPolledMsg{path: "/r/wt/10", pr: 100, status: review.CopilotStatus{State: review.CopilotDone, Unanswered: 2}})
	if m.message != "" {
		t.Fatalf("done -> done announced: %q", m.message)
	}
	m.applyCopilot(copilotPolledMsg{path: "/r/wt/10", pr: 100, status: review.CopilotStatus{State: review.CopilotDone, Unanswered: 1, Resolved: 2}})
	if m.message != "Resolved 2 dealt-with Copilot threads on #100" {
		t.Fatalf("resolution not announced: %q", m.message)
	}
	m.applyCopilot(copilotPolledMsg{path: "/r/wt/10", pr: 999, status: review.CopilotStatus{State: review.CopilotPending}})
	if m.allRows[0].Copilot.State != review.CopilotDone {
		t.Fatal("poll for another PR applied")
	}
}

func TestCopilotBadge(t *testing.T) {
	m := watchingModel()
	open := &pr.PullRequest{Number: 1, State: "OPEN"}
	watched := worktree.Worktree{Path: "/r/wt/10"}
	for _, tc := range []struct {
		wt   worktree.Worktree
		pr   *pr.PullRequest
		st   *review.CopilotStatus
		want string
	}{
		{worktree.Worktree{Path: "/r/wt/12"}, open, &review.CopilotStatus{State: review.CopilotDone}, ""},
		{watched, nil, nil, "copilot"},
		{watched, open, nil, "copilot"},
		{watched, open, &review.CopilotStatus{State: review.CopilotNone}, "copilot–"},
		{watched, open, &review.CopilotStatus{State: review.CopilotPending}, "copilot…"},
		{watched, open, &review.CopilotStatus{State: review.CopilotDone}, "copilot✓"},
		{watched, open, &review.CopilotStatus{State: review.CopilotStale, Unanswered: 1}, "copilot✓ old"},
		{watched, &pr.PullRequest{Number: 1, State: "CLOSED"}, &review.CopilotStatus{State: review.CopilotDone}, "copilot"},
	} {
		got := ansi.Strip(m.copilotBadge(Row{Worktree: tc.wt, PR: tc.pr, Copilot: tc.st}))
		if got != tc.want {
			t.Errorf("copilotBadge(%s, %+v) = %q, want %q", tc.wt.Path, tc.st, got, tc.want)
		}
	}
}

// w toggles the focused tile only, or every marked tile; an unwatched tile
// is not polled and its late results are dropped.
func TestToggleCopilotWatch(t *testing.T) {
	m := copilotModel()
	if len(m.copilotWatch) != 0 || m.pollAllCopilot() != nil {
		t.Fatal("monitoring on by default")
	}
	m.applyCopilot(copilotPolledMsg{path: "/r/wt/10", pr: 100, status: review.CopilotStatus{State: review.CopilotDone}})
	if m.allRows[0].Copilot != nil {
		t.Fatal("poll applied while unwatched")
	}

	// Focus the tile with no open PR: watched, but nothing to poll yet.
	m.cursorIdx = 1
	if m.toggleCopilotWatch(false) != nil || !m.copilotWatch["/r/wt/11"] || m.copilotWatch["/r/wt/10"] {
		t.Fatalf("w on the focused tile watched %v", m.copilotWatch)
	}
	if !strings.Contains(m.message, "no open PR yet") {
		t.Fatalf("message = %q", m.message)
	}

	// Focus the open PR: polled at once.
	m.cursorIdx = 0
	if m.toggleCopilotWatch(false) == nil || !m.copilotWatch["/r/wt/10"] {
		t.Fatal("turning on did not poll")
	}
	m.applyCopilot(copilotPolledMsg{path: "/r/wt/10", pr: 100, status: review.CopilotStatus{State: review.CopilotDone, Unanswered: 2}})
	if m.allRows[0].Copilot == nil {
		t.Fatal("poll not applied while watched")
	}
	if m.toggleCopilotWatch(false) != nil || m.copilotWatch["/r/wt/10"] || m.allRows[0].Copilot != nil {
		t.Fatal("turning off kept polling or badges")
	}
	if !m.copilotWatch["/r/wt/11"] {
		t.Fatal("turning one tile off touched another")
	}

	// Marked tiles that disagree are all turned on, then all off.
	m.selected = map[string]bool{"/r/wt/10": true, "/r/wt/11": true}
	m.toggleCopilotWatch(false)
	if !m.copilotWatch["/r/wt/10"] || !m.copilotWatch["/r/wt/11"] || m.copilotWatch["/r/wt/12"] {
		t.Fatalf("marked on: %v", m.copilotWatch)
	}
	m.toggleCopilotWatch(false)
	if len(m.copilotWatch) != 0 {
		t.Fatalf("marked off: %v", m.copilotWatch)
	}
}

func TestCopilotTodo(t *testing.T) {
	m := watchingModel()
	open := &pr.PullRequest{Number: 1, State: "OPEN"}
	for _, tc := range []struct {
		pr   *pr.PullRequest
		st   *review.CopilotStatus
		want string
	}{
		{open, nil, ""},
		{open, &review.CopilotStatus{State: review.CopilotDone}, ""},
		{open, &review.CopilotStatus{State: review.CopilotDone, Unanswered: 2}, " ✉2 "},
		{open, &review.CopilotStatus{State: review.CopilotPending, Unanswered: 1}, " ✉1 "},
		{&pr.PullRequest{Number: 1, State: "CLOSED"}, &review.CopilotStatus{State: review.CopilotDone, Unanswered: 2}, ""},
	} {
		if got := ansi.Strip(m.copilotTodo(Row{Worktree: worktree.Worktree{Path: "/r/wt/10"}, PR: tc.pr, Copilot: tc.st})); got != tc.want {
			t.Errorf("copilotTodo(%+v) = %q, want %q", tc.st, got, tc.want)
		}
	}
}

// The marker survives on a narrow tile with a long branch and git status.
func TestTileShowsCopilotTodo(t *testing.T) {
	m := watchingModel()
	row := m.allRows[0]
	row.Worktree.Branch = strings.Repeat("very-long-branch-name-", 6)
	row.Copilot = &review.CopilotStatus{State: review.CopilotDone, Unanswered: 2}
	tile := ansi.Strip(m.renderTileAt(row, 40, 12, borderUnselected, false, time.Now()))
	lines := strings.Split(tile, "\n")
	if !strings.Contains(lines[1], "✉2") {
		t.Fatalf("header lacks marker: %q", lines[1])
	}
	if !strings.Contains(lines[2], "copilot✓") {
		t.Fatalf("info line lacks state: %q", lines[2])
	}
}

// autoModel is a family as in the dashboard: parent 2898 with an agent, its
// sub 2899 with a PR and no agent, a stand-alone 2912, and a sub 2700 whose
// parent has no tile.
func autoModel() Model {
	tile := func(r Row, prNum int, pane string, agent bool) Row {
		if prNum != 0 {
			r.PR = &pr.PullRequest{Number: prNum, State: "OPEN"}
		}
		r.PaneTarget, r.AgentPresent = pane, agent
		return r
	}
	rows := []Row{
		tile(famRow("/r", "/r/wt/2898", "2898-parent", 0), 0, "s:1.0", true),
		tile(famRow("/r", "/r/wt/2899", "2899-r1", 2898), 2928, "s:2.0", false),
		tile(famRow("/r", "/r/wt/2912", "2912-alone", 0), 2926, "s:3.0", true),
		tile(famRow("/r", "/r/wt/2700", "2700-orphan", 2699), 2701, "s:4.0", true),
	}
	m := NewModel("/r", "")
	m.allRows = rows
	m.applyFilter()
	m.family = buildFamilies(rows)
	return m
}

func poll(path string, pr int, threads ...string) copilotPolledMsg {
	return copilotPolledMsg{path: path, pr: pr, status: review.CopilotStatus{
		State: review.CopilotDone, Unanswered: len(threads), Threads: threads}}
}

func focus(m *Model, path string) {
	for i, r := range m.rows {
		if r.Worktree.Path == path {
			m.cursorIdx = i
		}
	}
}

// W picks R or P from the tile's family role, sends once per new thread, and
// leaves w-only tiles alone.
func TestAutoSendCopilot(t *testing.T) {
	m := autoModel()

	// w only: comments are shown, never sent.
	focus(&m, "/r/wt/2912")
	m.toggleCopilotWatch(false)
	if cmd := m.applyCopilot(poll("/r/wt/2912", 2926, "A")); cmd != nil {
		t.Fatal("w-only tile sent comments")
	}

	// W on the same tile upgrades it to auto-send.
	m.toggleCopilotWatch(true)
	if !m.copilotAuto["/r/wt/2912"] || !strings.Contains(m.message, "agent of '2912-alone'") {
		t.Fatalf("W: auto=%v message=%q", m.copilotAuto, m.message)
	}
	if m.applyCopilot(poll("/r/wt/2912", 2926, "A")) == nil {
		t.Fatal("stand-alone tile did not send")
	}
	if m.applyCopilot(poll("/r/wt/2912", 2926, "A")) != nil {
		t.Fatal("same thread sent twice")
	}
	if m.applyCopilot(poll("/r/wt/2912", 2926, "A", "B")) == nil {
		t.Fatal("new thread not sent")
	}
	if m.applyCopilot(poll("/r/wt/2912", 2926)) != nil {
		t.Fatal("sent with nothing open")
	}

	// A sub with a parent tile sends to the parent (P): its own pane has no
	// agent, so R would have refused.
	focus(&m, "/r/wt/2899")
	m.toggleCopilotWatch(true)
	if !m.sendsToParent(m.allRows[1]) || !strings.Contains(m.message, "agent of '2898-parent'") {
		t.Fatalf("sub not routed to parent: %q", m.message)
	}
	if m.applyCopilot(poll("/r/wt/2899", 2928, "C")) == nil {
		t.Fatalf("sub did not send to parent: %q", m.message)
	}

	// A sub whose parent has no tile is independent: R to its own pane.
	focus(&m, "/r/wt/2700")
	m.toggleCopilotWatch(true)
	if m.sendsToParent(m.allRows[3]) {
		t.Fatal("orphan sub routed to a parent")
	}
	if m.applyCopilot(poll("/r/wt/2700", 2701, "D")) == nil {
		t.Fatal("orphan sub did not send")
	}

	// W again turns monitoring off altogether.
	m.toggleCopilotWatch(true)
	if m.copilotWatch["/r/wt/2700"] || m.copilotAuto["/r/wt/2700"] || m.copilotSent["/r/wt/2700"] != nil {
		t.Fatal("W off left state behind")
	}
}

// A refused or empty send is retried at the next poll.
func TestAutoSendRetries(t *testing.T) {
	m := autoModel()
	m.allRows[2].AgentPresent = false
	m.applyFilter()
	focus(&m, "/r/wt/2912")
	m.toggleCopilotWatch(true)
	if m.applyCopilot(poll("/r/wt/2912", 2926, "A")) != nil {
		t.Fatal("pasted into a pane with no agent")
	}
	if !strings.Contains(m.message, "No agent running") || m.copilotSent["/r/wt/2912"]["A"] {
		t.Fatalf("refusal: message=%q sent=%v", m.message, m.copilotSent)
	}

	m.allRows[2].AgentPresent = true
	m.applyFilter()
	if m.applyCopilot(poll("/r/wt/2912", 2926, "A")) == nil || !m.copilotSent["/r/wt/2912"]["A"] {
		t.Fatal("not retried once an agent is there")
	}
	// The lookup found nothing to paste: forget, so the next poll retries.
	m.applyReviewSent(reviewSentMsg{prs: []int{2926}, dest: "2912-alone", auto: "/r/wt/2912"})
	if m.copilotSent["/r/wt/2912"] != nil {
		t.Fatal("empty send remembered")
	}
}

// w and W save at once, so the watch list survives an arborist that never
// reaches q, and a new session picks it up and polls the open PR.
func TestCopilotWatchSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	wtA, wtB := filepath.Join(root, "worktrees", "a"), filepath.Join(root, "worktrees", "b")
	for _, d := range []string{filepath.Join(root, ".git"), wtA, wtB} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	rows := func() []Row {
		return []Row{
			{Worktree: worktree.Worktree{Path: wtA, Branch: "a"}, PR: &pr.PullRequest{Number: 1, State: "OPEN"}},
			{Worktree: worktree.Worktree{Path: wtB, Branch: "b"}, PR: &pr.PullRequest{Number: 2, State: "OPEN"}},
		}
	}

	m := NewModel(root, "")
	m.allRows = rows()
	m.applyFilter()
	m.cursorIdx = 0
	m.toggleCopilotWatch(false)
	m.cursorIdx = 1
	m.toggleCopilotWatch(true)
	// No q: the session just ends.

	next := NewModel(root, "")
	if !next.copilotWatch[wtA] || !next.copilotWatch[wtB] || next.copilotAuto[wtA] || !next.copilotAuto[wtB] {
		t.Fatalf("restored watch=%v auto=%v", next.copilotWatch, next.copilotAuto)
	}
	next.allRows = rows()
	next.applyFilter()
	if next.pollAllCopilot() == nil {
		t.Fatal("restored session does not poll")
	}
}

// The countdown runs to the next poll, rounds up, and shows only on a
// watched tile with an open PR.
func TestCopilotCountdown(t *testing.T) {
	m := watchingModel()
	now := time.Now()
	if got := m.copilotCountdown(now); got != "" {
		t.Errorf("countdown before the tick is armed = %q", got)
	}
	m.copilotNext = now.Add(41*time.Second + time.Millisecond)
	if got := m.copilotCountdown(now); got != "42s" {
		t.Errorf("countdown = %q, want 42s", got)
	}
	if got := m.copilotCountdown(now.Add(time.Minute)); got != "…" {
		t.Errorf("overdue countdown = %q, want …", got)
	}

	m.scheduleCopilotTick()
	if got := ansi.Strip(m.copilotBadge(m.allRows[0])); !strings.HasPrefix(got, "copilot ") || !strings.HasSuffix(got, "s") {
		t.Errorf("open PR badge = %q, want a countdown", got)
	}
	if got := ansi.Strip(m.copilotBadge(m.allRows[1])); got != "copilot" {
		t.Errorf("closed PR badge = %q, want no countdown", got)
	}
}

package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/garber-squared/git-arborist/internal/review"
)

// copilotPollInterval is how often each open PR's Copilot review is polled.
// Faster would burn gh API rate limit for nothing: a Copilot review takes
// minutes.
const copilotPollInterval = 60 * time.Second

// copilotTickMsg triggers a poll of every open PR's Copilot review.
type copilotTickMsg struct{}

// scheduleCopilotTick arms the next poll and records when it fires, which
// the tiles count down to.
func (m *Model) scheduleCopilotTick() tea.Cmd {
	m.copilotNext = time.Now().Add(copilotPollInterval)
	return tea.Tick(copilotPollInterval, func(time.Time) tea.Msg {
		return copilotTickMsg{}
	})
}

// copilotCountdown is the time left until the next poll, rounded up to the
// second: "42s", or "…" once it is due. "" before the first tick is armed.
// The 500ms flash tick redraws the dashboard, so it counts down live.
func (m *Model) copilotCountdown(now time.Time) string {
	if m.copilotNext.IsZero() {
		return ""
	}
	left := m.copilotNext.Sub(now)
	if left <= 0 {
		return "…"
	}
	return fmt.Sprintf("%ds", int((left+time.Second-1)/time.Second))
}

// copilotPolledMsg carries one PR's Copilot review status.
type copilotPolledMsg struct {
	path   string
	pr     int
	status review.CopilotStatus
	err    error
}

// pollCopilotCmd runs copilot-review-status.sh (bash + gh) in the worktree off
// the update loop.
func pollCopilotCmd(path string, pr int) tea.Cmd {
	return func() tea.Msg {
		st, err := review.Copilot(path, pr)
		return copilotPolledMsg{path: path, pr: pr, status: st, err: err}
	}
}

// pollAllCopilot polls every monitored worktree in scope whose PR is open.
func (m *Model) pollAllCopilot() tea.Cmd {
	var cmds []tea.Cmd
	for _, row := range m.allRows {
		if m.copilotWatch[row.Worktree.Path] && prOpen(row) && !row.Gone {
			cmds = append(cmds, pollCopilotCmd(row.Worktree.Path, row.PR.Number))
		}
	}
	return tea.Batch(cmds...)
}

func prOpen(row Row) bool {
	return row.PR != nil && row.PR.State == "OPEN"
}

// applyCopilot records a poll on its tile. A failed poll (offline, rate
// limited) keeps what was known. A review that was pending and is now posted
// is announced in the status line, since that is the moment to act on it, as
// are threads the poll resolved (outdated, or answered by the gh user), since
// that was a write to GitHub. On an auto-sending tile (W), a Copilot thread
// not sent before sends the comments on (see autoSendCopilot).
func (m *Model) applyCopilot(msg copilotPolledMsg) tea.Cmd {
	// A poll still in flight when monitoring was turned off is dropped.
	if msg.err != nil || !m.copilotWatch[msg.path] {
		return nil
	}
	for i := range m.allRows {
		row := &m.allRows[i]
		if row.Worktree.Path != msg.path || row.PR == nil || row.PR.Number != msg.pr {
			continue
		}
		prev := row.Copilot
		st := msg.status
		row.Copilot = &st
		var notes []string
		if prev != nil && prev.State == review.CopilotPending && st.State != review.CopilotPending {
			notes = append(notes, fmt.Sprintf("Copilot finished reviewing #%d on '%s': %s",
				msg.pr, row.Worktree.Branch, unansweredText(st.Unanswered)))
		}
		if st.Resolved > 0 {
			notes = append(notes, fmt.Sprintf("Resolved %s on #%d", resolvedText(st.Resolved), msg.pr))
		}
		if len(notes) > 0 {
			m.message = strings.Join(notes, " · ")
		}
		m.applyFilter()
		return m.autoSendCopilot(*row)
	}
	return nil
}

// autoSendCopilot sends an auto-sending tile's open AI review comments on
// when Copilot has a thread there that was not sent before: with R to the
// tile's own agent, or with P to its parent's when it is a sub whose parent
// has a tile. The threads are remembered as sent only once a paste is under
// way; a refusal (no agent in the pane) is retried at the next poll.
func (m *Model) autoSendCopilot(row Row) tea.Cmd {
	path := row.Worktree.Path
	if !m.copilotAuto[path] || row.Copilot == nil {
		return nil
	}
	sent := m.copilotSent[path]
	fresh := false
	for _, id := range row.Copilot.Threads {
		if !sent[id] {
			fresh = true
		}
	}
	if !fresh {
		return nil
	}
	cmd := m.sendReviewCommentsFor(row, m.sendsToParent(row))
	if cmd == nil {
		return nil
	}
	if sent == nil {
		sent = make(map[string]bool)
		m.copilotSent[path] = sent
	}
	for _, id := range row.Copilot.Threads {
		sent[id] = true
	}
	return func() tea.Msg {
		msg, _ := cmd().(reviewSentMsg)
		msg.auto = path
		return msg
	}
}

// sendsToParent reports whether auto-send takes P (the comments go to the
// parent issue's worktree) rather than R: a sub whose parent has a tile here.
func (m *Model) sendsToParent(row Row) bool {
	f := m.family[row.Worktree.Path]
	if f.Role != roleSub || f.ParentPath == "" {
		return false
	}
	_, ok := m.rowByPath(f.ParentPath)
	return ok
}

func resolvedText(n int) string {
	if n == 1 {
		return "1 dealt-with Copilot thread"
	}
	return fmt.Sprintf("%d dealt-with Copilot threads", n)
}

func unansweredText(n int) string {
	switch n {
	case 0:
		return "no open comments"
	case 1:
		return "1 unanswered comment"
	default:
		return fmt.Sprintf("%d unanswered comments", n)
	}
}

// toggleCopilotWatch turns monitoring on or off for the marked tiles, or the
// focused one when nothing is marked (always the shown tile when expanded).
// auto is W: monitoring that also sends new Copilot comments on to an agent.
// When the targets disagree (in being watched, or for W in auto-sending),
// all are turned on; otherwise all are turned off. Turning on polls at once
// rather than at the next tick; turning off drops the badges, which would
// otherwise go stale. A worktree with no open PR can be watched: it is polled
// as soon as one is found (see applyPR).
func (m *Model) toggleCopilotWatch(auto bool) tea.Cmd {
	var targets []Row
	for _, row := range m.insertTargets() {
		if row.Gone {
			m.message = goneMessage(row)
			continue
		}
		targets = append(targets, row)
	}
	if len(targets) == 0 {
		return nil
	}
	on := false
	for _, row := range targets {
		path := row.Worktree.Path
		if !m.copilotWatch[path] || (auto && !m.copilotAuto[path]) {
			on = true
		}
	}

	var cmds []tea.Cmd
	for _, row := range targets {
		path := row.Worktree.Path
		if !on {
			m.unwatchCopilot(path)
			continue
		}
		m.copilotWatch[path] = true
		if auto {
			m.copilotAuto[path] = true
		}
		if prOpen(row) {
			cmds = append(cmds, pollCopilotCmd(path, row.PR.Number))
		}
	}
	m.applyFilter()
	// Saved now, not only on q: an arborist closed with its terminal or tmux
	// window never reaches q, and the watch list must survive that.
	m.saveState()

	what := fmt.Sprintf("'%s'", targets[0].Worktree.Branch)
	if len(targets) > 1 {
		what = fmt.Sprintf("%d worktrees", len(targets))
	}
	name := "Copilot review monitor"
	if auto {
		name = "Copilot monitor + auto-send"
	}
	switch {
	case !on:
		m.message = name + " off for " + what
	case len(cmds) == 0:
		m.message = fmt.Sprintf("%s on for %s: no open PR yet, polling starts when one opens", name, what)
	default:
		m.message = fmt.Sprintf("%s on for %s: polling %d open PR(s) every %ds",
			name, what, len(cmds), int(copilotPollInterval.Seconds()))
	}
	if on && auto && len(targets) == 1 {
		dest := targets[0].Worktree.Branch
		if m.sendsToParent(targets[0]) {
			parent, _ := m.rowByPath(m.family[targets[0].Worktree.Path].ParentPath)
			dest = parent.Worktree.Branch
		}
		m.message += fmt.Sprintf("; new comments go to the agent of '%s'", dest)
	}
	return tea.Batch(cmds...)
}

// unwatchCopilot stops monitoring a worktree, with or without auto-send.
func (m *Model) unwatchCopilot(path string) {
	delete(m.copilotWatch, path)
	delete(m.copilotAuto, path)
	delete(m.copilotSent, path)
	for i := range m.allRows {
		if m.allRows[i].Worktree.Path == path {
			m.allRows[i].Copilot = nil
		}
	}
}

// copilotBadge renders the info line's Copilot review state, "" for a
// worktree that is not monitored.
//
//	copilot         monitored, no open PR or no poll back yet (dim)
//	copilot–        monitored, Copilot never asked to review (dim)
//	copilot…        review requested, not posted yet (yellow)
//	copilot✓        reviewed the head commit (green)
//	copilot✓ old    reviewed an earlier commit only (dim)
//
// followed by a green ⇢ when new comments are sent on by themselves (W).
func (m *Model) copilotBadge(row Row) string {
	if !m.copilotWatch[row.Worktree.Path] {
		return ""
	}
	var st *review.CopilotStatus
	if prOpen(row) {
		st = row.Copilot
	}
	badge := copilotStateBadge(st)
	if m.copilotAuto[row.Worktree.Path] {
		badge += copilotAutoMark
	}
	// Only an open PR is polled, so only it has a next check to count to.
	if c := m.copilotCountdown(time.Now()); c != "" && prOpen(row) {
		badge += " " + styleDim.Render(c)
	}
	return badge
}

// copilotAutoMark follows the state on a tile that auto-sends (W).
var copilotAutoMark = styleRunning.Bold(true).Render("⇢")

// copilotStateBadge renders one poll's state; nil is "watched, nothing known
// yet". Shared with the ? legend, so the legend cannot drift from the tiles.
func copilotStateBadge(st *review.CopilotStatus) string {
	if st == nil {
		return styleDim.Render("copilot")
	}
	switch st.State {
	case review.CopilotNone:
		return styleDim.Render("copilot–")
	case review.CopilotPending:
		return styleIdle.Render("copilot…")
	case review.CopilotDone:
		return styleRunning.Render("copilot✓")
	case review.CopilotStale:
		return styleDim.Render("copilot✓ old")
	}
	return ""
}

// styleCopilotTodo is the unanswered-comments marker: white on red, so it
// reads as something to act on from across the grid.
var styleCopilotTodo = lipgloss.NewStyle().Bold(true).
	Foreground(lipgloss.Color("15")).Background(lipgloss.Color("1"))

// copilotTodo renders " ✉N " when Copilot left N comments that still need
// addressing, "" otherwise. It leads the tile's header line, ahead of the
// branch name, so no truncation can hide it.
func (m *Model) copilotTodo(row Row) string {
	if !m.copilotWatch[row.Worktree.Path] || !prOpen(row) || row.Copilot == nil || row.Copilot.Unanswered == 0 {
		return ""
	}
	return copilotTodoBadge(fmt.Sprint(row.Copilot.Unanswered))
}

func copilotTodoBadge(n string) string {
	return styleCopilotTodo.Render(" ✉" + n + " ")
}

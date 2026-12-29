package tui

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/garber-squared/git-arborist/internal/brief"
	"github.com/garber-squared/git-arborist/internal/review"
)

// A tile with no agent in its pane shows a brief instead of the pane's tail:
// the open PR's state, or, without one, the build of the branch's pushed
// commit and where the branch stands against its base. What a shell in the
// pane printed last is rarely worth the space; this is what the worktree's
// owner would otherwise go to GitHub for.

// briefInterval is how often an agent-less worktree's brief is refetched. It
// costs one to three gh calls per worktree, so it shares the Copilot poll's
// pace.
const briefInterval = 60 * time.Second

type briefTickMsg struct{}

func briefTickCmd() tea.Cmd {
	return tea.Tick(briefInterval, func(time.Time) tea.Msg { return briefTickMsg{} })
}

// briefFetchedMsg carries one brief. pr is the PR it describes, 0 for the
// branch's.
type briefFetchedMsg struct {
	path  string
	pr    int
	brief *brief.Brief
	err   error
}

func fetchBriefCmd(path string, pr int) tea.Cmd {
	return func() tea.Msg {
		var b *brief.Brief
		var err error
		if pr != 0 {
			b, err = brief.ForPR(path, pr)
		} else {
			b, err = brief.ForBranch(path)
		}
		return briefFetchedMsg{path: path, pr: pr, brief: b, err: err}
	}
}

// showsBrief reports whether the tile draws the brief rather than the pane:
// no agent is in the pane, and nothing working (a build, a test run) either,
// since its output is worth watching.
func showsBrief(row Row) bool {
	return !row.AgentPresent && !row.Working
}

// briefPR is the PR a row's brief should describe: the open PR's number, or
// 0 for the branch.
func briefPR(row Row) int {
	if prOpen(row) {
		return row.PR.Number
	}
	return 0
}

// fetchBriefs fetches the brief of every tile that shows one and lacks it, or
// whose PR changed since (opened, merged away, replaced); all of them when
// stale is set. A worktree waits for its first PR lookup, which would
// otherwise turn a PR's brief into a wasted branch one. One fetch per
// worktree is in flight at a time.
func (m *Model) fetchBriefs(stale bool) tea.Cmd {
	var cmds []tea.Cmd
	for _, row := range m.allRows {
		path := row.Worktree.Path
		if row.Gone || !showsBrief(row) || !row.PRChecked || m.briefInFlight[path] {
			continue
		}
		want := briefPR(row)
		if stale || row.Brief == nil || row.Brief.PR != want {
			m.briefInFlight[path] = true
			cmds = append(cmds, fetchBriefCmd(path, want))
		}
	}
	return tea.Batch(cmds...)
}

// applyBrief records a fetched brief. A failure keeps the last one (offline,
// rate limited) and is only shown while there is none; a brief for a PR the
// row no longer has is dropped, and the next agent tick asks again.
func (m *Model) applyBrief(msg briefFetchedMsg) {
	delete(m.briefInFlight, msg.path)
	for i := range m.allRows {
		row := &m.allRows[i]
		if row.Worktree.Path != msg.path {
			continue
		}
		if msg.err != nil {
			row.BriefErr = msg.err.Error()
		} else if briefPR(*row) == msg.pr {
			row.Brief = msg.brief
			row.BriefErr = ""
		}
		m.applyFilter()
		return
	}
}

// briefLabelW is the width of the label column.
const briefLabelW = 6

var styleBold = lipgloss.NewStyle().Bold(true)

// typingInto reports whether insert mode (i) is sending to row's pane: the
// one time a brief tile shows its pane instead, so what is typed and its
// result can be seen.
func (m *Model) typingInto(row Row) bool {
	if !m.inserting {
		return false
	}
	for _, t := range m.insertTargets() {
		if t.Worktree.Path == row.Worktree.Path {
			return true
		}
	}
	return false
}

// renderBrief fills a tile body of h lines with the brief. It has the whole
// tile: the pane's shell prompt says nothing worth the space.
func (m *Model) renderBrief(row Row, w, h int) string {
	lines := m.briefLines(row, w)
	if len(lines) > h {
		lines = lines[:h]
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

// briefLines renders the brief as labelled lines, each at most w wide.
func (m *Model) briefLines(row Row, w int) []string {
	b := row.Brief
	if b == nil || b.PR != briefPR(row) {
		what := "branch build"
		if prOpen(row) {
			what = fmt.Sprintf("PR #%d", row.PR.Number)
		}
		if row.BriefErr != "" && b == nil {
			return []string{styleWaiting.Render(truncateToWidth(what+": "+row.BriefErr, w))}
		}
		if b == nil {
			return []string{styleDim.Render(truncateToWidth("fetching "+what+"…", w))}
		}
		// The PR opened or went away since: keep the last brief on screen
		// until the new one arrives rather than blanking the tile.
	}
	l := briefLayout{w: w}
	if b.IsPR() {
		m.prLines(&l, row, b)
	} else {
		branchLines(&l, row, b)
	}
	return l.lines
}

// briefLayout collects label/value lines.
type briefLayout struct {
	w     int
	lines []string
}

// add writes label in the label column and value beside it, word-wrapped
// under the value column onto at most maxLines lines (0: no limit), the last
// one truncated.
func (l *briefLayout) add(label, value string, maxLines int) {
	vw := max(1, l.w-briefLabelW)
	wrapped := strings.Split(ansi.Wrap(value, vw, ""), "\n")
	if maxLines > 0 && len(wrapped) > maxLines {
		// Joining the last kept line to the next overflows the column, so
		// truncating it ends the line in "…" rather than at a word boundary
		// that looks complete.
		last := truncateToWidth(wrapped[maxLines-1]+" "+wrapped[maxLines], vw)
		wrapped = append(wrapped[:maxLines-1], last)
	}
	for i, v := range wrapped {
		if i > 0 {
			label = ""
		}
		pad := styleDim.Render(fmt.Sprintf("%-*s", briefLabelW, label))
		l.lines = append(l.lines, truncateToWidth(pad+v, l.w))
	}
}

// wrap writes label and then the tokens, joined by sep and wrapped onto lines
// under the value column, never breaking a token (a check's name) across two
// lines unless it is wider than the column.
func (l *briefLayout) wrap(label string, tokens []string, sep string) {
	vw := max(1, l.w-briefLabelW)
	var out []string
	cur := ""
	for _, t := range tokens {
		next := t
		if cur != "" {
			next = cur + sep + t
		}
		if cur == "" || lipgloss.Width(next) <= vw {
			cur = next
			continue
		}
		out = append(out, cur)
		cur = t
	}
	if cur != "" {
		out = append(out, cur)
	}
	for i, v := range out {
		if i > 0 {
			label = ""
		}
		l.add(label, v, 1)
	}
}

func (m *Model) prLines(l *briefLayout, row Row, b *brief.Brief) {
	l.add("PR", styleBold.Render(fmt.Sprintf("#%d", b.PR))+" "+b.Title, 2)
	l.add("State", prState(b), 0)
	checkLines(l, b, "")
	l.add("Size", fmt.Sprintf("%s %s · %s · %s · %s",
		styleRunning.Render("+"+thousands(b.Additions)),
		styleWaiting.Render("−"+thousands(b.Deletions)),
		plural(b.Files, "file"), plural(b.Commits, "commit"), plural(b.Comments, "comment")), 0)
	if b.Head.SHA != "" {
		l.add("Head", commitText(b.Head), 1)
	}
	m.copilotLines(l, row)
}

// prState is the PR's mergeability and base, plus the review it still needs
// (nothing when none is required).
func prState(b *brief.Brief) string {
	var s string
	switch {
	case b.Draft:
		s = styleDim.Render("◌ draft")
	case b.MergeState == "CLEAN" || b.MergeState == "HAS_HOOKS":
		s = styleRunning.Render("✓ ready to merge")
	case b.MergeState == "DIRTY" || b.Mergeable == "CONFLICTING":
		s = styleWaiting.Render("✗ conflicts")
	case b.MergeState == "BEHIND":
		s = styleIdle.Render("behind base")
	case b.MergeState == "UNSTABLE":
		s = styleIdle.Render("checks not passing")
	case b.MergeState == "BLOCKED":
		s = styleIdle.Render("blocked")
	default:
		s = styleDim.Render("checking mergeability")
	}
	s += " → " + b.Base
	switch b.ReviewDecision {
	case "APPROVED":
		s += styleDim.Render(" · ") + styleRunning.Render("approved")
	case "CHANGES_REQUESTED":
		s += styleDim.Render(" · ") + styleWaiting.Render("changes requested")
	case "REVIEW_REQUIRED":
		s += styleDim.Render(" · ") + styleIdle.Render("review required")
	}
	return s
}

// shardRe matches a check that is one of several numbered runs of the same
// job: "unit tests (shard 6)", "e2e (2/4)", "build (3)".
var shardRe = regexp.MustCompile(`^(.*?)\s*\((?:shard\s*)?\d+(?:\s*/\s*\d+)?\)$`)

// checkGroup is checks of one job in one state: shards that all passed are
// one entry, "unit tests ×6".
type checkGroup struct {
	state  brief.CheckState
	name   string
	n      int
	detail string
	full   string // the check's own name, kept for a lone shard
}

func (g checkGroup) label() string {
	if g.n > 1 {
		return fmt.Sprintf("%s ×%d", g.name, g.n)
	}
	return g.name
}

// groupChecks merges the shards of a job that share a state, keeping the
// order checks were first seen in. A lone shard keeps its full name.
func groupChecks(checks []brief.Check) []checkGroup {
	var groups []checkGroup
	index := make(map[string]int)
	for _, c := range checks {
		name := c.Name
		if sm := shardRe.FindStringSubmatch(c.Name); sm != nil && sm[1] != "" {
			name = sm[1]
		}
		key := string(c.State) + "\x00" + name
		if i, ok := index[key]; ok {
			groups[i].n++
			continue
		}
		index[key] = len(groups)
		groups = append(groups, checkGroup{state: c.State, name: name, n: 1, detail: c.Detail, full: c.Name})
	}
	for i := range groups {
		if groups[i].n == 1 {
			groups[i].name = groups[i].full
		}
	}
	return groups
}

// checkLines writes the CI section: a tally (and the commit, for a branch),
// the passing and skipped jobs on as few lines as they wrap to, then a line
// per failing or running job with what it reported. Detail is only worth a
// line when something needs attention.
func checkLines(l *briefLayout, b *brief.Brief, on string) {
	if len(b.Checks) == 0 {
		l.add("CI", styleDim.Render("none reported"+on), 0)
		return
	}
	t := b.Tally()
	counted := len(b.Checks) - t[brief.CheckSkip]
	var head []string
	if n := t[brief.CheckFail]; n > 0 {
		head = append(head, styleWaiting.Bold(true).Render(fmt.Sprintf("✗ %d failed", n)))
	}
	if n := t[brief.CheckPending]; n > 0 {
		head = append(head, styleIdle.Bold(true).Render(fmt.Sprintf("◐ %d running", n)))
	}
	// The pass tally, unless nothing has passed: "✓ 0/1" next to "◐ 1
	// running" says nothing the running count does not.
	pass := fmt.Sprintf("✓ %d/%d", t[brief.CheckPass], counted)
	switch {
	case counted == 0:
		head = append(head, styleDim.Render("all skipped"))
	case t[brief.CheckPass] == counted:
		head = append(head, styleRunning.Bold(true).Render(pass))
	case t[brief.CheckPass] > 0:
		head = append(head, styleDim.Render(pass))
	}
	tokens := []string{strings.Join(head, styleDim.Render(" · ")) + styleDim.Render(on)}
	groups := groupChecks(b.Checks)
	for _, g := range groups {
		if g.state == brief.CheckPass {
			tokens = append(tokens, styleDim.Render(g.label()))
		}
	}
	for _, g := range groups {
		if g.state == brief.CheckSkip {
			tokens = append(tokens, styleDim.Render("–"+g.label()))
		}
	}
	l.wrap("CI", tokens, styleDim.Render(" · "))
	for _, st := range []brief.CheckState{brief.CheckFail, brief.CheckPending} {
		for _, g := range groups {
			if g.state != st {
				continue
			}
			v := checkMark(st) + " " + checkStyle(st).Render(g.label())
			if g.detail != "" && g.detail != g.name && g.n == 1 {
				v += styleDim.Render(" " + g.detail)
			}
			l.add("", v, 1)
		}
	}
}

func checkStyle(st brief.CheckState) lipgloss.Style {
	switch st {
	case brief.CheckFail:
		return styleWaiting
	case brief.CheckPending:
		return styleIdle
	}
	return styleDim
}

func checkMark(st brief.CheckState) string {
	switch st {
	case brief.CheckPass:
		return styleRunning.Render("✓")
	case brief.CheckFail:
		return styleWaiting.Render("✗")
	case brief.CheckPending:
		return styleIdle.Render("◐")
	}
	return styleDim.Render("–")
}

// copilotLines is the PR brief's Copilot section: the review's state, the
// unanswered count, where auto-send delivers and when the next check is, then
// one line per unanswered comment: its file and what it says.
func (m *Model) copilotLines(l *briefLayout, row Row) {
	path := row.Worktree.Path
	if !m.copilotWatch[path] {
		l.add("AI", styleDim.Render("Copilot not monitored · w / W"), 0)
		return
	}
	st := row.Copilot
	var parts []string
	switch {
	case st == nil:
		parts = append(parts, styleDim.Render("Copilot: checking…"))
	case st.State == review.CopilotPending:
		parts = append(parts, styleIdle.Render("Copilot reviewing…"))
	case st.State == review.CopilotNone:
		parts = append(parts, styleDim.Render("Copilot not requested"))
	case st.State == review.CopilotDone:
		parts = append(parts, styleRunning.Render("✓ Copilot reviewed head"))
	case st.State == review.CopilotStale:
		parts = append(parts, styleDim.Render("✓ Copilot reviewed an older commit"))
	}
	if st != nil {
		if st.Unanswered > 0 {
			parts = append(parts, styleWaiting.Bold(true).Render(fmt.Sprintf("%d unanswered", st.Unanswered)))
		} else if st.State == review.CopilotDone || st.State == review.CopilotStale {
			parts = append(parts, styleRunning.Render("all answered"))
		}
	}
	if m.copilotAuto[path] {
		dest := "own agent"
		if m.sendsToParent(row) {
			dest = fmt.Sprintf("#%d", row.ParentIssue)
		}
		parts = append(parts, copilotAutoMark+styleRunning.Render(" "+dest))
	}
	if c := m.copilotCountdown(time.Now()); c != "" {
		parts = append(parts, styleDim.Render("next "+c))
	}
	l.wrap("AI", parts, styleDim.Render(" · "))
	if st == nil {
		return
	}
	for _, c := range st.Comments {
		text := c.Text
		if text == "" {
			text = "(no text)"
		}
		v := styleWaiting.Render("✉") + " "
		if c.Path != "" {
			v += styleDim.Render(filepath.Base(c.Path)+":") + " "
		}
		l.add("", v+text, 1)
	}
}

func branchLines(l *briefLayout, row Row, b *brief.Brief) {
	base := b.Base
	if base == "" {
		base = "unknown base"
	} else if b.BaseGuessed {
		base += styleDim.Render(" (guessed)")
	}
	switch {
	case row.PR != nil:
		l.add("PR", fmt.Sprintf("#%d %s", row.PR.Number, strings.ToLower(row.PR.State))+styleDim.Render(" · next → ")+base, 0)
	default:
		l.add("PR", styleDim.Render("none yet → ")+base, 0)
	}

	// The build is whatever reported on the pushed commit.
	if b.Pushed == "" {
		l.add("CI", styleDim.Render("not pushed, nothing built"), 0)
	} else {
		checkLines(l, b, " on "+b.Pushed)
	}

	var sync []string
	switch {
	case b.Pushed == "":
		sync = append(sync, styleIdle.Render("no upstream"))
	case row.GitStatus.Ahead == 0 && row.GitStatus.Behind == 0:
		sync = append(sync, "pushed")
	default:
		if row.GitStatus.Ahead > 0 {
			sync = append(sync, styleIdle.Render(fmt.Sprintf("↑%d to push", row.GitStatus.Ahead)))
		}
		if row.GitStatus.Behind > 0 {
			sync = append(sync, styleIdle.Render(fmt.Sprintf("↓%d to pull", row.GitStatus.Behind)))
		}
	}
	if b.HasBase {
		vs := styleRunning.Render(fmt.Sprintf("↑%d", b.Ahead))
		if b.Behind > 0 {
			vs += " " + styleWaiting.Render(fmt.Sprintf("↓%d", b.Behind))
		}
		sync = append(sync, vs+" vs base")
		if b.Behind > 0 {
			sync = append(sync, styleIdle.Render("rebase needed"))
		}
	}
	l.add("Sync", strings.Join(sync, styleDim.Render(" · ")), 0)
	if b.HasBase {
		l.add("Diff", fmt.Sprintf("%s %s · %s",
			styleRunning.Render("+"+thousands(b.Inserted)),
			styleWaiting.Render("−"+thousands(b.Deleted)),
			plural(b.Changed, "file")), 0)
	}
	if b.Head.SHA != "" {
		l.add("Head", commitText(b.Head), 1)
	}
	l.add("Local", localText(row), 0)
}

// localText is the working tree's state, from the git status the dashboard
// refreshes on every change (fresher than the brief).
func localText(row Row) string {
	g := row.GitStatus
	if g.Clean {
		return "clean"
	}
	var parts []string
	if g.Staged > 0 {
		parts = append(parts, styleIdle.Render(fmt.Sprintf("%d staged", g.Staged)))
	}
	if g.Unstaged > 0 {
		parts = append(parts, styleIdle.Render(fmt.Sprintf("%d modified", g.Unstaged)))
	}
	if g.Untracked > 0 {
		parts = append(parts, styleIdle.Render(fmt.Sprintf("%d untracked", g.Untracked)))
	}
	return strings.Join(parts, styleDim.Render(" · "))
}

func commitText(c brief.Commit) string {
	// The age goes before the subject, which is what truncation cuts.
	s := styleIdle.Render(c.SHA)
	if !c.At.IsZero() && c.At.Unix() > 0 {
		s += styleDim.Render(" " + relativeTime(c.At) + " ·")
	}
	return s + " " + c.Subject
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// thousands formats n with comma separators: 2152 → "2,152".
func thousands(n int) string {
	s := fmt.Sprint(n)
	if n < 0 {
		return "-" + thousands(-n)
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

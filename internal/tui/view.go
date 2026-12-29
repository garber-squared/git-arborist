package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/garber-squared/git-arborist/internal/activity"
	"github.com/garber-squared/git-arborist/internal/agent"
	"github.com/garber-squared/git-arborist/internal/register"
	"github.com/garber-squared/git-arborist/internal/version"
)

const (
	maxVisibleCols = 3
	maxVisibleRows = 4
	dashHeaderH    = 2 // title + blank
	minTileBodyH   = 3
)

var (
	styleRunning = lipgloss.NewStyle().Foreground(lipgloss.Color("2")) // green
	styleWaiting = lipgloss.NewStyle().Foreground(lipgloss.Color("1")) // red
	styleIdle    = lipgloss.NewStyle().Foreground(lipgloss.Color("3")) // yellow
	styleDim     = lipgloss.NewStyle().Foreground(lipgloss.Color("8")) // dim gray

	borderSelected      = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("4")).Background(lipgloss.Color("#2b2a1a")) // blue border + gentle yellow bg
	borderUnselected    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("8"))                                       // dim gray
	borderExpanded      = lipgloss.NewStyle().Border(lipgloss.DoubleBorder()).BorderForeground(lipgloss.Color("4")).Background(lipgloss.Color("#2b2a1a"))
	borderMarked        = lipgloss.NewStyle().Border(lipgloss.ThickBorder()).BorderForeground(lipgloss.Color("5"))                                         // magenta: marked for multi-tile actions
	borderFocusedMarked = lipgloss.NewStyle().Border(lipgloss.ThickBorder()).BorderForeground(lipgloss.Color("213")).Background(lipgloss.Color("#2b2a1a")) // pink: focused and marked

	styleMark = lipgloss.NewStyle().Foreground(lipgloss.Color("5")).Bold(true)

	// The tile a pending delete would remove (`d`, then `d` or `D` to
	// confirm) is veiled: its content shows through in muted text on a dark
	// red wash, the nearest a terminal gets to a semi-opaque overlay, with the
	// prompt on a banner across its middle.
	colorDeleteVeil = lipgloss.Color("#3a1416")
	borderDeleting  = lipgloss.NewStyle().Border(lipgloss.ThickBorder()).BorderForeground(lipgloss.Color("9")).Background(colorDeleteVeil)
	styleVeil       = lipgloss.NewStyle().Foreground(lipgloss.Color("#8a6a6a")).Background(colorDeleteVeil)
	// The tile of a worktree that has been deleted is veiled the same way in
	// grey: out of use, as opposed to about to be deleted.
	colorGoneVeil   = lipgloss.Color("#262626")
	borderGone      = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("#585858")).Background(colorGoneVeil)
	styleGoneVeil   = lipgloss.NewStyle().Foreground(lipgloss.Color("#6c6c6c")).Background(colorGoneVeil)
	styleGoneBanner = lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Background(lipgloss.Color("#585858")).Bold(true)
	styleVeilBanner = lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Background(lipgloss.Color("1")).Bold(true)

	// colorActivity marks a worktree that just changed on disk. Bright cyan is
	// the one signal colour left: blue is selection, magenta a mark, and
	// green/red/yellow are agent states.
	colorActivity = lipgloss.Color("14")

	// colorClaudeActivity marks a worktree whose Claude session just wrote its
	// transcript. Bright green echoes the running-agent colour, so the flash
	// says "Claude is working" rather than "a file changed".
	colorClaudeActivity = lipgloss.Color("10")

	// repoPalette holds subtle, distinct colors used to tint submodule tiles so
	// worktrees from different submodules can be told apart at a glance. All
	// blue/teal/purple tones are omitted because blue signals selection.
	repoPalette = []lipgloss.Color{
		lipgloss.Color("108"), // green
		lipgloss.Color("173"), // orange
		lipgloss.Color("180"), // tan
		lipgloss.Color("222"), // gold
		lipgloss.Color("175"), // pink
		lipgloss.Color("168"), // rose
	}
)

// repoColor returns a stable color for a submodule name. Worktrees belonging to
// the superproject (repo == "") have no tint.
func repoColor(repo string) (lipgloss.Color, bool) {
	if repo == "" {
		return lipgloss.Color(""), false
	}
	var sum int
	for _, b := range []byte(repo) {
		sum += int(b)
	}
	return repoPalette[sum%len(repoPalette)], true
}

// helpWidth is how wide a footer line may be: the terminal minus the
// two-space indent on each side.
func (m *Model) helpWidth() int {
	return max(10, m.width-4)
}

// footerH is how many rows the footer occupies: the scroll indicator and the
// status message.
func (m *Model) footerH() int {
	return 1 + m.messageH()
}

// messageH is how many rows the status message needs. The terminal wraps it,
// and a message can be several lines to begin with (`g` shows a git status),
// so a long one must not push the tiles off the screen.
func (m *Model) messageH() int {
	if m.message == "" {
		return 1 // the row stays reserved so the layout doesn't jump
	}
	w := m.helpWidth()
	h := 0
	for _, line := range strings.Split(strings.TrimRight(m.message, "\n"), "\n") {
		h += max(1, (lipgloss.Width(line)+w-1)/w)
	}
	return h
}

// View renders the tiled dashboard.
func (m *Model) View() string {
	m.computeLayout()

	if m.create.active {
		return m.renderCreateView()
	}
	if m.showKeys {
		return m.renderKeysView()
	}
	if m.gitStatus != nil {
		return m.renderGitStatusView()
	}
	if m.expanded && m.cursorIdx < len(m.rows) {
		return m.renderExpandedView()
	}
	return m.renderNormalView()
}

func (m *Model) renderNormalView() string {
	var b strings.Builder

	head := "· scope: " + m.scope.String()
	if m.familyView != familyAll {
		head += " · " + m.familyViewLabel()
	}
	if m.activeOnly {
		head += " · active only"
	}
	if m.activeOnly || m.familyView != familyAll {
		head += fmt.Sprintf(" (%d of %d)", len(m.rows), len(m.allRows))
	}
	if n := len(m.copilotWatch); n > 0 {
		head += fmt.Sprintf(" · copilot watch: %d", n)
		if a := len(m.copilotAuto); a > 0 {
			head += fmt.Sprintf(" (%d auto)", a)
		}
	}
	if n := len(m.selected); n > 0 {
		head += fmt.Sprintf(" · %d selected", n)
	}
	b.WriteString("\n" + m.withVersion(m.renderTitle("  Worktree Dashboard  "+styleDim.Render(head))) + "\n")

	if len(m.rows) == 0 {
		b.WriteString(m.renderEmptyState())
		return b.String()
	}

	m.clampScroll()

	// One clock reading for the whole frame, so every tile agrees on which
	// worktrees are active.
	now := time.Now()

	// Render grid rows
	var gridRows []string
	for r := m.scrollRow; r < m.scrollRow+m.visibleRows && r < m.gridRows; r++ {
		var rowTiles []string
		startIdx := r * m.visibleCols
		endIdx := startIdx + m.visibleCols
		if endIdx > len(m.rows) {
			endIdx = len(m.rows)
		}
		for i := startIdx; i < endIdx; i++ {
			rowTiles = append(rowTiles, m.renderTile(m.rows[i], i == m.cursorIdx, now))
		}
		gridRows = append(gridRows, lipgloss.JoinHorizontal(lipgloss.Top, rowTiles...))
	}
	b.WriteString(strings.Join(gridRows, "\n"))
	b.WriteString("\n")

	// Scroll indicator
	if m.gridRows > m.visibleRows {
		b.WriteString(fmt.Sprintf("  [%d/%d]", m.cursorIdx+1, len(m.rows)))
		if m.scrollRow > 0 {
			b.WriteString(" ▲")
		}
		if m.scrollRow+m.visibleRows < m.gridRows {
			b.WriteString(" ▼")
		}
		b.WriteString("\n")
	} else if m.gridRows == 1 && len(m.rows) > m.visibleCols {
		b.WriteString(fmt.Sprintf("  [%d/%d]", m.cursorIdx+1, len(m.rows)))
		if m.scrollCol > 0 {
			b.WriteString(" ◀")
		}
		if m.scrollCol+m.visibleCols < len(m.rows) {
			b.WriteString(" ▶")
		}
		b.WriteString("\n")
	}

	// Insert-mode input takes over the footer while active.
	if m.inserting {
		b.WriteString("\n" + m.renderInsertFooter())
		return b.String()
	}

	// Status message
	if m.message != "" {
		b.WriteString("  " + m.message + "\n")
	}

	return b.String()
}

var styleVersion = lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Bold(true) // bright white

// withVersion right-aligns the build version on the title line, in the top
// right corner. It is dropped when the terminal is too narrow to fit it.
func (m *Model) withVersion(title string) string {
	ver := styleVersion.Render("v"+version.Version) + "  "
	gap := m.width - lipgloss.Width(title) - lipgloss.Width(ver)
	if gap < 1 {
		return title
	}
	return title + strings.Repeat(" ", gap) + ver
}

func (m *Model) renderExpandedView() string {
	row := m.rows[m.cursorIdx]

	// Full terminal width and available height: the point of expanding is to
	// see as much of the pane as fits.
	expW := m.width
	if expW < 40 {
		expW = 40
	}
	expH := m.height - dashHeaderH - m.footerH()
	if expH < minTileBodyH+5 {
		expH = minTileBodyH + 5
	}

	now := time.Now()
	style := borderExpanded
	if m.selected[row.Worktree.Path] {
		style = style.BorderForeground(lipgloss.Color("213"))
	}
	if ev, active := m.recentActivity(row, now); active && m.flashOn {
		style = style.BorderForeground(activityColor(ev.Kind))
	}
	tile := m.renderTileAt(row, expW, expH, style, m.selected[row.Worktree.Path], now)

	// The keybinding CTA and refresh button sit above the tile, left-aligned to
	// it; insert mode adds the text input below.
	ctas := styleKeysCTA.Render(keysCTA) + " " + styleKeysCTA.Render(refreshCTA)
	content := lipgloss.PlaceHorizontal(lipgloss.Width(tile), lipgloss.Left, ctas) + "\n" + tile
	if m.inserting {
		content += "\n" + strings.TrimRight(m.renderInsertFooter(), "\n")
	}
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, content)
}

// maxHistoryVisible caps how many history entries the insert footer shows.
const maxHistoryVisible = 8

var styleHistSelected = lipgloss.NewStyle().Foreground(lipgloss.Color("4")).Bold(true)

// renderInsertFooter renders the insert-mode UI: fuzzy-filtered history in
// chronological order (most recent at the bottom, next to the input), the
// text input, and a help line.
func (m *Model) renderInsertFooter() string {
	var b strings.Builder

	filtered := m.filteredHistory()
	// Show the window of entries ending at the most recent, shifted up when
	// the selection moves above it.
	start := 0
	if len(filtered) > maxHistoryVisible {
		start = len(filtered) - maxHistoryVisible
	}
	if m.histSel >= 0 && m.histSel < start {
		start = m.histSel
	}
	end := start + maxHistoryVisible
	if end > len(filtered) {
		end = len(filtered)
	}
	lineW := m.width - 8
	if lineW < 10 {
		lineW = 10
	}
	for i := start; i < end; i++ {
		entry := truncateToWidth(filtered[i], lineW)
		if i == m.histSel {
			b.WriteString("  " + styleHistSelected.Render("▸ "+entry) + "\n")
		} else {
			b.WriteString("  " + styleDim.Render("  "+entry) + "\n")
		}
	}

	b.WriteString("  " + m.input.View() + "\n")
	dest := "pane"
	if n := len(m.insertTargets()); n > 1 {
		dest = fmt.Sprintf("%d panes", n)
	}
	b.WriteString(fmt.Sprintf("\n  enter: send to %s  ↑/↓: history  tab: complete  esc: cancel\n", dest))
	return b.String()
}

func (m *Model) computeLayout() {
	n := len(m.rows)
	if n == 0 {
		m.visibleCols = 0
		m.gridRows = 0
		m.visibleRows = 0
		return
	}

	switch {
	case n <= 3:
		m.visibleCols = n
		m.gridRows = 1
	case n == 4:
		m.visibleCols = 2
		m.gridRows = 2
	case n <= 6:
		m.visibleCols = 3
		m.gridRows = 2
	case n <= 9:
		m.visibleCols = 3
		m.gridRows = 3
	default:
		m.visibleCols = 4
		m.gridRows = (n + 3) / 4
	}

	m.visibleRows = m.gridRows
	if m.visibleRows > maxVisibleRows {
		m.visibleRows = maxVisibleRows
	}

	w := m.width
	if w < 20 {
		w = 20
	}
	m.tileW = w / m.visibleCols

	// The tiles get the height the header and footer leave.
	available := m.height - dashHeaderH - m.footerH()
	minAvailable := (minTileBodyH + 5) * m.visibleRows
	if available < minAvailable {
		available = minAvailable
	}
	m.tileH = available / m.visibleRows
}

func (m *Model) clampScroll() {
	if m.gridRows > m.visibleRows {
		max := m.gridRows - m.visibleRows
		if m.scrollRow > max {
			m.scrollRow = max
		}
		if m.scrollRow < 0 {
			m.scrollRow = 0
		}
	} else {
		m.scrollRow = 0
	}
	if m.gridRows == 1 {
		max := len(m.rows) - m.visibleCols
		if max < 0 {
			max = 0
		}
		if m.scrollCol > max {
			m.scrollCol = max
		}
	}
}

func (m *Model) ensureCursorVisible() {
	if m.visibleCols <= 0 {
		return
	}
	if m.gridRows <= 1 {
		// Single-row: horizontal scroll
		if m.cursorIdx < m.scrollCol {
			m.scrollCol = m.cursorIdx
		} else if m.cursorIdx >= m.scrollCol+m.visibleCols {
			m.scrollCol = m.cursorIdx - m.visibleCols + 1
		}
		if m.scrollCol < 0 {
			m.scrollCol = 0
		}
		return
	}
	// Grid: vertical scroll
	cursorRow := m.cursorIdx / m.visibleCols
	if cursorRow < m.scrollRow {
		m.scrollRow = cursorRow
	} else if cursorRow >= m.scrollRow+m.visibleRows {
		m.scrollRow = cursorRow - m.visibleRows + 1
	}
	if m.scrollRow < 0 {
		m.scrollRow = 0
	}
}

func (m *Model) renderTile(row Row, focused bool, now time.Time) string {
	marked := m.selected[row.Worktree.Path]
	var style lipgloss.Style
	switch c, ok := repoColor(row.Worktree.Repo); {
	case focused && marked:
		// Pink rather than the focus blue, so the tile under the cursor still
		// shows it is part of the selection.
		style = borderFocusedMarked
	case focused:
		style = borderSelected
	case marked:
		// A marked tile keeps a thick magenta border so the selection stays
		// visible once the cursor moves on.
		style = borderMarked
	case ok:
		// Tint the border with the submodule's color when not selected.
		style = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(c)
	case m.family[row.Worktree.Path].grouped():
		// A parent issue's worktree and its sub-issues' share a border colour,
		// so a family reads as a group across the grid.
		style = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(familyColor(m.family[row.Worktree.Path].Issue))
	default:
		style = borderUnselected
	}

	// A worktree that changed within the activity window flashes: only the
	// border colour alternates, so the border style still says whether the tile
	// is focused or marked, and the grid never shifts.
	if ev, active := m.recentActivity(row, now); active && m.flashOn {
		style = style.BorderForeground(activityColor(ev.Kind))
	}
	// A deleted worktree's tile loses its colours, but the cursor and marks must
	// still be visible on it.
	if row.Gone && !focused && !marked {
		style = borderGone
	}
	// A pending delete outranks everything above: the tile it would remove
	// must be unmistakable.
	if m.deleteTarget(row) {
		style = borderDeleting
	}

	return m.renderTileAt(row, m.tileW, m.tileH, style, marked, now)
}

func (m *Model) renderTileAt(row Row, tileW, tileH int, style lipgloss.Style, marked bool, now time.Time) string {
	// Inner width = tile width - border (2 chars: 1 left + 1 right)
	innerW := tileW - 4
	if innerW < 10 {
		innerW = 10
	}

	// Header line: bold branch name, prefixed with a check when marked.
	branchStyle := lipgloss.NewStyle().Bold(true)
	// Ahead of the branch: the mark, then Copilot comments awaiting an answer.
	prefix := m.copilotTodo(row)
	if marked {
		prefix = styleMark.Render("✓ ") + prefix
	}
	if prefix != "" {
		prefix += " "
	}
	header := prefix + branchStyle.Render(truncate(row.Worktree.Branch, max(1, innerW-lipgloss.Width(prefix))))

	// Info line: submodule | agent | git status | PR#
	var infoParts []string
	if c, ok := repoColor(row.Worktree.Repo); ok {
		infoParts = append(infoParts, lipgloss.NewStyle().Foreground(c).Render(row.Worktree.Repo))
	}
	if row.ActiveAgent != "" {
		infoParts = append(infoParts, styleAgent(row.ActiveAgent, row.ActiveAgent, row.AgentActivity))
	} else if row.Command != "" {
		// No agent, but something is running in the pane. Work is highlighted
		// like a running agent; anything else is dimmed, so the tile says why it
		// is not counted as active.
		style := styleDim
		if row.Working {
			style = styleRunning
		}
		infoParts = append(infoParts, style.Render(row.Command))
	}
	if badge := m.familyBadge(row, now); badge != "" {
		infoParts = append(infoParts, badge)
	}
	if ev, ok := m.recentActivity(row, now); ok {
		// The flashing border says something happened; this says what — and,
		// in a sub-issue's worktree with no session of its own, who did it.
		label := lipgloss.NewStyle().Foreground(activityColor(ev.Kind)).Bold(true)
		text := "⚡" + ev.Kind.Label()
		if parent, driven := m.drivenBy(row, now); driven {
			text += fmt.Sprintf("←#%d", parent)
		}
		infoParts = append(infoParts, label.Render(text))
	}
	// The PR and its Copilot state go before the git status, which can run
	// long ("dirty ↑7 ↓2 +1 staged 7 untracked") and is what truncation cuts.
	if row.PR != nil {
		infoParts = append(infoParts, fmt.Sprintf("#%d", row.PR.Number))
	}
	if badge := m.copilotBadge(row); badge != "" {
		infoParts = append(infoParts, badge)
	}
	infoParts = append(infoParts, row.GitStatus.String())
	if row.Port != 0 {
		infoParts = append(infoParts, styleDim.Render(fmt.Sprintf(":%d", row.Port)))
	}
	// Truncated, not wrapped: an info line one column too long would wrap and
	// make the tile taller than every other tile in its row.
	infoLine := truncateToWidth(strings.Join(infoParts, " │ "), innerW)

	// Separator
	sep := styleDim.Render(strings.Repeat("─", innerW))

	// Body: pane content or placeholder
	// border top/bottom = 2, header = 1, info = 1, separator = 1
	bodyH := tileH - 2 - 3
	if bodyH < minTileBodyH {
		bodyH = minTileBodyH
	}

	var body string
	if showsBrief(row) && !m.typingInto(row) {
		body = m.renderBrief(row, innerW, bodyH)
	} else if row.PaneContent != "" {
		body = cropPaneContent(row.PaneContent, innerW, bodyH)
	} else {
		placeholder := "No tmux pane"
		pad := (bodyH - 1) / 2
		lines := make([]string, bodyH)
		for i := range lines {
			if i == pad {
				left := (innerW - len(placeholder)) / 2
				if left < 0 {
					left = 0
				}
				lines[i] = styleDim.Render(strings.Repeat(" ", left) + placeholder)
			} else {
				lines[i] = ""
			}
		}
		body = strings.Join(lines, "\n")
	}

	content := strings.Join([]string{header, infoLine, sep, body}, "\n")
	if m.deleteTarget(row) {
		content = m.veilForDelete(row, content, innerW, tileH-2)
	} else if row.Gone {
		content = veilGone(row, content, innerW, tileH-2)
	}

	style = style.Width(innerW).Height(tileH - 2)

	return style.Render(content)
}

// deleteTarget reports whether row is the tile a pending delete confirmation
// would remove: the focused one, while `d` (or the dirty-tree `D`) awaits its
// confirming key.
func (m *Model) deleteTarget(row Row) bool {
	if !m.confirming && !m.forceConfirming {
		return false
	}
	return m.cursorIdx < len(m.rows) && m.rows[m.cursorIdx].Worktree.Path == row.Worktree.Path
}

// veil lays an overlay over a tile's content: every line is stripped of its
// colours and redrawn muted on the wash colour, padded to the full inner size
// so the wash covers the whole tile, and the banner replaces the lines across
// its middle.
func veil(content string, width, height int, wash, bannerStyle lipgloss.Style, banner []string) string {
	lines := strings.Split(content, "\n")
	for len(lines) < height {
		lines = append(lines, "")
	}
	lines = lines[:height]
	for i, l := range lines {
		plain := ansi.Truncate(ansi.Strip(l), width, "")
		lines[i] = wash.Render(plain + strings.Repeat(" ", max(0, width-ansi.StringWidth(plain))))
	}

	top := max(0, (height-len(banner))/2)
	for i, text := range banner {
		if top+i >= height {
			break
		}
		text = truncateToWidth(text, max(1, width-2))
		pad := width - ansi.StringWidth(text)
		left := pad / 2
		lines[top+i] = bannerStyle.Render(strings.Repeat(" ", left) + text + strings.Repeat(" ", pad-left))
	}
	return strings.Join(lines, "\n")
}

// veilForDelete veils the tile a pending delete would remove, with the prompt
// as its banner.
func (m *Model) veilForDelete(row Row, content string, width, height int) string {
	keys := "d delete · any other key cancels"
	if m.forceConfirming {
		keys = "D force delete · any other key cancels"
	}
	banner := []string{"", "✗ DELETE " + row.Worktree.Branch + "?", keys, ""}
	if m.forceConfirming {
		banner = append(banner[:2], append([]string{"uncommitted changes will be lost"}, banner[2:]...)...)
	}
	return veil(content, width, height, styleVeil, styleVeilBanner, banner)
}

// veilGone veils the tile of a worktree that has been deleted.
func veilGone(row Row, content string, width, height int) string {
	what := "WORKTREE DELETED"
	if row.PR != nil && row.PR.State == "MERGED" {
		what += fmt.Sprintf(" · PR #%d merged", row.PR.Number)
	}
	return veil(content, width, height, styleGoneVeil, styleGoneBanner,
		[]string{"", what, "r clears this tile", ""})
}

func cropPaneContent(content string, width, maxLines int) string {
	lines := strings.Split(content, "\n")

	// Remove trailing empty lines
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}

	// Take last maxLines
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}

	// Truncate each line to width
	for i, line := range lines {
		if lipgloss.Width(line) > width {
			lines[i] = truncateToWidth(line, width)
		}
	}

	// Pad to maxLines
	for len(lines) < maxLines {
		lines = append(lines, "")
	}

	return strings.Join(lines, "\n")
}

func truncateToWidth(s string, maxW int) string {
	if lipgloss.Width(s) <= maxW {
		return s
	}
	if maxW <= 3 {
		return ansi.Truncate(s, maxW, "")
	}
	return ansi.Truncate(s, maxW-1, "…")
}

// activityColor is the flash colour for a kind of activity: green for Claude
// working, cyan for everything that happened on disk.
func activityColor(kind activity.Kind) lipgloss.Color {
	if kind == activity.KindClaude {
		return colorClaudeActivity
	}
	return colorActivity
}

func styleAgent(display, name string, activity agent.Activity) string {
	if name == "" {
		return display
	}
	switch activity {
	case agent.ActivityRunning:
		return styleRunning.Render(display)
	case agent.ActivityWaiting:
		return styleWaiting.Render(display)
	default:
		return styleIdle.Render(display)
	}
}

func (m *Model) renderEmptyState() string {
	var b strings.Builder

	// Worktrees exist, they are just all quiet: say so, rather than implying
	// there is nothing to work on.
	if m.familyView != familyAll && len(m.allRows) > 0 {
		b.WriteString(fmt.Sprintf("\n  No %s worktrees to show.\n", m.familyViewLabel()))
		b.WriteString("\n  " + styleDim.Render(fmt.Sprintf("%d hidden · press m to change", len(m.allRows))) + "\n")
		return b.String()
	}
	if m.activeOnly && len(m.allRows) > 0 {
		b.WriteString(fmt.Sprintf("\n  No worktree has been active in the last %s.\n", activity.Linger))
		b.WriteString("\n  " + styleDim.Render(fmt.Sprintf("%d hidden · press f to show all", len(m.allRows))) + "\n")
		return b.String()
	}

	closed := m.register.RecentlyClosed()
	if len(closed) == 0 {
		b.WriteString("\n  No worktrees yet.\n")
		return b.String()
	}

	b.WriteString("\n  No open worktrees.\n")
	b.WriteString("\n  " + styleDim.Render("Recently closed:") + "\n")
	for _, c := range closed {
		b.WriteString("    " + formatClosedEntry(c) + "\n")
	}
	return b.String()
}

func formatClosedEntry(c register.ClosedEntry) string {
	branch := c.Branch
	if branch == "" {
		branch = "(unknown)"
	}
	branchPart := lipgloss.NewStyle().Bold(true).Render(branch)
	meta := styleDim.Render(fmt.Sprintf("%s · %s", reasonLabel(c.Reason), relativeTime(c.ClosedAt)))
	return fmt.Sprintf("%s  %s", branchPart, meta)
}

func reasonLabel(reason string) string {
	switch reason {
	case register.ReasonMerged:
		return "PR merged"
	case register.ReasonDeleted:
		return "deleted"
	case register.ReasonExternal:
		return "removed externally"
	default:
		return "closed"
	}
}

func relativeTime(t time.Time) string {
	if t.IsZero() {
		return "unknown time"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}

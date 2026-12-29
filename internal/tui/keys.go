package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/garber-squared/git-arborist/internal/review"
)

// keyBinding is one row of the `?` overlay.
type keyBinding struct {
	key, desc string
	// sample, when set, is drawn in place of key: a legend row shows the
	// indicator as it appears on a tile. key is its plain text.
	sample string
}

// keySection groups related bindings under a heading in the overlay.
type keySection struct {
	title    string
	bindings []keyBinding
	// legend sections explain tile indicators rather than keys, and size their
	// own first column so a long sample does not widen every section's.
	legend bool
}

// keySections is the keybinding reference shown by `?` — the only place the
// keys are listed, so every new key belongs here.
func keySections() []keySection {
	return []keySection{
		{title: "Navigation", bindings: []keyBinding{
			{key: "←/→", desc: "previous / next tile"},
			{key: "↑/↓", desc: "tile above / below (grid)"},
			{key: "h", desc: "expand tile"},
			{key: "l / esc", desc: "collapse expanded tile"},
			{key: "s", desc: "scope: all / root / submodules"},
			{key: "f", desc: "show active worktrees only"},
			{key: "m", desc: "cycle view: all / family / masters / slaves"},
		}},
		{title: "Selection", bindings: []keyBinding{
			{key: "space", desc: "mark / unmark tile"},
			{key: "a", desc: "mark all / none"},
			{key: "esc", desc: "clear marks"},
		}},
		{title: "Panes", bindings: []keyBinding{
			{key: "enter", desc: "jump to tmux pane"},
			{key: "j / k", desc: "send Down / Up to pane"},
			{key: "e", desc: "send Enter to pane"},
			{key: "t", desc: "send Tab+Enter to pane"},
			{key: "i", desc: "type text into pane(s)"},
			{key: "n", desc: "open pane for worktree"},
			{key: "N", desc: "open panes for all worktrees"},
		}},
		{title: "Worktrees", bindings: []keyBinding{
			{key: "c", desc: "new worktree"},
			{key: "C", desc: "new worktree (watch mode)"},
			{key: "d", desc: "delete worktree (d to confirm)"},
			{key: "D", desc: "force-delete a dirty worktree"},
			{key: "g", desc: "git status overlay (colored)"},
			{key: "o", desc: "open PR in browser"},
			{key: "I", desc: "open issue in browser"},
			{key: "R", desc: "paste open AI review comments to agent"},
			{key: "P", desc: "sub's to parent agent / all subs'"},
			{key: "w", desc: "Copilot monitor on / off (marked)"},
			{key: "W", desc: "same, and send new comments on (R / P)"},
		}},
		{title: "Copilot monitor (w)", bindings: copilotLegend(), legend: true},
		{title: "General", bindings: []keyBinding{
			{key: "r", desc: "refresh tiles from git worktree list"},
			{key: "?", desc: "toggle this help"},
			{key: "q", desc: "quit (also ctrl+c)"},
		}},
	}
}

var (
	styleKeysBox     = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("4")).Padding(1, 2)
	styleKeysHeading = lipgloss.NewStyle().Foreground(lipgloss.Color("4")).Bold(true)
	styleKeysKey     = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
)

// keysCTA is the header badge pointing at the overlay, which replaced the
// footer's key hints.
const keysCTA = " ? keybindings "

// refreshCTA is the header's refresh button. Tiles do not follow worktrees
// added or removed outside arborist, so the way to update them stays in sight.
const refreshCTA = " r refresh "

var styleKeysCTA = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#000000")).Background(lipgloss.Color("#ffd700"))

// renderTitle lays out the dashboard's title line: the title, then the
// keybinding CTA right after it, then the refresh button when it fits.
func (m *Model) renderTitle(title string) string {
	line := title + "  " + styleKeysCTA.Render(keysCTA)
	if withRefresh := line + " " + styleKeysCTA.Render(refreshCTA); lipgloss.Width(withRefresh) <= m.width {
		return withRefresh
	}
	return line
}

// renderSection renders one section as a heading over aligned key/desc rows.
func renderSection(s keySection, keyW int) string {
	if s.legend {
		keyW = 0
		for _, kb := range s.bindings {
			keyW = max(keyW, lipgloss.Width(kb.key))
		}
	}
	lines := []string{styleKeysHeading.Render(s.title)}
	for _, kb := range s.bindings {
		pad := strings.Repeat(" ", keyW-lipgloss.Width(kb.key))
		key := styleKeysKey.Render(kb.key + pad)
		if kb.sample != "" {
			key = kb.sample + pad
		}
		lines = append(lines, key+"  "+kb.desc)
	}
	return strings.Join(lines, "\n")
}

// keysLayout is one arrangement of the overlay; renderKeysView tries them
// from roomiest to tightest.
type keysLayout struct {
	cols    int
	compact bool // no padding and no blank lines, to save rows
}

var keysLayouts = []keysLayout{{1, false}, {2, false}, {3, false}, {1, true}, {2, true}, {3, true}}

// renderKeysView renders the keybinding overlay centred on screen, in the
// roomiest layout that fits the terminal. When even the tightest does not fit,
// the body scrolls with j/k — so no binding is ever cut off unreachably.
func (m *Model) renderKeysView() string {
	sections := keySections()
	keyW := 0
	for _, s := range sections {
		if s.legend {
			continue
		}
		for _, kb := range s.bindings {
			keyW = max(keyW, lipgloss.Width(kb.key))
		}
	}
	rendered := make([]string, len(sections))
	for i, s := range sections {
		rendered[i] = renderSection(s, keyW)
	}

	place := func(box string) string {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
	}
	for _, l := range keysLayouts {
		box := renderKeysBox(keysBody(rendered, l), l, "? / esc / q: close")
		if lipgloss.Width(box) <= m.width && lipgloss.Height(box) <= m.height {
			m.overlayScroll = 0
			return place(box)
		}
	}

	// Scroll the widest compact layout that still fits across.
	cols := 1
	for c := 3; c > 1; c-- {
		if lipgloss.Width(renderKeysBox(keysBody(rendered, keysLayout{c, true}), keysLayout{1, true}, "")) <= m.width {
			cols = c
			break
		}
	}
	lines := strings.Split(keysBody(rendered, keysLayout{cols, true}), "\n")
	return place(m.renderScrollBox("Keybindings", lines, "? / esc / q: close"))
}

// keysBody arranges the rendered sections into l.cols columns, splitting
// where each column holds about the same number of lines.
func keysBody(rendered []string, l keysLayout) string {
	sep := "\n\n"
	if l.compact {
		sep = "\n"
	}
	total := 0
	for _, r := range rendered {
		total += lipgloss.Height(r)
	}
	cols := make([][]string, l.cols)
	before := 0
	for _, r := range rendered {
		c := min(l.cols-1, before*l.cols/total)
		cols[c] = append(cols[c], r)
		before += lipgloss.Height(r)
	}
	var joined []string
	for i, c := range cols {
		if len(c) == 0 {
			continue
		}
		if i > 0 {
			joined = append(joined, "    ")
		}
		joined = append(joined, strings.Join(c, sep))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, joined...)
}

// renderKeysBox frames a body with the overlay's title and footer.
func renderKeysBox(body string, l keysLayout, footer string) string {
	title := styleKeysHeading.Render("Keybindings")
	if footer != "" {
		footer = styleDim.Render(footer)
	}
	if l.compact {
		return styleKeysBox.Padding(0, 1).Render(title + "\n" + body + "\n" + footer)
	}
	return styleKeysBox.Render(title + "\n\n" + body + "\n\n" + footer)
}

// copilotLegend explains the Copilot monitor's tile indicators, drawn by the
// functions the tiles use.
func copilotLegend() []keyBinding {
	row := func(st *review.CopilotStatus, desc string) keyBinding {
		sample := copilotStateBadge(st)
		return keyBinding{key: ansi.Strip(sample), desc: desc, sample: sample}
	}
	todo := copilotTodoBadge("N")
	return []keyBinding{
		row(nil, "watched; no open PR or no poll yet"),
		row(&review.CopilotStatus{State: review.CopilotNone}, "Copilot never asked to review"),
		row(&review.CopilotStatus{State: review.CopilotPending}, "waiting for Copilot's review"),
		row(&review.CopilotStatus{State: review.CopilotDone}, "reviewed the latest commit"),
		row(&review.CopilotStatus{State: review.CopilotStale}, "reviewed an older commit"),
		{key: ansi.Strip(todo), desc: "N comments to answer (before branch)", sample: todo},
		{key: ansi.Strip(copilotAutoMark), desc: "after state: W sends them to an agent", sample: copilotAutoMark},
		{key: "42s", desc: "until the next check (every 60s)", sample: styleDim.Render("42s")},
	}
}

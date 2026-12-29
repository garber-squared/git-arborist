package tui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/garber-squared/git-arborist/internal/activity"
	"github.com/garber-squared/git-arborist/internal/agent"
	"github.com/garber-squared/git-arborist/internal/docker"
	"github.com/garber-squared/git-arborist/internal/gitstatus"
	"github.com/garber-squared/git-arborist/internal/port"
	"github.com/garber-squared/git-arborist/internal/pr"
	"github.com/garber-squared/git-arborist/internal/register"
	"github.com/garber-squared/git-arborist/internal/selfupdate"
	"github.com/garber-squared/git-arborist/internal/tmux"
	"github.com/garber-squared/git-arborist/internal/watcher"
	"github.com/garber-squared/git-arborist/internal/worktree"
)

// refreshMsg triggers a full data refresh.
type refreshMsg struct{}

// prFetchedMsg carries the PR lookup for a single worktree, fetched in the
// background so the dashboard can render tiles before the (network-bound)
// GitHub queries complete.
type prFetchedMsg struct {
	wt worktree.Worktree
	pr *pr.PullRequest
	// parent is the issue the branch's issue is a sub-issue of (0 = none);
	// parentOK is false when that lookup failed and parent means nothing.
	parent   int
	parentOK bool
	// issue is the worktree's issue as resolved by worktreeIssue, 0 when none.
	issue int
	// issueOverride reports that issue came from the arborist-issue config.
	issueOverride bool
	// keep protects the worktree from teardown if its PR is merged: the lookup
	// was not asked for by the user (see applyWorktrees).
	keep bool
}

// fetchPRCmd looks up the PR for a worktree off the main update loop, along
// with the parent of the branch's issue, which is what ties a sub-issue's
// worktree to the worktree of the issue it belongs to. A branch's
// arborist-parent config names that parent directly and skips the lookup.
func fetchPRCmd(wt worktree.Worktree) tea.Cmd {
	return func() tea.Msg {
		msg := prFetchedMsg{wt: wt, pr: pr.Fetch(wt.Path)}
		msg.issue, msg.issueOverride = worktreeIssue(wt, msg.pr)
		if n := branchParent(wt); n != 0 {
			msg.parent, msg.parentOK = n, true
		} else if msg.issue != 0 {
			msg.parent, msg.parentOK = pr.ParentIssue(wt.Path, strconv.Itoa(msg.issue))
		} else {
			msg.parentOK = true
		}
		return msg
	}
}

// agentTickMsg triggers a periodic agent detection refresh.
type agentTickMsg struct{}

// paneTickMsg triggers a periodic pane content refresh.
type paneTickMsg struct{}

func agentTickCmd() tea.Cmd {
	return tea.Tick(3*time.Second, func(time.Time) tea.Msg {
		return agentTickMsg{}
	})
}

// flashTickMsg drives the border flash on active tiles and re-evaluates the
// active-only filter, so a worktree appears or disappears within one tick of
// starting or stopping work.
type flashTickMsg struct{}

// flashInterval is the flash's half-period: the border alternates on every tick.
const flashInterval = 500 * time.Millisecond

func flashTickCmd() tea.Cmd {
	return tea.Tick(flashInterval, func(time.Time) tea.Msg {
		return flashTickMsg{}
	})
}

func paneTickCmd() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg {
		return paneTickMsg{}
	})
}

// paneRefreshMsg triggers a one-shot refresh of the focused pane (unlike
// paneTickMsg it does not re-arm a recurring tick).
type paneRefreshMsg struct{}

// paneRefreshCmd re-captures the focused pane shortly after keys are sent to
// it, so the tile reflects the send immediately instead of waiting for the
// next 2s tick. The small delay gives the pane's program time to redraw.
func paneRefreshCmd() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg {
		return paneRefreshMsg{}
	})
}

// selfUpdatedMsg reports the startup self-update of arborist's own checkout.
type selfUpdatedMsg struct {
	summary string
	err     error
}

// selfUpdateCmd pulls and rebuilds arborist's own checkout off the main update
// loop (it is network-bound). A binary outside a checkout skips it.
func selfUpdateCmd() tea.Cmd {
	dir, ok := selfupdate.SourceDir()
	if !ok {
		return nil
	}
	return func() tea.Msg {
		summary, err := selfupdate.Run(dir)
		return selfUpdatedMsg{summary: summary, err: err}
	}
}

// Init initializes the model.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(
		func() tea.Msg { return refreshMsg{} },
		agentTickCmd(),
		paneTickCmd(),
		flashTickCmd(),
		m.scheduleCopilotTick(),
		briefTickCmd(),
		selfUpdateCmd(),
	)
}

// Update handles messages.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.input.Width = max(20, m.width-10)
		m.create.input.Width = m.createInputWidth()

	case tea.KeyMsg:
		return m.handleKey(msg)

	case refreshMsg:
		return m, m.refreshAll(false)

	case watcher.WorktreesChangedMsg:
		return m, listWorktreesCmd(m.repoRoot, 0)

	case worktreesListedMsg:
		return m, m.applyWorktrees(msg)

	case prFetchedMsg:
		return m, m.applyPR(msg)

	case copilotTickMsg:
		return m, tea.Batch(m.pollAllCopilot(), m.scheduleCopilotTick())

	case copilotPolledMsg:
		return m, m.applyCopilot(msg)

	case briefTickMsg:
		return m, tea.Batch(m.fetchBriefs(true), briefTickCmd())

	case briefFetchedMsg:
		m.applyBrief(msg)

	case selfUpdatedMsg:
		if msg.err != nil {
			m.message = fmt.Sprintf("self-update failed: %v", msg.err)
		} else if msg.summary != "" {
			m.message = msg.summary
		}

	case agentTickMsg:
		m.markGone()
		m.refreshAgents()
		// An agent that just left its pane hands the tile to the brief.
		return m, tea.Batch(m.fetchBriefs(false), agentTickCmd())

	case paneTickMsg:
		m.refreshPaneContent()
		return m, paneTickCmd()

	case flashTickMsg:
		m.flashOn = !m.flashOn
		// Activity expires with time rather than with an event, so the filter
		// has to be re-evaluated on a tick.
		m.applyFilter()
		return m, flashTickCmd()

	case paneRefreshMsg:
		m.refreshSentPanes()

	case createCandidatesMsg:
		m.applyCandidates(msg)

	case worktreeCreatedMsg:
		return m, m.applyCreated(msg)

	case reviewSentMsg:
		return m, m.applyReviewSent(msg)

	case watcher.FileChangedMsg:
		m.recordChange(msg)
	}

	return m, nil
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// The create-worktree picker is modal: it owns every key until a worktree
	// is created or the flow is cancelled.
	if m.create.active {
		return m.handleCreateKey(msg)
	}

	// Insert mode captures every key until the text is sent or cancelled.
	// Up/down move a selection through the (fuzzy-filtered) history list
	// rendered above the input; enter sends the selection if there is one,
	// otherwise the typed text. Tab completes the input from history.
	if m.inserting {
		switch msg.String() {
		case "tab":
			if text := m.historyCompletion(); text != "" {
				m.input.SetValue(text)
				m.input.CursorEnd()
				m.histSel = -1
			}
			return m, nil
		case "enter":
			text := m.input.Value()
			if filtered := m.filteredHistory(); m.histSel >= 0 && m.histSel < len(filtered) {
				text = filtered[m.histSel]
			}
			m.inserting = false
			m.histSel = -1
			m.input.Blur()
			if text == "" {
				return m, nil
			}
			targets := m.insertTargets()
			if len(targets) == 0 {
				return m, nil
			}
			var sent, failed []string
			for _, row := range targets {
				if row.PaneTarget == "" {
					failed = append(failed, row.Worktree.Branch)
					continue
				}
				if err := tmux.SendText(row.PaneTarget, text); err != nil {
					failed = append(failed, row.Worktree.Branch)
					continue
				}
				sent = append(sent, row.Worktree.Branch)
			}
			if len(sent) == 0 {
				m.message = fmt.Sprintf("send failed for %s", strings.Join(failed, ", "))
				return m, nil
			}
			m.history = appendHistory(m.history, text)
			saveHistory(m.histFile, m.history)
			m.message = fmt.Sprintf("Sent text to %s", strings.Join(sent, ", "))
			if len(failed) > 0 {
				m.message += fmt.Sprintf(" (no pane: %s)", strings.Join(failed, ", "))
			}
			return m, paneRefreshCmd()
		case "esc":
			m.inserting = false
			m.histSel = -1
			m.input.Blur()
			return m, nil
		case "up":
			if filtered := m.filteredHistory(); len(filtered) > 0 {
				if m.histSel == -1 {
					m.histSel = len(filtered) - 1
				} else if m.histSel > 0 {
					m.histSel--
				}
			}
			return m, nil
		case "down":
			if m.histSel >= 0 {
				m.histSel++
				if m.histSel >= len(m.filteredHistory()) {
					m.histSel = -1
				}
			}
			return m, nil
		}
		// Typing changes the filter, so any prior selection no longer points
		// at what the user saw — drop it.
		before := m.input.Value()
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		if m.input.Value() != before {
			m.histSel = -1
		}
		return m, cmd
	}

	// The keybinding overlay swallows keys until it is closed; ctrl+c still
	// quits.
	if m.showKeys {
		switch msg.String() {
		case "?", "esc", "q":
			m.showKeys = false
			return m, nil
		case "j", "down":
			m.overlayScroll++ // clamped when rendered
			return m, nil
		case "k", "up":
			m.overlayScroll = max(0, m.overlayScroll-1)
			return m, nil
		case "ctrl+c":
			m.showKeys = false
		default:
			return m, nil
		}
	}

	// The `g` git status overlay behaves the same way.
	if m.gitStatus != nil {
		switch msg.String() {
		case "g", "esc", "q":
			m.gitStatus = nil
			return m, nil
		case "j", "down":
			m.overlayScroll++
			return m, nil
		case "k", "up":
			m.overlayScroll = max(0, m.overlayScroll-1)
			return m, nil
		case "ctrl+c":
			m.gitStatus = nil
		default:
			return m, nil
		}
	}

	// Handle confirmation state first
	if m.confirming {
		if msg.String() == "d" {
			m.confirming = false
			return m.deleteRow(false)
		}
		m.confirming = false
		m.message = ""
		return m, nil
	}

	// A dirty worktree needs a second, explicit confirmation before its
	// uncommitted work is thrown away.
	if m.forceConfirming {
		m.forceConfirming = false
		if msg.String() == "D" {
			return m.deleteRow(true)
		}
		m.message = ""
		return m, nil
	}

	// Handle expanded overlay state
	if m.expanded {
		switch msg.String() {
		case "l", "esc":
			// Return to the normal pane view.
			m.expanded = false
			return m, nil
		case "j":
			return m, m.sendToPane("Down")
		case "k":
			return m, m.sendToPane("Up")
		case "left", "right", "up", "down", "h", "d", "s", "n", "N", " ", "a", "f", "m":
			return m, nil
		case "q", "ctrl+c":
			m.expanded = false
			// fall through to normal handling
		case "enter", "o":
			m.expanded = false
			// fall through to normal handling
		}
	}

	if m.blockedByGone(msg.String()) {
		return m, nil
	}

	switch {
	case msg.String() == "q" || msg.String() == "ctrl+c":
		m.saveState()
		if m.watcher != nil {
			m.watcher.Close()
		}
		return m, tea.Quit

	case msg.String() == "?":
		m.showKeys = true
		m.overlayScroll = 0

	case msg.String() == "h":
		m.expanded = true

	case msg.String() == "l":
		// l is reserved for returning to the normal pane view; in the normal
		// view (not expanded) it is a no-op.

	case msg.String() == "left":
		if m.cursorIdx > 0 {
			m.cursorIdx--
		}
		m.ensureCursorVisible()

	case msg.String() == "right":
		if m.cursorIdx < len(m.rows)-1 {
			m.cursorIdx++
		}
		m.ensureCursorVisible()

	case msg.String() == "down":
		if m.visibleCols > 0 && m.gridRows > 1 {
			col := m.cursorIdx % m.visibleCols
			row := m.cursorIdx / m.visibleCols
			if row+1 < m.gridRows {
				target := (row+1)*m.visibleCols + col
				if target >= len(m.rows) {
					target = len(m.rows) - 1
				}
				m.cursorIdx = target
				m.ensureCursorVisible()
			}
		}

	case msg.String() == "up":
		if m.visibleCols > 0 && m.gridRows > 1 {
			col := m.cursorIdx % m.visibleCols
			row := m.cursorIdx / m.visibleCols
			if row > 0 {
				m.cursorIdx = (row-1)*m.visibleCols + col
				m.ensureCursorVisible()
			}
		}

	case msg.String() == "j":
		return m, m.sendToPane("Down")

	case msg.String() == "k":
		return m, m.sendToPane("Up")

	case msg.String() == "r":
		return m, m.refresh()

	case msg.String() == "f":
		m.activeOnly = !m.activeOnly
		m.applyFilter()
		m.saveState()
		if m.activeOnly {
			m.message = fmt.Sprintf("Active only: showing %d of %d worktrees", len(m.rows), len(m.allRows))
		} else {
			m.message = "Showing all worktrees"
		}

	case msg.String() == "w":
		return m, m.toggleCopilotWatch(false)

	case msg.String() == "W":
		return m, m.toggleCopilotWatch(true)

	case msg.String() == "m":
		m.cycleFamilyView()
		m.applyFilter()
		m.saveState()
		if m.familyView == familyAll {
			m.message = "Showing all worktrees"
		} else {
			m.message = fmt.Sprintf("Showing %s: %d of %d worktrees", m.familyViewLabel(), len(m.rows), len(m.allRows))
		}

	case msg.String() == "s":
		switch m.scope {
		case ScopeAll:
			m.scope = ScopeRoot
		case ScopeRoot:
			m.scope = ScopeSubmodules
		default:
			m.scope = ScopeAll
		}
		// Keep the focused worktree selected across the toggle when it
		// survives the new scope; otherwise clamp to a valid tile.
		var focused string
		if m.cursorIdx < len(m.rows) {
			focused = m.rows[m.cursorIdx].Worktree.Path
		}
		cmd := m.refreshAll(true)
		m.cursorIdx = 0
		for i, row := range m.rows {
			if row.Worktree.Path == focused {
				m.cursorIdx = i
				break
			}
		}
		m.ensureCursorVisible()
		m.saveState()
		m.message = fmt.Sprintf("Scope: %s", m.scope)
		return m, cmd

	case msg.String() == "e":
		if m.cursorIdx < len(m.rows) {
			row := m.rows[m.cursorIdx]
			if row.PaneTarget != "" {
				if err := tmux.SendKeys(row.PaneTarget, "Enter"); err != nil {
					m.message = fmt.Sprintf("send-keys failed: %v", err)
				} else {
					m.message = fmt.Sprintf("Sent Enter to %s", row.Worktree.Branch)
					return m, paneRefreshCmd()
				}
			} else {
				m.message = "No tmux pane found for this worktree"
			}
		}

	case msg.String() == "t":
		if m.cursorIdx < len(m.rows) {
			row := m.rows[m.cursorIdx]
			if row.PaneTarget != "" {
				if err := tmux.SendKeys(row.PaneTarget, "Tab", "Enter"); err != nil {
					m.message = fmt.Sprintf("send-keys failed: %v", err)
				} else {
					m.message = fmt.Sprintf("Sent Tab+Enter to %s", row.Worktree.Branch)
					return m, paneRefreshCmd()
				}
			} else {
				m.message = "No tmux pane found for this worktree"
			}
		}

	case msg.String() == "i":
		targets := m.insertTargets()
		if len(targets) == 0 {
			break
		}
		hasPane := false
		for _, row := range targets {
			if row.PaneTarget != "" {
				hasPane = true
				break
			}
		}
		if !hasPane {
			m.message = "No tmux pane found for this worktree"
			break
		}
		m.inserting = true
		m.histSel = -1
		m.message = ""
		m.input.SetValue("")
		m.input.Width = max(20, m.width-10)
		return m, m.input.Focus()

	case msg.String() == " ":
		if m.cursorIdx < len(m.rows) {
			path := m.rows[m.cursorIdx].Worktree.Path
			if m.selected[path] {
				delete(m.selected, path)
			} else {
				m.selected[path] = true
			}
			m.message = m.selectionMessage()
		}

	case msg.String() == "a":
		if len(m.rows) > 0 && len(m.selected) == len(m.rows) {
			m.clearSelection()
		} else {
			for _, row := range m.rows {
				m.selected[row.Worktree.Path] = true
			}
			m.message = m.selectionMessage()
		}

	case msg.String() == "esc":
		m.clearSelection()

	case msg.String() == "n":
		if m.cursorIdx < len(m.rows) {
			row := m.rows[m.cursorIdx]
			if row.PaneTarget != "" {
				m.message = fmt.Sprintf("tmux pane already exists for '%s'", row.Worktree.Branch)
			} else {
				// `n` and `N` are deliberate keypresses, so they run the
				// repo's setup command like `c` does. refreshAll's window
				// creation stays plain: it fires for every pane-less worktree
				// on every refresh, so setup there would re-run installs and
				// relaunch agents unprompted.
				setup := worktree.WindowCommand(row.Worktree, worktree.ModeWork)
				if err := tmux.NewWindowWithCommand(row.Worktree.Path, row.Worktree.Branch, setup, windowEnv(row.Worktree)...); err != nil {
					m.message = fmt.Sprintf("tmux new-window failed: %v", err)
				} else {
					m.message = fmt.Sprintf("Created tmux window for '%s'", row.Worktree.Branch)
					if setup != "" {
						m.message += " · running setup command"
					}
					m.refreshPaneTargets()
					m.refreshPaneContent()
				}
			}
		}

	case msg.String() == "N":
		var created, failed, withSetup int
		for _, row := range m.rows {
			if row.PaneTarget != "" || row.Gone {
				continue
			}
			setup := worktree.WindowCommand(row.Worktree, worktree.ModeWork)
			if err := tmux.NewWindowWithCommand(row.Worktree.Path, row.Worktree.Branch, setup, windowEnv(row.Worktree)...); err != nil {
				failed++
			} else {
				created++
				if setup != "" {
					withSetup++
				}
			}
		}
		m.refreshPaneTargets()
		m.refreshPaneContent()
		switch {
		case failed > 0 && created > 0:
			m.message = fmt.Sprintf("Created %d tmux windows (%d failed)", created, failed)
		case failed > 0:
			m.message = fmt.Sprintf("Failed to create %d tmux windows", failed)
		case created == 0:
			m.message = "All worktrees already have tmux windows"
		default:
			m.message = fmt.Sprintf("Created %d tmux windows", created)
		}
		if withSetup > 0 {
			m.message += fmt.Sprintf(" · running setup in %d", withSetup)
		}

	case msg.String() == "enter":
		if m.cursorIdx < len(m.rows) {
			row := m.rows[m.cursorIdx]
			if row.PaneTarget != "" {
				err := tmux.JumpToPane(row.PaneTarget)
				if err != nil {
					m.message = fmt.Sprintf("tmux jump failed: %v", err)
				}
			} else {
				err := tmux.FindWindowByPath(row.Worktree.Path)
				if err != nil {
					m.message = fmt.Sprintf("tmux: %v", err)
				}
			}
		}

	case msg.String() == "o":
		if m.cursorIdx < len(m.rows) {
			row := m.rows[m.cursorIdx]
			if row.PR != nil {
				_ = pr.OpenInBrowser(row.Worktree.Path)
			} else {
				m.message = "No PR for this branch"
			}
		}

	case msg.String() == "I":
		if m.cursorIdx < len(m.rows) {
			row := m.rows[m.cursorIdx]
			num := pr.IssueNumberFromBranch(row.Worktree.Branch)
			if n := rowIssue(row); n != 0 {
				num = strconv.Itoa(n)
			}
			if num == "" {
				m.message = fmt.Sprintf("No issue number in branch name '%s'", row.Worktree.Branch)
			} else if err := pr.OpenIssueInBrowser(row.Worktree.Path, num); err != nil {
				m.message = fmt.Sprintf("gh issue view %s failed: %v", num, err)
			}
		}

	case msg.String() == "g":
		m.openGitStatus()

	case msg.String() == "R":
		return m, m.sendReviewComments(false)

	case msg.String() == "P":
		return m, m.sendReviewComments(true)

	case msg.String() == "c":
		return m, m.openCreate(worktree.ModeWork)

	case msg.String() == "C":
		// Watch mode: set the worktree up, then watch its git status instead
		// of starting an agent in it.
		return m, m.openCreate(worktree.ModeWatch)

	case msg.String() == "d":
		if m.cursorIdx < len(m.rows) {
			m.confirming = true
			m.message = fmt.Sprintf("Delete worktree '%s'? Press d to confirm, any other key to cancel", m.rows[m.cursorIdx].Worktree.Branch)
		}
	}
	return m, nil
}

// sendToPane forwards a tmux key name (e.g. "Down", "Up") to the focused
// worktree's tmux pane so the user can drive an agent's option list from the
// dashboard. On success it returns a command that re-captures the pane.
func (m *Model) sendToPane(key string) tea.Cmd {
	if m.cursorIdx >= len(m.rows) {
		return nil
	}
	row := m.rows[m.cursorIdx]
	if row.PaneTarget == "" {
		m.message = "No tmux pane found for this worktree"
		return nil
	}
	if err := tmux.SendKeys(row.PaneTarget, key); err != nil {
		m.message = fmt.Sprintf("send-keys failed: %v", err)
		return nil
	}
	m.message = fmt.Sprintf("Sent %s to %s", key, row.Worktree.Branch)
	return paneRefreshCmd()
}

// selectedRows returns the marked tiles in display order, or nil when nothing
// is marked.
func (m *Model) selectedRows() []Row {
	if len(m.selected) == 0 {
		return nil
	}
	var out []Row
	for _, row := range m.rows {
		if m.selected[row.Worktree.Path] {
			out = append(out, row)
		}
	}
	return out
}

// insertTargets returns the rows insert mode sends to: every marked tile when
// there is a selection, otherwise just the focused tile. The expanded view
// always acts on the single tile it is showing.
func (m *Model) insertTargets() []Row {
	if !m.expanded {
		if rows := m.selectedRows(); len(rows) > 0 {
			return rows
		}
	}
	if m.cursorIdx < len(m.rows) {
		return []Row{m.rows[m.cursorIdx]}
	}
	return nil
}

func (m *Model) clearSelection() {
	if len(m.selected) == 0 {
		return
	}
	m.selected = make(map[string]bool)
	m.message = "Selection cleared"
}

func (m *Model) selectionMessage() string {
	switch n := len(m.selected); n {
	case 0:
		return "Selection cleared"
	case 1:
		return "1 tile selected"
	default:
		return fmt.Sprintf("%d tiles selected", n)
	}
}

// pruneSelection drops marks for worktrees that no longer exist, so a scope
// change or a removed worktree can't leave a phantom selection behind. It reads
// allRows rather than the displayed rows: a tile hidden by the active-only
// filter is still there, and hiding it must not silently unmark it.
func (m *Model) pruneSelection() {
	if len(m.selected) == 0 {
		return
	}
	visible := make(map[string]bool, len(m.allRows))
	for _, row := range m.allRows {
		visible[row.Worktree.Path] = true
	}
	for path := range m.selected {
		if !visible[path] {
			delete(m.selected, path)
		}
	}
}

// refreshSentPanes re-captures the panes a send could have touched: the
// focused row's plus every marked row's, so a fan-out send updates each tile
// rather than only the one under the cursor.
func (m *Model) refreshSentPanes() {
	sent := make(map[string]bool, len(m.selected)+1)
	for i, row := range m.rows {
		if i == m.cursorIdx || m.selected[row.Worktree.Path] {
			sent[row.Worktree.Path] = true
		}
	}
	for i, row := range m.allRows {
		if row.PaneTarget == "" || !sent[row.Worktree.Path] {
			continue
		}
		m.allRows[i].PaneContent = tmux.CapturePaneContent(row.PaneTarget)
	}
	m.applyFilter()
}

// refresh is the on-demand refresh (r): it reconciles the tiles with the
// current `git worktree list` and says what changed. It is the only thing that
// clears the tiles of deleted worktrees (see gone.go).
func (m *Model) refresh() tea.Cmd {
	before, focused := m.allRows, m.focusedPath()
	m.message = ""
	cmd := m.refreshAll(false)
	if m.message != "" {
		return cmd // discovery failed; the tiles are unchanged
	}
	added, removed := diffRows(before, m.allRows)
	for _, row := range removed {
		m.unwatchCopilot(row.Worktree.Path)
		m.activity.Forget(row.Worktree.Path)
		if row.Worktree.Path == focused {
			// Don't leave a different worktree expanded in its place.
			m.expanded = false
		}
	}
	m.message = refreshSummary(added, removed, len(m.allRows))
	return cmd
}

// diffRows returns the rows only in after and the rows only in before, matched
// by worktree path.
func diffRows(before, after []Row) (added, removed []Row) {
	missingFrom := func(rows, other []Row) []Row {
		paths := make(map[string]bool, len(other))
		for _, row := range other {
			paths[row.Worktree.Path] = true
		}
		var out []Row
		for _, row := range rows {
			if !paths[row.Worktree.Path] {
				out = append(out, row)
			}
		}
		return out
	}
	return missingFrom(after, before), missingFrom(before, after)
}

// rowNames lists rows by branch, or by directory for a detached HEAD.
func rowNames(rows []Row) string {
	var out []string
	for _, row := range rows {
		name := row.Worktree.Branch
		if name == "" {
			name = filepath.Base(row.Worktree.Path)
		}
		out = append(out, name)
	}
	return strings.Join(out, ", ")
}

// refreshSummary is the status message after r. It always says something, so a
// refresh that found no change is not mistaken for a key that did nothing.
func refreshSummary(added, removed []Row, total int) string {
	msg := fmt.Sprintf("Refreshed: %d worktrees", total)
	if total == 1 {
		msg = "Refreshed: 1 worktree"
	}
	if len(added) == 0 && len(removed) == 0 {
		return msg + ", none added or removed"
	}
	if len(removed) > 0 {
		msg += " · removed " + rowNames(removed)
	}
	if len(added) > 0 {
		msg += " · added " + rowNames(added)
	}
	return msg
}

// refreshAll rediscovers worktrees and repopulates the dashboard. Fast, local
// data (git status, agent state) is gathered synchronously so tiles render
// immediately; the network-bound PR lookups run in the background via the
// returned command, and merged/closed worktrees are pruned when those return
// (see applyPR).
//
// keepGone keeps the tiles of worktrees that no longer exist, veiled; without
// it (r) they are dropped.
func (m *Model) refreshAll(keepGone bool) tea.Cmd {
	worktrees, err := worktree.DiscoverAll(m.repoRoot)
	if err != nil {
		m.message = fmt.Sprintf("discovery error: %v", err)
		return nil
	}

	// Carry over already-known data so a refresh doesn't blank the PR
	// badges until the background lookups return.
	prevRow := make(map[string]Row, len(m.allRows))
	for _, row := range m.allRows {
		prevRow[row.Worktree.Path] = row
	}

	// One registry read per repository, shared by the rows below: the port is
	// display data, so a refresh must not re-read it per worktree.
	ports := make(map[string]*port.Registry)
	for _, wt := range worktrees {
		if _, ok := ports[wt.RepoRoot]; !ok {
			ports[wt.RepoRoot] = port.Load(wt.RepoRoot)
		}
	}

	// Gather fast, local data in parallel. The PR lookup is network-bound and
	// deferred to the background command below.
	allRows := make([]Row, len(worktrees))
	var wg sync.WaitGroup
	for i, wt := range worktrees {
		wg.Add(1)
		go func(i int, wt worktree.Worktree) {
			defer wg.Done()
			allRows[i] = loadRow(wt, prevRow[wt.Path], ports[wt.RepoRoot].Port(wt.Path))
		}(i, wt)
	}
	wg.Wait()

	// Skip main worktrees; record bookkeeping and apply the scope filter for
	// display. Every non-main worktree gets a background PR lookup so that
	// merged/closed ones are pruned even when hidden by the current scope.
	currentPaths := make(map[string]bool)
	var rows []Row
	var cmds []tea.Cmd
	for _, row := range allRows {
		if row.Worktree.IsMain {
			continue // skip main worktrees (superproject root + submodule git dirs)
		}
		cmds = append(cmds, fetchPRCmd(row.Worktree))
		currentPaths[row.Worktree.Path] = true
		m.register.RecordOpen(row.Worktree.Path, row.Worktree.Branch)
		// Bookkeeping above tracks every live worktree so close-detection
		// stays accurate; the scope filter only affects what is displayed.
		if m.inScope(row.Worktree) {
			rows = append(rows, row)
		}
	}
	rows = append(rows, m.goneRows(currentPaths, keepGone)...)
	m.register.Reconcile(currentPaths)
	_ = m.register.Save()
	m.allRows = rows
	m.pruneSelection()
	m.applyFilter()

	if !m.restored {
		m.restored = true
		matched := false
		if m.focusPath != "" {
			fp := strings.TrimRight(m.focusPath, "/")
			for i, row := range m.rows {
				wtp := strings.TrimRight(row.Worktree.Path, "/")
				if fp == wtp || strings.HasPrefix(fp, wtp+"/") {
					m.cursorIdx = i
					m.ensureCursorVisible()
					matched = true
					break
				}
			}
		}
		if !matched {
			if saved := loadState(m.stateFile).cursorPath; saved != "" {
				for i, row := range m.rows {
					if row.Worktree.Path == saved {
						m.cursorIdx = i
						m.ensureCursorVisible()
						break
					}
				}
			}
		}
	}

	m.refreshAgents()
	m.refreshPaneTargets()
	for _, row := range m.allRows {
		if row.PaneTarget == "" && !row.Gone {
			_ = tmux.NewWindow(row.Worktree.Path, row.Worktree.Branch)
		}
	}
	m.refreshPaneTargets()
	m.refreshPaneContent()

	// Set up file watchers. Every worktree in scope is watched, including the
	// ones the active-only filter is hiding: a hidden worktree has to be able to
	// announce that work started in it, or it could never come back on screen.
	if m.watcher != nil {
		m.watcher.Close()
	}
	if m.sendFn != nil {
		w, err := watcher.New(m.sendFn)
		if err == nil {
			m.watcher = w
			var roots []string
			for _, wt := range worktrees {
				if wt.IsMain {
					roots = append(roots, wt.RepoRoot)
				}
			}
			w.WatchRepos(roots)
			targets := make([]watcher.Target, 0, len(m.allRows))
			for _, row := range m.allRows {
				if row.Gone {
					continue
				}
				targets = append(targets, watcher.Target{
					Path:   row.Worktree.Path,
					Branch: row.Worktree.Branch,
				})
			}
			w.WatchAll(targets)
			// Catch a worktree added after the listing above but before the
			// watch was in place.
			cmds = append(cmds, listWorktreesCmd(m.repoRoot, 0))
		}
	}

	return tea.Batch(cmds...)
}

// applyPR records a background PR lookup on the matching tile. A merged PR
// means the branch is done: its tmux window, containers, and worktree are
// torn down; the tile stays, veiled, until r clears it. A PR closed without
// merging is left alone — the work usually still lives on the branch.
//
// An open PR whose Copilot review has not been polled yet (or whose PR number
// changed) is polled now rather than at the next 60s tick.
func (m *Model) applyPR(msg prFetchedMsg) tea.Cmd {
	wt, p := msg.wt, msg.pr
	if p != nil && p.State == "MERGED" && msg.keep {
		m.announce(fmt.Sprintf("PR #%d of '%s' is already merged: the next refresh (r) will delete this worktree", p.Number, wt.Branch))
	} else if p != nil && p.State == "MERGED" {
		var st *agent.State
		for i := range m.allRows {
			if m.allRows[i].Worktree.Path == wt.Path {
				st = m.allRows[i].AgentState
				break
			}
		}
		if st != nil && st.TMUX.Session != "" {
			_ = tmux.KillWindow(st.TMUX.Session, st.TMUX.Window)
		} else {
			_ = tmux.KillWindowByPath(wt.Path)
		}
		_ = docker.RemoveContainersForWorktree(wt.Path)
		_ = worktree.ForceRemove(wt)
		// The containers holding this port are gone, so it can be reused.
		_ = port.Load(wt.RepoRoot).Release(wt.Path)
		m.register.RecordClose(wt.Path, wt.Branch, register.ReasonMerged)
		_ = m.register.Save()
		for i := range m.allRows {
			if m.allRows[i].Worktree.Path == wt.Path {
				m.allRows[i].PR = p // the veil says why it was deleted
			}
		}
		m.markGone()
		return nil
	}
	for i := range m.allRows {
		row := &m.allRows[i]
		if row.Gone {
			continue // looked up from a directory that no longer exists
		}
		if row.Worktree.Path == wt.Path {
			if row.PR == nil || p == nil || row.PR.Number != p.Number {
				row.Copilot = nil
			}
			row.PR = p
			row.PRChecked = true
			row.Issue, row.IssueOverride = msg.issue, msg.issueOverride
			if msg.parentOK {
				row.ParentIssue = msg.parent
			}
			m.applyFilter()
			// The first lookup, or a PR that opened or went away, changes
			// what the brief describes.
			cmds := []tea.Cmd{m.fetchBriefs(false)}
			if m.copilotWatch[row.Worktree.Path] && row.Copilot == nil && prOpen(*row) {
				cmds = append(cmds, pollCopilotCmd(row.Worktree.Path, p.Number))
			}
			return tea.Batch(cmds...)
		}
	}
	return nil
}

// removeRowByPath drops the tile for the given worktree path and keeps the
// cursor within bounds.
func (m *Model) removeRowByPath(path string) {
	for i := range m.allRows {
		if m.allRows[i].Worktree.Path == path {
			m.allRows = append(m.allRows[:i], m.allRows[i+1:]...)
			delete(m.selected, path)
			delete(m.gone, path)
			m.unwatchCopilot(path)
			m.activity.Forget(path)
			m.applyFilter()
			return
		}
	}
}

func (m *Model) refreshAgents() {
	detected := agent.DetectAll()
	for i, row := range m.allRows {
		info, found := detected[row.Worktree.Path]
		// AgentPresent means a process is in the pane now. The AgentState branch
		// below is a file an agent left behind, which says nothing about whether
		// it is still there, so it must not keep a tile on screen.
		m.allRows[i].AgentPresent = found && info.Name != ""
		m.allRows[i].DetectedTarget = info.Target
		switch {
		case found && info.Name != "":
			m.allRows[i].ActiveAgent = info.Name
			m.allRows[i].AgentActivity = info.Activity
		case row.AgentState != nil && row.AgentState.Agent != "":
			m.allRows[i].ActiveAgent = row.AgentState.Agent
			m.allRows[i].AgentActivity = agent.ActivityIdle
		default:
			m.allRows[i].ActiveAgent = ""
			m.allRows[i].AgentActivity = agent.ActivityIdle
		}
		// A non-agent process is reported separately: the tile shows what is
		// running either way, and the filter keeps the worktree on screen only
		// while that process is work.
		m.allRows[i].Command = ""
		m.allRows[i].Working = false
		if found && info.Name == "" {
			m.allRows[i].Command = info.Command
			m.allRows[i].Working = info.Working
		}
	}
	m.refreshPaneTargets()
	m.applyFilter()
}

func (m *Model) refreshPaneTargets() {
	panes, err := tmux.ListPanes()
	if err != nil {
		return
	}

	// Build path → target map. A split window puts several panes in the same
	// worktree; show the focused one, not whichever tmux happened to list last.
	pathToTarget := make(map[string]string)
	pathActive := make(map[string]bool)
	exists := make(map[string]bool, len(panes))
	for _, p := range panes {
		exists[p.Target] = true
		if _, ok := pathToTarget[p.Path]; ok && pathActive[p.Path] && !p.Active {
			continue
		}
		pathToTarget[p.Path] = p.Target
		pathActive[p.Path] = p.Active
	}

	for i, row := range m.allRows {
		// The pane agent detection chose comes first: AgentPresent and Working
		// describe that pane, and R pastes into PaneTarget trusting
		// AgentPresent, so with two windows in one worktree any other choice
		// draws one pane and reports (or pastes into) another. It is from the
		// last agent tick, so it is used only while the pane still exists.
		if row.DetectedTarget != "" && exists[row.DetectedTarget] {
			m.allRows[i].PaneTarget = row.DetectedTarget
		} else if row.AgentState != nil && row.AgentState.TMUX.Session != "" {
			m.allRows[i].PaneTarget = fmt.Sprintf("%s:%d.%d",
				row.AgentState.TMUX.Session,
				row.AgentState.TMUX.Window,
				row.AgentState.TMUX.Pane)
		} else if target, ok := pathToTarget[row.Worktree.Path]; ok {
			m.allRows[i].PaneTarget = target
		} else {
			m.allRows[i].PaneTarget = ""
		}
	}
}

func (m *Model) refreshPaneContent() {
	for i, row := range m.allRows {
		if row.PaneTarget != "" {
			m.allRows[i].PaneContent = tmux.CapturePaneContent(row.PaneTarget)
		} else {
			m.allRows[i].PaneContent = ""
		}
	}
	m.applyFilter()
}

// recordChange folds a watcher event into the model: it refreshes the affected
// worktree's data and notes the activity that drives the flashing border and the
// active-only filter.
func (m *Model) recordChange(msg watcher.FileChangedMsg) {
	if worktree.Gone(msg.WorktreePath) {
		m.markGone()
		return
	}
	at := msg.At
	if at.IsZero() {
		at = time.Now()
	}

	switch msg.Kind {
	case watcher.KindAgent:
		m.refreshAgentState(msg.WorktreePath)

	case watcher.KindFile:
		m.refreshGitStatus(msg.WorktreePath)
		m.activity.Record(msg.WorktreePath, activity.KindFile, at)

	case watcher.KindClaude:
		// A transcript write changes nothing arborist displays besides the
		// activity itself; edits Claude makes arrive as file events of their own.
		m.activity.Record(msg.WorktreePath, activity.KindClaude, at)

	case watcher.KindGit:
		staged := m.refreshGitStatus(msg.WorktreePath)
		switch msg.GitOp {
		case watcher.GitOpCommit:
			m.activity.Record(msg.WorktreePath, activity.KindCommit, at)
		case watcher.GitOpPush:
			m.activity.Record(msg.WorktreePath, activity.KindPush, at)
		case watcher.GitOpIndex:
			// The index is rewritten by reads as well as by writes, so only a
			// gain in staged changes is reported as a git add. git reset and the
			// index refresh a bare `git status` performs are not activity.
			if staged > 0 {
				m.activity.Record(msg.WorktreePath, activity.KindStage, at)
			}
		}
	}

	m.applyFilter()
}

// refreshGitStatus recomputes a worktree's git status and returns by how much its
// staged count moved, which is how a git add is told apart from the index
// rewrites that ordinary reads cause.
func (m *Model) refreshGitStatus(wtPath string) int {
	for i, row := range m.allRows {
		if row.Worktree.Path != wtPath {
			continue
		}
		before := row.GitStatus.Staged
		m.allRows[i].GitStatus = gitstatus.Get(wtPath)
		return m.allRows[i].GitStatus.Staged - before
	}
	return 0
}

func (m *Model) refreshAgentState(wtPath string) {
	for i, row := range m.allRows {
		if row.Worktree.Path == wtPath {
			m.allRows[i].AgentState = agent.ReadState(wtPath)
			return
		}
	}
}

// deleteRow tears down the worktree under the cursor: its tmux window, its
// docker containers, and finally the worktree itself. The git removal runs
// first so a refusal (uncommitted changes, a locked worktree) leaves the
// worktree and its window intact rather than half torn down. When plain
// removal is refused because the worktree is dirty, the user is asked to
// confirm a force delete.
func (m *Model) deleteRow(force bool) (tea.Model, tea.Cmd) {
	if m.cursorIdx >= len(m.rows) {
		return m, nil
	}
	row := m.rows[m.cursorIdx]
	if row.Gone { // deleted elsewhere while the confirmation was up
		m.message = goneMessage(row)
		return m, nil
	}

	remove := worktree.Remove
	if force {
		remove = worktree.ForceRemove
	}
	if err := remove(row.Worktree); err != nil {
		m.message = fmt.Sprintf("delete failed: %v", err)
		if !force && !row.GitStatus.Clean {
			m.forceConfirming = true
			m.message = fmt.Sprintf("'%s' has uncommitted changes. Press D to delete anyway, any other key to cancel", row.Worktree.Branch)
		}
		return m, nil
	}

	if row.AgentState != nil && row.AgentState.TMUX.Session != "" {
		_ = tmux.KillWindow(row.AgentState.TMUX.Session, row.AgentState.TMUX.Window)
	} else {
		_ = tmux.KillWindowByPath(row.Worktree.Path)
	}
	// Stop and delete any docker compose containers tied to this worktree.
	_ = docker.RemoveContainersForWorktree(row.Worktree.Path)
	// With those gone the worktree's dev port is free for the next one.
	_ = port.Load(row.Worktree.RepoRoot).Release(row.Worktree.Path)

	m.register.RecordClose(row.Worktree.Path, row.Worktree.Branch, register.ReasonDeleted)
	_ = m.register.Save()
	m.message = fmt.Sprintf("Deleted worktree '%s'", row.Worktree.Branch)
	// Deleted on request, so its tile goes too, unlike one deleted elsewhere.
	m.removeRowByPath(row.Worktree.Path)
	return m, m.refreshAll(true)
}

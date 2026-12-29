package tui

import (
	"path/filepath"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/garber-squared/git-arborist/internal/activity"
	"github.com/garber-squared/git-arborist/internal/agent"
	"github.com/garber-squared/git-arborist/internal/brief"
	"github.com/garber-squared/git-arborist/internal/gitstatus"
	"github.com/garber-squared/git-arborist/internal/pr"
	"github.com/garber-squared/git-arborist/internal/register"
	"github.com/garber-squared/git-arborist/internal/review"
	"github.com/garber-squared/git-arborist/internal/watcher"
	"github.com/garber-squared/git-arborist/internal/worktree"
)

// ViewScope controls which worktrees the dashboard displays.
type ViewScope int

const (
	// ScopeAll shows worktrees for the superproject and all its submodules.
	ScopeAll ViewScope = iota
	// ScopeRoot shows only worktrees belonging to the superproject root.
	ScopeRoot
	// ScopeSubmodules shows only worktrees belonging to submodules.
	ScopeSubmodules
)

func (s ViewScope) String() string {
	switch s {
	case ScopeRoot:
		return "root"
	case ScopeSubmodules:
		return "submodules"
	default:
		return "all"
	}
}

// Row represents a single worktree tile in the dashboard.
type Row struct {
	Worktree      worktree.Worktree
	GitStatus     gitstatus.Status
	PR            *pr.PullRequest
	AgentState    *agent.State
	ActiveAgent   string
	AgentActivity agent.Activity
	PaneTarget    string // tmux target like "session:1.0"
	// DetectedTarget is the pane agent detection last chose for this worktree
	// (an agent, else work, else whatever is running), empty when every pane
	// sits at a prompt. PaneTarget prefers it, so a worktree with two windows
	// shows the one AgentPresent and Working describe.
	DetectedTarget string
	PaneContent    string // captured pane text
	Port           int    // dev port assigned to this worktree, 0 if none

	// Gone reports that the worktree has been deleted while its tile is still
	// on screen. The tile stays, veiled, until r clears it (see gone.go).
	Gone bool

	// Issue is the GitHub issue this worktree is for, 0 when none (or not
	// known yet): see worktreeIssue in family.go.
	Issue int
	// IssueOverride reports that Issue comes from the branch's
	// arborist-issue git config, which wins ties for a family's parent.
	IssueOverride bool

	// ParentIssue is the GitHub issue that this branch's issue is a sub-issue
	// of, 0 when it has none (or is not known yet). See family.go.
	ParentIssue int

	// Copilot is the last poll of Copilot's review of PR, nil until the first
	// one returns. Polled every 60s while the PR is open (see copilot.go).
	Copilot *review.CopilotStatus

	// PRChecked reports that the PR lookup has returned at least once, so a
	// nil PR means "none" rather than "not known yet".
	PRChecked bool
	// Brief is what the tile shows in place of the pane while no agent is in
	// it: the open PR's state or the branch's build (see brief.go). BriefErr
	// is the last failed fetch's error, cleared by a good one.
	Brief    *brief.Brief
	BriefErr string

	// Command is the non-agent process running in the worktree's pane, empty
	// when there is none.
	Command string
	// Working reports that Command is work (a test run, a build) rather than
	// something left running in the pane (a `watch` loop, a log tail).
	Working bool
	// AgentPresent reports that an agent process is in the worktree's pane right
	// now, whether it is executing tools or waiting at its prompt. It is not set
	// by a leftover state file, only by a process that is actually there.
	AgentPresent bool
}

// Model is the Bubble Tea model for the dashboard.
type Model struct {
	// allRows holds every worktree the current scope covers and is the one the
	// refreshers write to. rows is what the grid draws: allRows after the
	// active-only filter, so cursorIdx and the layout only ever see tiles that
	// are on screen.
	allRows []Row
	rows    []Row
	// gone holds the tiles of deleted worktrees by path, whatever the scope, so
	// that rebuilding allRows does not lose them. Only r (or d) drops them.
	gone       map[string]Row
	cursorIdx  int
	repoRoot   string
	watcher    *watcher.Watcher
	sendFn     func(tea.Msg)
	width      int
	height     int
	message    string
	confirming bool
	// forceConfirming is the second confirmation shown when a plain delete
	// was refused because the worktree has uncommitted changes.
	forceConfirming bool
	expanded        bool
	inserting       bool            // insert mode: typing text destined for the focused pane
	input           textinput.Model // insert-mode text field
	history         []string        // previously sent texts, oldest first
	histSel         int             // index into filteredHistory(); -1 = typing in input
	histFile        string          // persists history across sessions
	scope           ViewScope       // which worktrees to display (all vs. root-only)
	create          createState     // interactive create-worktree flow (c)
	showKeys        bool            // the `?` keybinding overlay is open
	gitStatus       []string        // the `g` overlay's colored git status lines; nil = closed
	gitBranch       string          // branch the `g` overlay is showing
	overlayScroll   int             // first line shown when an overlay must scroll

	// selected marks tiles (by worktree path) for multi-tile actions such as
	// sending input to several panes at once. Keyed by path so marks survive a
	// refresh that reorders rows.
	selected map[string]bool

	// activity records when each worktree last changed on disk, driving the
	// flashing border and the active-only filter.
	activity *activity.Tracker
	// family is each worktree's place in the parent-issue/sub-issue tree,
	// keyed by path and rebuilt whenever the rows change (see family.go).
	family map[string]familyInfo
	// familyView limits the grid to master/slave worktrees (m).
	familyView familyView
	// familyRoot is the parent worktree whose family familyFocus shows.
	familyRoot string
	// activeOnly hides worktrees with nothing running and no recent changes (f).
	activeOnly bool
	// copilotWatch holds the worktrees (by path) whose Copilot review is
	// monitored (w): polling an open PR, resolving dealt-with threads, and the
	// tile badges. Empty by default, since monitoring writes to GitHub.
	copilotWatch map[string]bool
	// copilotAuto is the subset of copilotWatch that also sends new Copilot
	// comments on to an agent by itself (W): R for a worktree with no parent
	// tile, P for a sub whose parent has one.
	copilotAuto map[string]bool
	// copilotSent holds, per auto-sending worktree, the Copilot thread ids
	// already sent, so a poll only sends when a new one appears. Not
	// persisted: after a restart, open comments are sent once more.
	copilotSent map[string]map[string]bool
	// copilotNext is when the next Copilot poll fires (zero until armed).
	copilotNext time.Time
	// briefInFlight holds the worktrees whose brief is being fetched, so the
	// 3s agent tick does not start a second fetch while one is running.
	briefInFlight map[string]bool
	// flashOn is the current phase of the border flash on active tiles.
	flashOn bool

	// Layout
	visibleCols int // grid columns
	gridRows    int // total rows in grid
	visibleRows int // rows visible at once (capped at 4)
	tileW       int
	tileH       int
	scrollCol   int // single-row horizontal scroll (legacy)
	scrollRow   int // grid vertical scroll (for >9 items)

	// Persist cursor across sessions
	stateFile string
	restored  bool

	// Path to focus on first open (overrides stateFile)
	focusPath string

	// Tracks open + recently-closed worktrees so the empty state can
	// distinguish "nothing yet" from "you just closed your last one".
	register *register.Register
}

// NewModel creates a new dashboard model.
func NewModel(repoRoot, focusPath string) Model {
	ti := textinput.New()
	ti.Prompt = "> "
	ci := textinput.New()
	ci.Prompt = "> "
	histFile := filepath.Join(repoRoot, ".git", "arborist-history")
	stateFile := filepath.Join(repoRoot, ".git", "arborist-state")
	// Start in the view the last session quit in.
	saved := loadState(stateFile)
	return Model{
		scope:         saved.scope,
		familyView:    saved.familyView,
		familyRoot:    saved.familyRoot,
		activeOnly:    saved.activeOnly,
		copilotWatch:  watchSet(saved.copilotWatch),
		copilotAuto:   watchSet(saved.copilotAuto),
		copilotSent:   make(map[string]map[string]bool),
		briefInFlight: make(map[string]bool),
		activity:      activity.NewTracker(),
		create:        createState{input: ci},
		repoRoot:      repoRoot,
		stateFile:     stateFile,
		register:      register.Load(filepath.Join(repoRoot, ".git", "arborist-register.json")),
		focusPath:     focusPath,
		input:         ti,
		history:       loadHistory(histFile),
		histSel:       -1,
		histFile:      histFile,
		selected:      make(map[string]bool),
		gone:          make(map[string]Row),
	}
}

// SetSendFn sets the function used to send messages to the Bubble Tea program.
// Must be called after tea.NewProgram is created but before Run.
func (m *Model) SetSendFn(fn func(tea.Msg)) {
	m.sendFn = fn
}

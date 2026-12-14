package tui

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

// The state file (.git/arborist-state) carries the session over to the next
// launch: the focused worktree's path on the first line (the file's whole
// content in older versions, so those still load), then the view as key=value
// lines — scope (s), family view (m) (plus family-root=<path>, the parent
// worktree, for the single-family view), the active-only filter (f), and one
// copilot=<path> line per worktree whose Copilot review is monitored (w), and
// a copilot-auto=<path> line per one that also sends comments on (W). Values
// are stored by name, not number, so reordering an enum cannot silently
// restore a different view.

// savedState is what the state file holds.
type savedState struct {
	cursorPath   string
	scope        ViewScope
	familyView   familyView
	familyRoot   string // the family=family view's parent worktree
	activeOnly   bool
	copilotWatch []string // worktree paths
	copilotAuto  []string // worktree paths, a subset of copilotWatch
}

// loadState reads the state file; a missing file or unknown value leaves the
// default (all worktrees, no filter) in place.
func loadState(path string) savedState {
	var s savedState
	data, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	lines := strings.Split(string(data), "\n")
	s.cursorPath = strings.TrimSpace(lines[0])
	for _, line := range lines[1:] {
		key, val, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "scope":
			for sc := ScopeAll; sc <= ScopeSubmodules; sc++ {
				if sc.String() == val {
					s.scope = sc
				}
			}
		case "family":
			for v := familyAll; v < familyViews; v++ {
				if v.String() == val {
					s.familyView = v
				}
			}
		case "family-root":
			s.familyRoot = val
		case "active":
			s.activeOnly = val == "1"
		case "copilot":
			// Only paths: "copilot=1"/"0" came from the dashboard-wide switch
			// this replaced.
			if strings.HasPrefix(val, "/") {
				s.copilotWatch = append(s.copilotWatch, val)
			}
		case "copilot-auto":
			if strings.HasPrefix(val, "/") {
				s.copilotAuto = append(s.copilotAuto, val)
			}
		}
	}
	if s.familyView == familyFocus && s.familyRoot == "" {
		s.familyView = familyAll
	}
	return s
}

// SaveState records the session for the next launch. main calls it once the
// program has stopped, however it stopped.
func (m *Model) SaveState() {
	m.saveState()
}

// saveState records the focused worktree and the current view for the next
// launch. Settings (s, m, f, w, W) save as they change; q, and main on any
// exit, save the cursor too.
func (m *Model) saveState() {
	var cursor string
	if m.cursorIdx < len(m.rows) {
		cursor = m.rows[m.cursorIdx].Worktree.Path
	} else if old := loadState(m.stateFile); old.cursorPath != "" {
		// Nothing on screen (a filter hides every tile): keep the old focus
		// rather than forgetting it.
		cursor = old.cursorPath
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\nscope=%s\nfamily=%s\nactive=%s\n",
		cursor, m.scope, m.familyView, flag(m.activeOnly))
	if m.familyView == familyFocus {
		fmt.Fprintf(&b, "family-root=%s\n", m.familyRoot)
	}
	// Sorted so the file does not churn; a worktree gone from disk is dropped.
	paths := make([]string, 0, len(m.copilotWatch))
	for path := range m.copilotWatch {
		if _, err := os.Stat(path); err == nil {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		fmt.Fprintf(&b, "copilot=%s\n", path)
	}
	for _, path := range paths {
		if m.copilotAuto[path] {
			fmt.Fprintf(&b, "copilot-auto=%s\n", path)
		}
	}
	_ = os.WriteFile(m.stateFile, []byte(b.String()), 0644)
}

func flag(on bool) string {
	if on {
		return "1"
	}
	return "0"
}

// watchSet turns saved paths into the model's set.
func watchSet(paths []string) map[string]bool {
	set := make(map[string]bool, len(paths))
	for _, p := range paths {
		set[p] = true
	}
	return set
}

package tui

import (
	"fmt"
	"os"
	"strings"
)

// The state file (.git/arborist-state) carries the session over to the next
// launch: the focused worktree's path on the first line (the file's whole
// content in older versions, so those still load), then the view as key=value
// lines — scope (s), family view (m) and the active-only filter (f). Values
// are stored by name, not number, so reordering an enum cannot silently
// restore a different view.

// savedState is what the state file holds.
type savedState struct {
	cursorPath string
	scope      ViewScope
	familyView familyView
	activeOnly bool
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
		case "active":
			s.activeOnly = val == "1"
		}
	}
	return s
}

// saveState records the focused worktree and the current view for the next
// launch.
func (m *Model) saveState() {
	var cursor string
	if m.cursorIdx < len(m.rows) {
		cursor = m.rows[m.cursorIdx].Worktree.Path
	} else if old := loadState(m.stateFile); old.cursorPath != "" {
		// Nothing on screen (a filter hides every tile): keep the old focus
		// rather than forgetting it.
		cursor = old.cursorPath
	}
	active := "0"
	if m.activeOnly {
		active = "1"
	}
	content := fmt.Sprintf("%s\nscope=%s\nfamily=%s\nactive=%s\n", cursor, m.scope, m.familyView, active)
	_ = os.WriteFile(m.stateFile, []byte(content), 0644)
}

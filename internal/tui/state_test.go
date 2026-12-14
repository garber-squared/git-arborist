package tui

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/garber-squared/git-arborist/internal/worktree"
)

func TestStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "arborist-state")
	// Saved watch paths must exist on disk; a vanished worktree is dropped.
	wtA, wtB := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, d := range []string{wtA, wtB} {
		if err := os.Mkdir(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	m := Model{
		stateFile:    file,
		rows:         []Row{{Worktree: worktree.Worktree{Path: "/repo/worktrees/a"}}},
		scope:        ScopeSubmodules,
		familyView:   familyBoth,
		activeOnly:   true,
		copilotWatch: map[string]bool{wtB: true, wtA: true, filepath.Join(dir, "gone"): true},
		copilotAuto:  map[string]bool{wtB: true, filepath.Join(dir, "gone"): true},
	}
	m.saveState()

	got := loadState(file)
	want := savedState{cursorPath: "/repo/worktrees/a", scope: ScopeSubmodules, familyView: familyBoth, activeOnly: true, copilotWatch: []string{wtA, wtB}, copilotAuto: []string{wtB}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loadState = %+v, want %+v", got, want)
	}
}

func TestStateLegacyFile(t *testing.T) {
	// Older versions wrote only the cursor path.
	file := filepath.Join(t.TempDir(), "arborist-state")
	if err := os.WriteFile(file, []byte("/repo/worktrees/a"), 0644); err != nil {
		t.Fatal(err)
	}
	got := loadState(file)
	if !reflect.DeepEqual(got, savedState{cursorPath: "/repo/worktrees/a"}) {
		t.Fatalf("loadState = %+v", got)
	}
}

func TestStateKeepsCursorWhenNothingShown(t *testing.T) {
	file := filepath.Join(t.TempDir(), "arborist-state")
	if err := os.WriteFile(file, []byte("/repo/worktrees/a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	m := Model{stateFile: file, activeOnly: true}
	m.saveState()
	if got := loadState(file); got.cursorPath != "/repo/worktrees/a" || !got.activeOnly {
		t.Fatalf("loadState = %+v", got)
	}
}

// The dashboard-wide switch this replaced wrote copilot=1; it is ignored.
func TestStateIgnoresOldCopilotFlag(t *testing.T) {
	file := filepath.Join(t.TempDir(), "arborist-state")
	if err := os.WriteFile(file, []byte("/repo/worktrees/a\ncopilot=1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := loadState(file); len(got.copilotWatch) != 0 {
		t.Fatalf("copilotWatch = %v", got.copilotWatch)
	}
}

func TestStateFamilyRoot(t *testing.T) {
	file := filepath.Join(t.TempDir(), "arborist-state")
	m := Model{stateFile: file, familyView: familyFocus, familyRoot: "/repo/worktrees/2611"}
	m.saveState()
	if got := loadState(file); got.familyView != familyFocus || got.familyRoot != "/repo/worktrees/2611" {
		t.Fatalf("loadState = %+v", got)
	}
	// A single-family view without its parent cannot be restored.
	if err := os.WriteFile(file, []byte("/repo/worktrees/a\nfamily=family\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := loadState(file); got.familyView != familyAll {
		t.Fatalf("familyView = %s, want all", got.familyView)
	}
}

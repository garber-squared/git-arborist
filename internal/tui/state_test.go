package tui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/garber-squared/git-arborist/internal/worktree"
)

func TestStateRoundTrip(t *testing.T) {
	file := filepath.Join(t.TempDir(), "arborist-state")
	m := Model{
		stateFile:  file,
		rows:       []Row{{Worktree: worktree.Worktree{Path: "/repo/worktrees/a"}}},
		scope:      ScopeSubmodules,
		familyView: familyBoth,
		activeOnly: true,
	}
	m.saveState()

	got := loadState(file)
	want := savedState{cursorPath: "/repo/worktrees/a", scope: ScopeSubmodules, familyView: familyBoth, activeOnly: true}
	if got != want {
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
	if got != (savedState{cursorPath: "/repo/worktrees/a"}) {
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

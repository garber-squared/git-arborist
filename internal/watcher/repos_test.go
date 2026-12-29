package watcher

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// The worktrees directory only exists while there are linked worktrees, so the
// first one added must be reported as well as later ones.
func TestWatchReposReportsWorktrees(t *testing.T) {
	root := t.TempDir()
	admin := filepath.Join(root, ".git", "worktrees")
	if err := os.Mkdir(filepath.Join(root, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	got := make(chan tea.Msg, 10)
	w, err := New(func(m tea.Msg) { got <- m })
	if err != nil {
		t.Skip(err)
	}
	defer w.Close()
	w.WatchRepos([]string{root})

	expect := func(what string) {
		t.Helper()
		select {
		case m := <-got:
			if _, ok := m.(WorktreesChangedMsg); !ok {
				t.Errorf("%s: got %T", what, m)
			}
		case <-time.After(3 * time.Second):
			t.Errorf("%s: no message", what)
		}
	}
	if err := os.MkdirAll(filepath.Join(admin, "one"), 0755); err != nil {
		t.Fatal(err)
	}
	expect("first worktree")
	if err := os.Mkdir(filepath.Join(admin, "two"), 0755); err != nil {
		t.Fatal(err)
	}
	expect("second worktree")
	if err := os.RemoveAll(filepath.Join(admin, "one")); err != nil {
		t.Fatal(err)
	}
	expect("removal")
}

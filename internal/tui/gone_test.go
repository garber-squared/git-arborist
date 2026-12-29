package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/garber-squared/git-arborist/internal/pr"
	"github.com/garber-squared/git-arborist/internal/worktree"
)

// goneModel builds a dashboard over real directories, one per branch, each
// with the .git file that marks a live worktree.
func goneModel(t *testing.T, branches ...string) (*Model, string) {
	t.Helper()
	root := t.TempDir()
	m := NewModel(root, "")
	m.width, m.height = 200, 60
	for _, b := range branches {
		m.allRows = append(m.allRows, Row{Worktree: liveWorktree(t, root, b)})
	}
	m.applyFilter()
	m.computeLayout()
	return &m, root
}

func liveWorktree(t *testing.T, root, branch string) worktree.Worktree {
	t.Helper()
	path := filepath.Join(root, branch)
	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, ".git"), []byte("gitdir: /nowhere\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return worktree.Worktree{Path: path, Branch: branch, RepoRoot: root}
}

func TestDeletedWorktreeKeepsVeiledTile(t *testing.T) {
	m, root := goneModel(t, "alive", "deleted")
	before := m.renderTile(m.rows[1], false, time.Now())
	if err := os.RemoveAll(filepath.Join(root, "deleted")); err != nil {
		t.Fatal(err)
	}
	m.applyWorktrees(worktreesListedMsg{worktrees: []worktree.Worktree{m.rows[0].Worktree}})

	if len(m.rows) != 2 || m.rows[0].Gone || !m.rows[1].Gone {
		t.Fatalf("want both tiles with only the second gone, got %+v", m.rows)
	}
	tile := m.renderTile(m.rows[1], false, time.Now())
	if plain := ansi.Strip(tile); !strings.Contains(plain, "WORKTREE DELETED") || !strings.Contains(plain, "deleted") {
		t.Errorf("tile is not veiled:\n%s", plain)
	}
	if strings.Count(tile, "\n") != strings.Count(before, "\n") {
		t.Error("the veil changed the tile's height")
	}

	m.activeOnly = true
	m.applyFilter()
	if len(m.rows) != 1 || !m.rows[0].Gone {
		t.Error("the active-only filter dropped the deleted worktree's tile")
	}
}

func TestAddedWorktreeGetsTile(t *testing.T) {
	m, root := goneModel(t, "old")
	old := m.rows[0].Worktree
	added := liveWorktree(t, root, "zadded")
	pending := liveWorktree(t, root, "zpending")
	pending.Initializing = true
	stale := worktree.Worktree{Path: filepath.Join(root, "stale"), Branch: "stale"}

	m.applyWorktrees(worktreesListedMsg{worktrees: []worktree.Worktree{old, added, pending, stale}})
	if got := branches(m.rows); strings.Join(got, " ") != "old zadded" {
		t.Errorf("rows = %v, want [old zadded]", got)
	}

	// A lookup nobody asked for must not delete the worktree.
	m.applyPR(prFetchedMsg{wt: added, pr: &pr.PullRequest{Number: 7, State: "MERGED"}, keep: true})
	if worktree.Gone(added.Path) {
		t.Error("an automatic add tore the worktree down")
	}
}

func TestGoneRowsSurviveUntilRefresh(t *testing.T) {
	m, root := goneModel(t, "kept", "deleted")
	kept := filepath.Join(root, "kept")
	_ = os.RemoveAll(filepath.Join(root, "deleted"))
	m.markGone()

	listed := map[string]bool{kept: true}
	if got := m.goneRows(listed, true); len(got) != 1 || got[0].Worktree.Branch != "deleted" {
		t.Errorf("keep: got %+v, want the deleted row", got)
	}
	if got := m.goneRows(listed, false); len(got) != 0 || len(m.gone) != 0 {
		t.Errorf("r: got %+v, want none", got)
	}
}

func TestGoneTileRefusesWorktreeKeys(t *testing.T) {
	m, root := goneModel(t, "deleted")
	_ = os.RemoveAll(filepath.Join(root, "deleted"))
	m.markGone()
	m.handleKey(keyMsg("d"))
	if m.confirming || !strings.Contains(m.message, "press r") {
		t.Errorf("d on a deleted worktree: confirming=%v message=%q", m.confirming, m.message)
	}
}

package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/garber-squared/git-arborist/internal/worktree"
)

func TestRefreshSummary(t *testing.T) {
	row := func(path, branch string) Row {
		return Row{Worktree: worktree.Worktree{Path: path, Branch: branch}}
	}
	kept, gone, detached := row("/wt/kept", "kept"), row("/wt/gone", "gone"), row("/wt/detached", "")

	added, removed := diffRows([]Row{kept, gone}, []Row{kept, detached})
	got := refreshSummary(added, removed, 2)
	if want := "Refreshed: 2 worktrees · removed gone · added detached"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	added, removed = diffRows([]Row{kept}, []Row{kept})
	got = refreshSummary(added, removed, 1)
	if want := "Refreshed: 1 worktree, none added or removed"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestRefreshButton checks the title shows the refresh button, and drops it
// rather than overflowing a narrow terminal.
func TestRefreshButton(t *testing.T) {
	m := NewModel("/repo", "")
	m.width = 80
	if !strings.Contains(m.renderTitle("Title"), strings.TrimSpace(refreshCTA)) {
		t.Error("no refresh button in the title")
	}
	m.width = 25
	if w := lipgloss.Width(m.renderTitle("Title")); w > m.width {
		t.Errorf("title is %d columns wide, terminal is %d", w, m.width)
	}
}

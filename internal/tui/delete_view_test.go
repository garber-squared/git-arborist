package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// Pressing d veils the focused tile with the delete prompt, keeps its content
// faintly visible, leaves the other tiles alone, and keeps the tile's size.
func TestDeleteVeil(t *testing.T) {
	m := briefModel()
	m.width, m.height = 200, 60
	m.computeLayout()
	m.applyFilter()
	m.cursorIdx = 1
	now := time.Now()
	before := m.renderTile(m.rows[1], true, now)

	m.confirming = true
	tile := m.renderTile(m.rows[1], true, now)
	plain := ansi.Strip(tile)
	if !strings.Contains(plain, "DELETE "+m.rows[1].Worktree.Branch+"?") || !strings.Contains(plain, "d delete") {
		t.Errorf("target tile lacks the delete banner:\n%s", plain)
	}
	if !strings.Contains(plain, m.rows[1].Worktree.Branch) {
		t.Errorf("veiled tile should still show its content:\n%s", plain)
	}
	if strings.Count(tile, "\n") != strings.Count(before, "\n") {
		t.Errorf("veil changed the tile height")
	}
	if other := ansi.Strip(m.renderTile(m.rows[0], false, now)); strings.Contains(other, "DELETE") {
		t.Errorf("only the focused tile should be veiled:\n%s", other)
	}

	m.confirming, m.forceConfirming = false, true
	if plain := ansi.Strip(m.renderTile(m.rows[1], true, now)); !strings.Contains(plain, "D force delete") {
		t.Errorf("force confirmation should name D:\n%s", plain)
	}
}

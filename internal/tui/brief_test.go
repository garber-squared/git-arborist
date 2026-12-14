package tui

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/garber-squared/git-arborist/internal/brief"
	"github.com/garber-squared/git-arborist/internal/gitstatus"
	"github.com/garber-squared/git-arborist/internal/review"
)

// briefModel is copilotModel with every PR lookup returned.
func briefModel() Model {
	m := copilotModel()
	for i := range m.allRows {
		m.allRows[i].PRChecked = true
	}
	m.applyFilter()
	return m
}

// inFlight lists the worktrees a fetchBriefs call started fetching.
func inFlight(m *Model) []string {
	var out []string
	for _, row := range m.allRows {
		if m.briefInFlight[row.Worktree.Path] {
			out = append(out, row.Worktree.Path)
		}
	}
	return out
}

func TestFetchBriefs(t *testing.T) {
	m := briefModel()
	m.allRows[0].AgentPresent = true // its pane shows the agent instead
	m.allRows[2].PRChecked = false   // its PR is not known yet

	if m.fetchBriefs(false) == nil {
		t.Fatal("no brief fetched")
	}
	if got := strings.Join(inFlight(&m), " "); got != "/r/wt/11" {
		t.Errorf("fetching %q, want only /r/wt/11", got)
	}
	// One fetch in flight per worktree, even when everything is stale.
	if cmd := m.fetchBriefs(true); cmd != nil {
		t.Error("a second fetch started while one is in flight")
	}

	// A closed PR's tile shows the branch's brief (pr 0).
	m.applyBrief(briefFetchedMsg{path: "/r/wt/11", pr: 0, brief: &brief.Brief{Base: "main"}})
	if b := m.allRows[1].Brief; b == nil || b.Base != "main" {
		t.Fatalf("brief not applied: %+v", b)
	}
	if cmd := m.fetchBriefs(false); cmd != nil {
		t.Error("refetched a brief that is current")
	}

	// The agent leaves: its open PR's brief is fetched.
	m.allRows[0].AgentPresent = false
	m.fetchBriefs(false)
	if !m.briefInFlight["/r/wt/10"] {
		t.Error("agent-less tile with an open PR not fetched")
	}
	// A brief for a PR the row no longer has is dropped.
	m.applyBrief(briefFetchedMsg{path: "/r/wt/10", pr: 999, brief: &brief.Brief{PR: 999}})
	if m.allRows[0].Brief != nil {
		t.Error("kept a brief for another PR")
	}
	// A failure is recorded but keeps what was known.
	m.allRows[1].Brief = &brief.Brief{Base: "main"}
	m.applyBrief(briefFetchedMsg{path: "/r/wt/11", err: os.ErrDeadlineExceeded})
	if m.allRows[1].Brief == nil || m.allRows[1].BriefErr == "" {
		t.Errorf("failed fetch: brief %v, err %q", m.allRows[1].Brief, m.allRows[1].BriefErr)
	}
}

func prBrief() *brief.Brief {
	return &brief.Brief{
		PR: 100, Title: "orgs exist", Base: "release-1.12.0",
		Mergeable: "MERGEABLE", MergeState: "CLEAN",
		Additions: 2152, Deletions: 27, Files: 33, Commits: 8, Comments: 3,
		Head: brief.Commit{SHA: "c7df50e", At: time.Now().Add(-time.Minute), Subject: "page the list"},
		Checks: []brief.Check{
			{State: brief.CheckPass, Name: "pgtap"},
			{State: brief.CheckFail, Name: "lint"},
		},
	}
}

func plain(lines []string) string {
	return ansi.Strip(strings.Join(lines, "\n"))
}

func TestPRBriefLines(t *testing.T) {
	m := briefModel()
	m.allRows[0].Brief = prBrief()
	row := m.allRows[0]

	got := plain(m.briefLines(row, 100))
	for _, want := range []string{
		"#100 orgs exist",
		"✓ ready to merge → release-1.12.0\n",
		"CI    ✗ 1 failed · ✓ 1/2 · pgtap\n",
		"      ✗ lint\n",
		"+2,152 −27 · 33 files · 8 commits · 3 comments",
		"c7df50e 1m ago · page the list",
		"AI    Copilot not monitored",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("PR brief lacks %q:\n%s", want, got)
		}
	}

	m.copilotWatch[row.Worktree.Path] = true
	m.copilotAuto[row.Worktree.Path] = true
	row.Copilot = &review.CopilotStatus{
		State: review.CopilotDone, Unanswered: 1, Threads: []string{"T1"},
		Comments: []review.CopilotComment{{Path: "src/a.go", Text: "Restore deleted orgs first"}},
	}
	got = plain(m.briefLines(row, 120))
	for _, want := range []string{
		"✓ Copilot reviewed head · 1 unanswered · ⇢ own agent",
		"✉ a.go: Restore deleted orgs first",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Copilot section lacks %q:\n%s", want, got)
		}
	}
	// Every line fits the tile.
	for _, l := range m.briefLines(row, 40) {
		if w := ansi.StringWidth(l); w > 40 {
			t.Errorf("line %d wide: %q", w, ansi.Strip(l))
		}
	}
}

func TestBranchBriefLines(t *testing.T) {
	m := briefModel()
	row := m.allRows[2]
	row.GitStatus = gitstatus.Status{Staged: 3, Untracked: 2}
	row.Brief = &brief.Brief{
		Base: "release-1.12.0", Pushed: "21724f709",
		HasBase: true, Ahead: 13, Behind: 1, Inserted: 5543, Deleted: 99, Changed: 59,
		Head: brief.Commit{SHA: "21724f709", Subject: "the list opens"},
		Checks: []brief.Check{
			{State: brief.CheckPending, Name: "Vercel", Detail: "Vercel is deploying your app"},
			{State: brief.CheckSkip, Name: "Supabase Preview", Detail: "Supabase Preview"},
		},
	}
	got := plain(m.briefLines(row, 100))
	for _, want := range []string{
		"PR    none yet → release-1.12.0\n",
		"CI    ◐ 1 running on 21724f709 · –Supabase Preview\n",
		"      ◐ Vercel Vercel is deploying your app\n",
		"Sync  pushed · ↑13 ↓1 vs base · rebase needed\n",
		"+5,543 −99 · 59 files",
		"Local 3 staged · 2 untracked",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("branch brief lacks %q:\n%s", want, got)
		}
	}

	row.Brief = &brief.Brief{Base: "main", BaseGuessed: true}
	got = plain(m.briefLines(row, 100))
	for _, want := range []string{"none yet → main (guessed)", "not pushed, nothing built", "no upstream"} {
		if !strings.Contains(got, want) {
			t.Errorf("unpushed brief lacks %q:\n%s", want, got)
		}
	}
}

// The brief replaces the pane while no agent (or work) is in it, and gives
// the whole tile back to the pane while i is typing into it.
func TestTileShowsBrief(t *testing.T) {
	m := briefModel()
	m.width, m.height = 200, 60
	m.computeLayout()
	m.allRows[2].Brief = &brief.Brief{Base: "main"}
	m.allRows[2].PaneContent = "$ gws\nsome shell output"
	m.applyFilter()

	tile := ansi.Strip(m.renderTile(m.rows[2], false, time.Now()))
	if !strings.Contains(tile, "none yet → main") || strings.Contains(tile, "some shell output") {
		t.Errorf("agent-less tile should show the brief and not the pane:\n%s", tile)
	}

	m.cursorIdx = 2
	m.inserting = true
	tile = ansi.Strip(m.renderTile(m.rows[2], true, time.Now()))
	if strings.Contains(tile, "none yet → main") || !strings.Contains(tile, "some shell output") {
		t.Errorf("tile being typed into should show the pane:\n%s", tile)
	}
	m.inserting = false

	m.rows[2].AgentPresent = true
	tile = ansi.Strip(m.renderTile(m.rows[2], false, time.Now()))
	if strings.Contains(tile, "none yet →") {
		t.Errorf("agent tile shows the brief:\n%s", tile)
	}
}

func TestThousands(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 2152: "2,152", 1234567: "1,234,567"} {
		if got := thousands(n); got != want {
			t.Errorf("thousands(%d) = %q, want %q", n, got, want)
		}
	}
}

// Shards of one job that share a state collapse to one entry; a shard in a
// different state stays apart, and a lone shard keeps its full name.
func TestGroupChecks(t *testing.T) {
	var checks []brief.Check
	for _, n := range []string{"6", "5", "1", "2"} {
		checks = append(checks, brief.Check{State: brief.CheckPass, Name: "unit tests (shard " + n + ")"})
	}
	checks = append(checks,
		brief.Check{State: brief.CheckFail, Name: "unit tests (shard 3)", Detail: "2 failed"},
		brief.Check{State: brief.CheckPass, Name: "e2e (1/2)"},
		brief.Check{State: brief.CheckPass, Name: "Vercel"},
	)
	var got []string
	for _, g := range groupChecks(checks) {
		got = append(got, string(g.state)+":"+g.label())
	}
	want := "pass:unit tests ×4 fail:unit tests (shard 3) pass:e2e (1/2) pass:Vercel"
	if strings.Join(got, " ") != want {
		t.Errorf("groups = %q, want %q", strings.Join(got, " "), want)
	}
}

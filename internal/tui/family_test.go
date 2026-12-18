package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/garber-squared/git-arborist/internal/activity"
	"github.com/garber-squared/git-arborist/internal/worktree"
)

func famRow(repo, path, branch string, parent int) Row {
	return Row{Worktree: worktree.Worktree{RepoRoot: repo, Path: path, Branch: branch}, ParentIssue: parent}
}

func TestBuildFamilies(t *testing.T) {
	rows := []Row{
		famRow("/r", "/r/wt/2611", "2611-database-hardening", 0),
		famRow("/r", "/r/wt/2613", "2613-r1-email", 2611),
		famRow("/r", "/r/wt/2614", "2614-r3-tables", 2611),
		// Its parent has no worktree here.
		famRow("/r", "/r/wt/2700", "2700-orphan", 2699),
		// Same issue number in another repo must not join the family.
		famRow("/other", "/other/wt/5", "5-x", 2611),
		// Unrelated.
		famRow("/r", "/r/wt/2439", "2439-harden", 0),
		// Both a sub (of 2611) and a parent (of 2800): shown as a parent.
		famRow("/r", "/r/wt/2612", "2612-r4", 2611),
		famRow("/r", "/r/wt/2800", "2800-r4a", 2612),
	}
	fam := buildFamilies(rows)

	if f := fam["/r/wt/2611"]; f.Role != roleParent || f.Subs != 3 || f.Issue != 2611 {
		t.Errorf("2611 = %+v, want parent of 3", f)
	}
	if f := fam["/r/wt/2613"]; f.Role != roleSub || f.ParentPath != "/r/wt/2611" || f.Issue != 2611 {
		t.Errorf("2613 = %+v, want sub of /r/wt/2611", f)
	}
	if f := fam["/r/wt/2700"]; f.Role != roleSub || f.ParentPath != "" || f.grouped() {
		t.Errorf("2700 = %+v, want ungrouped sub", f)
	}
	if f := fam["/other/wt/5"]; f.ParentPath != "" {
		t.Errorf("cross-repo sub joined a family: %+v", f)
	}
	if f, ok := fam["/r/wt/2439"]; ok {
		t.Errorf("unrelated worktree got %+v", f)
	}
	if f := fam["/r/wt/2612"]; f.Role != roleParent || f.Subs != 1 || f.Issue != 2612 {
		t.Errorf("2612 = %+v, want parent of 1", f)
	}
}

func TestDrivenBy(t *testing.T) {
	now := time.Now()
	parent := famRow("/r", "/r/wt/2611", "2611-db", 0)
	parent.AgentPresent = true
	sub := famRow("/r", "/r/wt/2613", "2613-r1", 2611)

	m := Model{activity: activity.NewTracker(), allRows: []Row{parent, sub}}
	m.applyFilter()

	if _, ok := m.drivenBy(sub, now); ok {
		t.Fatal("a quiet sub is not being driven")
	}
	m.activity.Record(sub.Worktree.Path, activity.KindFile, now)
	if n, ok := m.drivenBy(sub, now); !ok || n != 2611 {
		t.Fatalf("drivenBy = %d,%v, want 2611,true", n, ok)
	}
	if got := m.driving(parent, now); len(got) != 1 || got[0] != 2613 {
		t.Fatalf("driving = %v, want [2613]", got)
	}

	// With its own agent, a sub's changes are its own.
	sub.AgentPresent = true
	if _, ok := m.drivenBy(sub, now); ok {
		t.Error("a sub with its own agent is not driven by its parent")
	}
	sub.AgentPresent = false

	// No session in the parent: nobody to attribute the change to.
	m.allRows[0].AgentPresent = false
	if _, ok := m.drivenBy(sub, now); ok {
		t.Error("a parent without an agent drives nothing")
	}
}

func TestFamilyViewFilters(t *testing.T) {
	m := Model{activity: activity.NewTracker(), allRows: []Row{
		famRow("/r", "/r/wt/2611", "2611-db", 0),
		famRow("/r", "/r/wt/2613", "2613-r1", 2611),
		famRow("/r", "/r/wt/2700", "2700-orphan", 2699), // sub, parent absent
		famRow("/r", "/r/wt/2439", "2439-harden", 0),
	}}
	shown := func() []string {
		var paths []string
		for _, r := range m.rows {
			paths = append(paths, r.Worktree.Path)
		}
		return paths
	}
	want := map[familyView][]string{
		familyAll:     {"/r/wt/2439", "/r/wt/2611", "/r/wt/2613", "/r/wt/2700"},
		familyFocus:   {"/r/wt/2611", "/r/wt/2613"}, // cursor is on 2611
		familyParents: {"/r/wt/2611"},
		familyNoSubs:  {"/r/wt/2439", "/r/wt/2611"},
		familyAlone:   {"/r/wt/2439"},
		familyBoth:    {"/r/wt/2611", "/r/wt/2613", "/r/wt/2700"},
		familySubs:    {"/r/wt/2613", "/r/wt/2700"},
	}
	m.applyFilter()
	for range familyViews {
		v := m.familyView
		if got := shown(); strings.Join(got, ",") != strings.Join(want[v], ",") {
			t.Errorf("%s: got %v, want %v", v, got, want[v])
		}
		m.restoreCursor("/r/wt/2611")
		m.cycleFamilyView()
		m.applyFilter()
	}
	if m.familyView != familyAll {
		t.Errorf("cycle did not return to all, got %s", m.familyView)
	}
}

func TestFamilyFocusView(t *testing.T) {
	m := Model{activity: activity.NewTracker(), allRows: []Row{
		famRow("/r", "/r/wt/2611", "2611-db", 0),
		famRow("/r", "/r/wt/2613", "2613-r1", 2611),
		famRow("/r", "/r/wt/2614", "2614-r2", 2611),
		famRow("/r", "/r/wt/2800", "2800-other", 0),
		famRow("/r", "/r/wt/2801", "2801-sub", 2800),
		famRow("/r", "/r/wt/2439", "2439-harden", 0),
	}}
	shown := func() string {
		var paths []string
		for _, r := range m.rows {
			paths = append(paths, r.Worktree.Path)
		}
		return strings.Join(paths, ",")
	}
	m.applyFilter()

	// Focused on a sub: its parent's family is shown, the cursor stays put.
	m.restoreCursor("/r/wt/2614")
	m.cycleFamilyView()
	m.applyFilter()
	if m.familyView != familyFocus || m.familyRoot != "/r/wt/2611" {
		t.Fatalf("got view %s root %q", m.familyView, m.familyRoot)
	}
	if got := shown(); got != "/r/wt/2611,/r/wt/2613,/r/wt/2614" {
		t.Errorf("shown %s", got)
	}
	if m.focusedPath() != "/r/wt/2614" {
		t.Errorf("cursor moved to %s", m.focusedPath())
	}
	if got := m.familyViewLabel(); got != "family #2611" {
		t.Errorf("label %q", got)
	}

	// Focused on a stand-alone worktree: the family view is skipped.
	m.familyView, m.familyRoot = familyAll, ""
	m.applyFilter()
	m.restoreCursor("/r/wt/2439")
	m.cycleFamilyView()
	if m.familyView != familyParents {
		t.Errorf("stand-alone focus: got %s, want masters", m.familyView)
	}

	// The parent worktree goes away: back to all.
	m.familyView, m.familyRoot = familyFocus, "/r/wt/2800"
	m.allRows = m.allRows[:3]
	m.applyFilter()
	if m.familyView != familyAll {
		t.Errorf("parent removed: got %s, want all", m.familyView)
	}
}

// TestBuildFamiliesResolvedIssue: a branch whose name carries no issue number
// (dependabot's) is a parent once Row.Issue is resolved, from the branch's
// arborist-issue override or its PR's closing issue.
func TestBuildFamiliesResolvedIssue(t *testing.T) {
	bot := famRow("/r", "/r/wt/bot", "dependabot/npm_and_yarn/npm_and_yarn-30082ae718", 0)
	bot.Issue = 2961
	fam := buildFamilies([]Row{
		bot,
		famRow("/r", "/r/wt/2962", "2962-vite8-peer-deps-install", 2961),
		famRow("/r", "/r/wt/2963", "2963-vite8-build", 2961),
	})
	if f := fam["/r/wt/bot"]; f.Role != roleParent || f.Subs != 2 || f.Issue != 2961 {
		t.Errorf("bot = %+v, want parent of 2", f)
	}
	if f := fam["/r/wt/2962"]; f.ParentPath != "/r/wt/bot" {
		t.Errorf("2962 = %+v, want sub of /r/wt/bot", f)
	}
}

// TestBuildFamiliesParentOverride: worktrees declared subs with
// arborist-parent (ParentIssue set, no issue of their own, as
// dependabot-review.sh's rebuild branches are) hang under the worktree whose
// branch names that issue.
func TestBuildFamiliesParentOverride(t *testing.T) {
	fam := buildFamilies([]Row{
		famRow("/r", "/r/wt/track", "3001-dependabot-review-2026-12-18", 0),
		famRow("/r", "/r/wt/vite", "deps/release-1.10.1/npm_and_yarn/vite-8.0.1-abc1234", 3001),
		famRow("/r", "/r/wt/jest", "deps/release-1.10.1/npm_and_yarn/jest-30.1.0-def5678", 3001),
	})
	if f := fam["/r/wt/track"]; f.Role != roleParent || f.Subs != 2 || f.Issue != 3001 {
		t.Errorf("track = %+v, want parent of 2 under #3001", f)
	}
	for _, p := range []string{"/r/wt/vite", "/r/wt/jest"} {
		if f := fam[p]; f.Role != roleSub || f.ParentPath != "/r/wt/track" || f.Issue != 3001 {
			t.Errorf("%s = %+v, want sub of /r/wt/track", p, f)
		}
	}
}

// TestFamilyFocusOrder: the single-family view puts the parent first, then its
// subs in natural branch order, whatever order git listed them in.
func TestFamilyFocusOrder(t *testing.T) {
	bot := famRow("/r", "/r/wt/bot", "dependabot/npm_and_yarn/x", 0)
	bot.Issue = 2961
	m := Model{activity: activity.NewTracker(), allRows: []Row{
		famRow("/r", "/r/wt/2964", "2964-c", 2961),
		famRow("/r", "/r/wt/10000", "10000-z", 2961),
		bot,
		famRow("/r", "/r/wt/2962", "2962-a", 2961),
	}}
	m.familyView, m.familyRoot = familyFocus, "/r/wt/bot"
	m.applyFilter()
	var got []string
	for _, r := range m.rows {
		got = append(got, r.Worktree.Path)
	}
	if want := "/r/wt/bot,/r/wt/2962,/r/wt/2964,/r/wt/10000"; strings.Join(got, ",") != want {
		t.Errorf("order %s, want %s", strings.Join(got, ","), want)
	}
}

func TestNaturalCompare(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"999-x", "1000-y", -1},
		{"2962-a", "2962-b", -1},
		{"r2", "r10", -1},
		{"abc", "abc", 0},
		{"ab", "abc", -1},
		{"007", "7", 0},
	} {
		if got := naturalCompare(tc.a, tc.b); got != tc.want {
			t.Errorf("naturalCompare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

// TestSortRowsAllView: in every view a family is one block, parent first, and
// blocks follow natural branch order; orphan subs are grouped together.
func TestSortRowsAllView(t *testing.T) {
	bot := famRow("/r", "/r/wt/bot", "dependabot/x", 0)
	bot.Issue = 2961
	m := Model{activity: activity.NewTracker(), allRows: []Row{
		famRow("/r", "/r/wt/2898-org", "2898-org", 0),
		famRow("/r", "/r/wt/2900", "2900-r6", 2898),
		famRow("/r", "/r/wt/2931", "2931-mfa", 0),
		famRow("/r", "/r/wt/2962", "2962-a", 2961),
		famRow("/r", "/r/wt/2963", "2963-b", 2961),
		famRow("/r", "/r/wt/3001", "3001-orphan", 2999),
		famRow("/r", "/r/wt/2000", "2000-orphan", 2999),
		bot,
		famRow("/r", "/r/wt/staging", "staging", 0),
		famRow("/sub", "/sub/wt/1", "1-first-in-submodule", 0),
	}}
	m.applyFilter()
	var got []string
	for _, r := range m.rows {
		got = append(got, r.Worktree.Path)
	}
	want := strings.Join([]string{
		"/r/wt/2000", "/r/wt/3001", // orphans of #2999, placed by 2000-orphan
		"/r/wt/2898-org", "/r/wt/2900",
		"/r/wt/2931",
		"/r/wt/bot", "/r/wt/2962", "/r/wt/2963", // placed by "dependabot/x"
		"/r/wt/staging",
		"/sub/wt/1",
	}, ",")
	if strings.Join(got, ",") != want {
		t.Errorf("order\n got %s\nwant %s", strings.Join(got, ","), want)
	}
}

// TestBuildFamiliesDuplicateIssue: when several worktrees claim one issue, the
// parent is chosen by override, then a bare-number branch, then branch order —
// never by the order git lists worktrees in.
func TestBuildFamiliesDuplicateIssue(t *testing.T) {
	sub := famRow("/r", "/r/wt/2900", "2900-r6", 2898)
	org := famRow("/r", "/r/wt/org", "2898-organizations", 0)
	redate := famRow("/r", "/r/wt/redate", "2898-redate-r1-r2", 0)

	for _, rows := range [][]Row{{org, redate, sub}, {redate, org, sub}} {
		fam := buildFamilies(rows)
		if f := fam["/r/wt/org"]; f.Role != roleParent || f.Subs != 1 {
			t.Errorf("org = %+v, want parent of 1", f)
		}
		if f, ok := fam["/r/wt/redate"]; ok {
			t.Errorf("redate = %+v, want no family", f)
		}
	}

	bare := famRow("/r", "/r/wt/bare", "ds/2898", 0)
	if f := buildFamilies([]Row{org, bare, sub})["/r/wt/bare"]; f.Role != roleParent {
		t.Errorf("bare-number branch = %+v, want parent", f)
	}

	redate.IssueOverride, redate.Issue = true, 2898
	if f := buildFamilies([]Row{org, bare, redate, sub})["/r/wt/redate"]; f.Role != roleParent {
		t.Errorf("override = %+v, want parent", f)
	}
}

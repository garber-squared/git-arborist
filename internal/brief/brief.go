// Package brief gathers what a tile shows in place of its pane when no agent
// is in it: the open pull request's state, or, without one, the build of the
// branch's pushed commit and where the branch stands against its base.
package brief

import (
	"bytes"
	_ "embed"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

//go:embed tile-brief.sh
var script string

// CheckState is a check's outcome, collapsed to what a tile distinguishes.
type CheckState string

const (
	CheckPass    CheckState = "pass"
	CheckFail    CheckState = "fail"
	CheckPending CheckState = "pending"
	CheckSkip    CheckState = "skip"
)

// Check is one CI check run or commit status.
type Check struct {
	State  CheckState
	Name   string
	Detail string // a status's description or a check run's title; may be ""
}

// Commit is a commit as a tile shows it.
type Commit struct {
	SHA     string
	At      time.Time
	Subject string
}

// Brief is one lookup. PR is non-zero for a pull request's brief and zero for
// a branch's; the fields under each heading are only set in that mode.
type Brief struct {
	Head   Commit
	Checks []Check

	// Pull request.
	PR             int
	Title          string
	Draft          bool
	Mergeable      string // MERGEABLE, CONFLICTING, UNKNOWN
	MergeState     string // CLEAN, BLOCKED, BEHIND, DIRTY, UNSTABLE, HAS_HOOKS, UNKNOWN, DRAFT
	ReviewDecision string // APPROVED, REVIEW_REQUIRED, CHANGES_REQUESTED, "" (none required)
	Additions      int
	Deletions      int
	Files          int
	Commits        int
	Comments       int

	// Base is the PR's base, or the branch's (see BaseGuessed).
	Base string
	// BaseGuessed reports that a branch without a PR had no gh-merge-base,
	// so Base is the likeliest candidate rather than a recorded fact.
	BaseGuessed bool

	// Branch.
	Pushed   string // the upstream commit, "" when the branch has none
	Unpushed int    // local commits not on the upstream
	Unpulled int    // upstream commits not here
	HasBase  bool   // Ahead/Behind/Insertions/Deletions are known
	Ahead    int    // commits on the branch and not on Base
	Behind   int    // commits on Base and not on the branch
	Inserted int
	Deleted  int
	Changed  int // files changed against Base
}

// IsPR reports whether b describes a pull request rather than a branch.
func (b *Brief) IsPR() bool { return b != nil && b.PR != 0 }

// ForPR fetches the brief of pull request number pr, running gh in dir.
func ForPR(dir string, pr int) (*Brief, error) {
	return run(dir, "pr", strconv.Itoa(pr))
}

// ForBranch fetches the brief of the branch checked out in dir.
func ForBranch(dir string) (*Brief, error) {
	return run(dir, "branch")
}

func run(dir string, args ...string) (*Brief, error) {
	cmd := exec.Command("bash", append([]string{"-c", script, "tile-brief.sh"}, args...)...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(strings.SplitN(msg, "\n", 2)[0])
		}
		return nil, err
	}
	return parse(string(out)), nil
}

// parse reads the script's tab-separated records. Unknown or short records
// are skipped, so a later script can add fields without breaking an older
// binary.
func parse(out string) *Brief {
	b := &Brief{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		n := func(i int) int {
			if i >= len(f) {
				return 0
			}
			v, _ := strconv.Atoi(f[i])
			return v
		}
		s := func(i int) string {
			if i >= len(f) {
				return ""
			}
			return f[i]
		}
		switch f[0] {
		case "pr":
			if len(f) < 8 {
				continue
			}
			b.PR = n(1)
			b.Base = s(2)
			b.Draft = s(3) == "true"
			b.Mergeable = s(4)
			b.MergeState = s(5)
			b.ReviewDecision = s(6)
			b.Title = s(7)
		case "size":
			b.Additions, b.Deletions, b.Files, b.Commits, b.Comments = n(1), n(2), n(3), n(4), n(5)
		case "head":
			if len(f) < 4 {
				continue
			}
			b.Head = Commit{SHA: s(1), At: time.Unix(int64(n(2)), 0), Subject: s(3)}
		case "check":
			if len(f) < 3 {
				continue
			}
			b.Checks = append(b.Checks, Check{State: CheckState(s(1)), Name: s(2), Detail: s(3)})
		case "base":
			b.Base = s(1)
			b.BaseGuessed = s(2) == "guess"
		case "pushed":
			if s(1) != "-" {
				b.Pushed = s(1)
			}
			b.Unpushed, b.Unpulled = n(2), n(3)
		case "branch":
			b.HasBase = true
			b.Ahead, b.Behind = n(1), n(2)
		case "diff":
			b.Inserted, b.Deleted, b.Changed = n(1), n(2), n(3)
		}
	}
	return b
}

// Tally counts checks by state.
func (b *Brief) Tally() map[CheckState]int {
	t := make(map[CheckState]int)
	for _, c := range b.Checks {
		t[c.State]++
	}
	return t
}

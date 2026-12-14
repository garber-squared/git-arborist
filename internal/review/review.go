// Package review gathers the comments AI reviewers left on a pull request, by
// running the embedded ai-review-comments.sh. The script stays a script so it
// can still be run by hand; embedding it means arborist never depends on where
// a copy happens to live.
package review

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

//go:embed ai-review-comments.sh
var script string

// Comments returns the AI review comments on PR number pr that are still
// unresolved and unanswered, formatted as the script prints them, or "" when
// there are none. The script
// runs in dir, so gh resolves the repository from that checkout: a submodule's
// worktree reads its own repository's PR.
func Comments(dir string, pr int) (string, error) {
	// bash -c rather than the script on stdin: the commands in it inherit
	// stdin, and one that reads it would swallow the rest of the script.
	cmd := exec.Command("bash", "-c", script, "ai-review-comments.sh", strconv.Itoa(pr))
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", errors.New(strings.SplitN(msg, "\n", 2)[0])
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

//go:embed copilot-review-status.sh
var copilotScript string

// CopilotState is where Copilot's review of a PR stands.
type CopilotState string

const (
	CopilotNone    CopilotState = "none"    // never requested, never reviewed
	CopilotPending CopilotState = "pending" // requested, not yet posted
	CopilotDone    CopilotState = "done"    // reviewed the current head commit
	CopilotStale   CopilotState = "stale"   // reviewed an earlier commit only
)

// CopilotStatus is one poll of Copilot's review of a PR.
type CopilotStatus struct {
	State CopilotState
	// Unanswered counts Copilot's threads that are unresolved, not dealt with
	// (outdated, or replied to by the gh user), and that no person has
	// replied to.
	Unanswered int
	// Resolved is how many dealt-with Copilot threads this poll resolved.
	Resolved int
	// Threads are the ids of the Unanswered threads, so a caller can tell a
	// new comment from one it has already acted on.
	Threads []string
	// Comments describe the Unanswered threads, in the same order as Threads.
	Comments []CopilotComment
}

// CopilotComment is an unanswered Copilot thread as a tile lists it.
type CopilotComment struct {
	Path string // the file it comments on
	Text string // the first non-blank line of Copilot's comment
}

// Copilot polls Copilot's review of PR number pr with the embedded
// copilot-review-status.sh, run in dir so gh resolves that checkout's
// repository. It writes to GitHub: the script resolves every unresolved
// Copilot thread on the PR that is outdated or that the gh user replied in.
func Copilot(dir string, pr int) (CopilotStatus, error) {
	cmd := exec.Command("bash", "-c", copilotScript, "copilot-review-status.sh", strconv.Itoa(pr))
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return CopilotStatus{}, errors.New(strings.SplitN(msg, "\n", 2)[0])
		}
		return CopilotStatus{}, err
	}
	return parseCopilot(string(out))
}

// parseCopilot reads the script's "<state> <unanswered> <resolved>" line and
// the "<thread id>\t<path>\t<text>" lines that follow it.
func parseCopilot(out string) (CopilotStatus, error) {
	bad := fmt.Errorf("unexpected copilot status %q", strings.TrimSpace(out))
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var threads []string
	var comments []CopilotComment
	for _, l := range lines[1:] {
		f := strings.SplitN(strings.TrimRight(l, "\r"), "\t", 3)
		id := strings.TrimSpace(f[0])
		if id == "" {
			continue
		}
		var c CopilotComment
		if len(f) > 1 {
			c.Path = f[1]
		}
		if len(f) > 2 {
			c.Text = strings.TrimSpace(f[2])
		}
		threads = append(threads, id)
		comments = append(comments, c)
	}
	fields := strings.Fields(lines[0])
	if len(fields) != 3 {
		return CopilotStatus{}, bad
	}
	unanswered, err1 := strconv.Atoi(fields[1])
	resolved, err2 := strconv.Atoi(fields[2])
	if err1 != nil || err2 != nil {
		return CopilotStatus{}, bad
	}
	switch s := CopilotState(fields[0]); s {
	case CopilotNone, CopilotPending, CopilotDone, CopilotStale:
		if len(threads) != unanswered {
			return CopilotStatus{}, bad
		}
		return CopilotStatus{State: s, Unanswered: unanswered, Resolved: resolved, Threads: threads, Comments: comments}, nil
	}
	return CopilotStatus{}, bad
}

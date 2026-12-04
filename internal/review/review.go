// Package review gathers the comments AI reviewers left on a pull request, by
// running the embedded ai-review-comments.sh. The script stays a script so it
// can still be run by hand; embedding it means arborist never depends on where
// a copy happens to live.
package review

import (
	"bytes"
	_ "embed"
	"errors"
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

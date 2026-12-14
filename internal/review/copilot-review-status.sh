#!/usr/bin/env bash
# Usage: copilot-review-status.sh [<pr-number>]
#
# Resolves the Copilot review threads that have been dealt with, then prints
# one line describing Copilot's review of a pull request, followed by each
# unanswered thread on a line of its own, tab-separated:
#
#   <state> <unanswered> <resolved>
#   <thread id>\t<file path>\t<first line of the comment>...
#
# state is one of
#   none     Copilot has neither been asked for a review nor left one
#   pending  a Copilot review is requested and not yet posted
#   done     Copilot has reviewed the PR's current head commit
#   stale    Copilot reviewed an earlier commit and is not reviewing again
# unanswered counts Copilot's review threads that are unresolved, not dealt
# with, and that no person has replied to (otherwise the same rule as
# ai-review-comments.sh).
# resolved is how many Copilot threads this run resolved. A thread counts as
# dealt with when
#   - it is outdated: the lines it comments on have changed, or
#   - the gh user running this (GraphQL `viewer`) has replied in it,
# and it is left out of unanswered even if resolving it failed.
#
# COPILOT_DRY_RUN=1 lists the ids it would resolve on stderr instead.
#
# "pending" comes from the review request: GitHub clears it when Copilot posts
# its review. Its Actions run ("Running Copilot Code Review") is not used: it
# is absent from `gh pr checks`, and a successful run can post nothing.
#
# Run it inside a checkout: gh fills {owner}/{repo} from the current
# directory's remote, and the PR defaults to the checked-out branch's.
#
# arborist embeds this script (internal/review) and polls it every 60s for
# each worktree with an open PR.
set -euo pipefail

pr=${1:-$(gh pr view --json number --jq .number)}

# First line: "<state> <unanswered>"; then "resolve <id>" for each unresolved
# Copilot thread that has been dealt with, to be resolved below, and
# "open <id>" for each unanswered one, passed through.
out=$(gh api graphql -F owner='{owner}' -F name='{repo}' -F pr="$pr" -f query='
query($owner: String!, $name: String!, $pr: Int!) {
  viewer { login }
  repository(owner: $owner, name: $name) {
    pullRequest(number: $pr) {
      headRefOid
      reviewRequests(first: 50) {
        nodes { requestedReviewer { ... on Bot { login } } }
      }
      reviews(last: 100) {
        nodes { author { login } commit { oid } }
      }
      reviewThreads(first: 100) {
        nodes {
          id
          isResolved
          isOutdated
          comments(first: 50) { nodes { author { login __typename } path body } }
        }
      }
    }
  }
}' --jq '
  def copilot: (. // "") | test("^copilot-pull-request-reviewer");
  .data.viewer.login as $me
  | .data.repository.pullRequest
  | ([.reviewRequests.nodes[].requestedReviewer.login | copilot] | any) as $requested
  | ([.reviews.nodes[] | select(.author.login | copilot)] | last) as $last
  | (if $requested then "pending"
     elif $last == null then "none"
     elif $last.commit.oid == .headRefOid then "done"
     else "stale" end) as $state
  | [.reviewThreads.nodes[]
     | select(.isResolved | not)
     | select(.comments.nodes[0].author.login | copilot)
     | .dealt = (.isOutdated
                 or (.comments.nodes[1:] | any((.author.login // "") == $me)))] as $open
  | [$open[]
     | select(.dealt | not)
     | select(.comments.nodes[1:] | all((.author.__typename // "") == "Bot"))
     | "\(.id)\t\(.comments.nodes[0].path // "")\t\(.comments.nodes[0].body // "" | split("\n") | map(select(test("\\S"))) | (.[0] // "") | .[0:200])"] as $unanswered
  | "\($state) \($unanswered | length)",
    ($open[] | select(.dealt) | "resolve \(.id)"),
    ($unanswered[] | "open \(.)")
')

status=$(head -n1 <<<"$out")
resolved=0
while read -r id; do
  if [[ -n ${COPILOT_DRY_RUN:-} ]]; then
    echo "would resolve $id" >&2
    continue
  fi
  # A failure (no write access to the repo, a race with someone resolving it
  # by hand) is not fatal: the thread is already left out of the count.
  ok=$(gh api graphql -F id="$id" -f query='
mutation($id: ID!) { resolveReviewThread(input: {threadId: $id}) { thread { isResolved } } }' \
    --jq '.data.resolveReviewThread.thread.isResolved' 2>/dev/null) || true
  if [[ $ok == true ]]; then
    resolved=$((resolved + 1))
  fi
done < <(sed -n 's/^resolve //p' <<<"$out")

echo "$status $resolved"
sed -n 's/^open //p' <<<"$out"

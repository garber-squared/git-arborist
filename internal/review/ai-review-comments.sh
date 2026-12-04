#!/usr/bin/env bash
# Usage: ai-review-comments.sh [<pr-number> [<review-id>...]]
#
# Lists the comments the AI reviewers (Copilot, Codex) left on a pull request
# that still need attention, as links an agent can follow: only threads that
# are unresolved and that nobody has answered (no reply by a person). Run it
# inside a checkout of the repository:
#   - the repository is the one gh resolves from the current directory (its
#     remote, or `gh repo set-default`); GH_REPO=owner/name overrides it
#   - the PR defaults to the one for the checked-out branch
#   - review ids, when given, limit the list to threads those reviews opened
#
# arborist embeds this script (internal/review) and runs it for the R / P keys.
set -euo pipefail

repo=${GH_REPO:-$(gh repo view --json nameWithOwner --jq .nameWithOwner)}

if [[ $# -gt 0 ]]; then
  pr=$1; shift
else
  pr=$(gh pr view --json number --jq .number)
fi
# Review ids as a JSON array for jq; [] means every review.
reviews="[$(IFS=,; echo "$*")]"

# One tab-separated line per open thread: reviewer, title, path, url.
#
# - A thread counts as answered once anyone but a bot has replied; a bot
#   replying to itself answers nothing.
# - Codex puts a bold title on its comment. Copilot's inline comments have
#   none: their titles are the link texts in its review summary, which point at
#   each comment's #discussion_r<id>. Failing both, the comment's first line.
threads=$(gh api graphql --paginate \
  -F owner="${repo%%/*}" -F name="${repo#*/}" -F pr="$pr" \
  -f query='
query($owner: String!, $name: String!, $pr: Int!, $endCursor: String) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $pr) {
      reviewThreads(first: 100, after: $endCursor) {
        pageInfo { hasNextPage endCursor }
        nodes {
          isResolved
          isOutdated
          path
          comments(first: 50) {
            nodes {
              author { login __typename }
              url
              body
              pullRequestReview { databaseId body }
            }
          }
        }
      }
    }
  }
}' --jq "
  .data.repository.pullRequest.reviewThreads.nodes[]
  | select(.isResolved | not)
  | .comments.nodes as \$c
  | (\$c[0].author // {}) as \$by
  | select(\$by.__typename == \"Bot\")
  | select(\$c[1:] | all((.author.__typename // \"\") == \"Bot\"))
  | select($reviews == [] or ($reviews | index(\$c[0].pullRequestReview.databaseId)))
  | \$c[0] as \$first
  | (\$first.url | capture(\"discussion_r(?<id>[0-9]+)\").id) as \$id
  | (
      (\$first.body | split(\"\n\") | map(select(startswith(\"**\"))) | first
        | select(. != null)
        | gsub(\"<[^>]*>|!\\\\[[^]]*\\\\]\\\\([^)]*\\\\)|\\\\*\\\\*\"; \"\") | gsub(\"^\\\\s+\"; \"\"))
      // ((\$first.pullRequestReview.body // \"\")
        | capture(\"\\\\[(?<t>[^]]+)\\\\]\\\\([^)]*#discussion_r\" + \$id + \"\\\\)\").t)
      // (\$first.body | split(\"\n\") | first | .[0:120])
    ) as \$title
  | [\$by.login, \$title + (if .isOutdated then \" (outdated)\" else \"\" end), .path, \$first.url]
  | map(gsub(\"\t\"; \" \")) | join(\"\t\")
")

[[ -z $threads ]] && exit 0

echo "# Unresolved, unanswered AI review comments on $repo#$pr"
sort -s -t $'\t' -k1,1 <<<"$threads" | awk -F'\t' '
  $1 != who { print "\n## " $1; who = $1 }
  { print "- " $2 "\n  [" $3 "]: " $4 }'

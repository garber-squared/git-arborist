#!/usr/bin/env bash
# Usage: tile-brief.sh pr <number>
#        tile-brief.sh branch
#
# Prints what arborist shows on the tile of a worktree that has no agent in
# its pane, one tab-separated record per line. Run it inside the worktree: gh
# fills {owner}/{repo} from the checkout's remote.
#
# pr <number>, for an open pull request:
#   pr      <number> <base> <draft> <mergeable> <mergeStateStatus> <reviewDecision> <title>
#   size    <additions> <deletions> <files> <commits> <comments>
#   head    <sha> <unix time> <subject>
#   check   <pass|fail|pending|skip> <name> <detail>     (one per check)
#
# branch, for a branch without an open pull request:
#   base    <branch> <gh|guess>
#   pushed  <sha or -> <unpushed> <unpulled>
#   branch  <ahead of base> <behind base>
#   diff    <insertions> <deletions> <files>
#   head    <sha> <unix time> <subject>
#   check   <pass|fail|pending|skip> <name> <detail>     (on the pushed commit)
#
# The base is the branch's gh-merge-base (set by `gh issue develop --base`
# and honoured by `gh pr create`); without one it is guessed as the
# main/master/staging/develop/release-* branch the fewest commits behind HEAD.
set -euo pipefail

tab=$'\t'

head_record() {
  git log -1 --format="head${tab}%h${tab}%ct${tab}%s" HEAD
}

if [[ ${1:-} == pr ]]; then
  gh pr view "$2" --json number,title,baseRefName,isDraft,mergeable,mergeStateStatus,reviewDecision,additions,deletions,changedFiles,commits,comments,statusCheckRollup --jq '
    def clean: tostring | gsub("[\t\n]"; " ");
    def norm:
      if .__typename == "CheckRun" then
        (if .status != "COMPLETED" then "pending"
         elif .conclusion == "SUCCESS" then "pass"
         elif (.conclusion == "SKIPPED" or .conclusion == "NEUTRAL") then "skip"
         else "fail" end)
      else
        (.state | ascii_downcase
         | if . == "success" then "pass"
           elif (. == "pending" or . == "expected") then "pending"
           else "fail" end)
      end;
    "pr\t\(.number)\t\(.baseRefName)\t\(.isDraft)\t\(.mergeable)\t\(.mergeStateStatus)\t\(.reviewDecision // "")\t\(.title | clean)",
    "size\t\(.additions)\t\(.deletions)\t\(.changedFiles)\t\(.commits | length)\t\(.comments | length)",
    (.commits | last // empty
      | "head\t\(.oid[0:9])\t\(.committedDate | fromdateiso8601)\t\(.messageHeadline | clean)"),
    (.statusCheckRollup[]?
      | "check\t\(norm)\t\((.name // .context) | clean)\t\((.description // "") | clean)")
  '
  exit
fi

branch=$(git symbolic-ref --quiet --short HEAD || true)

base=""
how=gh
if [[ -n $branch ]]; then
  base=$(git config "branch.$branch.gh-merge-base" || true)
fi
if [[ -z $base ]]; then
  how=guess
  best=""
  for ref in $(git for-each-ref --sort=-committerdate --format='%(refname:short)' refs/remotes/origin |
    grep -E '^origin/(main|master|staging|develop|release[-/][^/]+)$' | head -n 8); do
    [[ $ref == "origin/$branch" ]] && continue
    n=$(git rev-list --count "$ref..HEAD" 2>/dev/null) || continue
    if [[ -z $best || $n -lt $best ]]; then
      best=$n
      base=${ref#origin/}
    fi
  done
fi
if [[ -n $base ]]; then
  printf 'base\t%s\t%s\n' "$base" "$how"
fi

pushed=$(git rev-parse --verify --quiet '@{upstream}' || true)
if [[ -n $pushed ]]; then
  read -r unpulled unpushed < <(git rev-list --left-right --count '@{upstream}...HEAD')
  printf 'pushed\t%s\t%s\t%s\n' "${pushed:0:9}" "$unpushed" "$unpulled"
else
  printf 'pushed\t-\t0\t0\n'
fi

baseref=""
if [[ -n $base ]]; then
  if git rev-parse --verify --quiet "origin/$base" >/dev/null; then
    baseref=origin/$base
  elif git rev-parse --verify --quiet "$base" >/dev/null; then
    baseref=$base
  fi
fi
if [[ -n $baseref ]]; then
  read -r behind ahead < <(git rev-list --left-right --count "$baseref...HEAD")
  printf 'branch\t%s\t%s\n' "$ahead" "$behind"
  stat=$(git diff --shortstat "$baseref...HEAD")
  files=$(grep -oE '[0-9]+ files? changed' <<<"$stat" | grep -oE '^[0-9]+' || echo 0)
  ins=$(grep -oE '[0-9]+ insertions?' <<<"$stat" | grep -oE '^[0-9]+' || echo 0)
  del=$(grep -oE '[0-9]+ deletions?' <<<"$stat" | grep -oE '^[0-9]+' || echo 0)
  printf 'diff\t%s\t%s\t%s\n' "$ins" "$del" "$files"
fi

head_record

# The build of a branch without a PR: commit statuses (deploys such as Vercel)
# and check runs on the commit that was pushed. Workflows triggered only by
# pull requests have nothing to report here.
if [[ -n $pushed ]]; then
  gh api "repos/{owner}/{repo}/commits/$pushed/status" --jq '
    def clean: tostring | gsub("[\t\n]"; " ");
    .statuses[]
    | "check\t\(.state | if . == "success" then "pass" elif . == "pending" then "pending" else "fail" end)\t\(.context | clean)\t\((.description // "") | clean)"'
  gh api "repos/{owner}/{repo}/commits/$pushed/check-runs" --jq '
    def clean: tostring | gsub("[\t\n]"; " ");
    .check_runs[]
    | "check\t\(if .status != "completed" then "pending"
                elif .conclusion == "success" then "pass"
                elif (.conclusion == "skipped" or .conclusion == "neutral") then "skip"
                else "fail" end)\t\(.name | clean)\t\((.output.title // "") | clean)"'
fi

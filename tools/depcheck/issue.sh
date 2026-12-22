#!/usr/bin/env bash
# Keeps one "Dependencies need a decision" issue in step with a depcheck report:
#   tools/depcheck/issue.sh report.md
# Same findings as last time: nothing happens, also when someone closed it.
set -euo pipefail
report=$1
title="Dependencies need a decision"

grep -q '^Checked [1-9]' "$report" || { echo "issue.sh: $report is not a depcheck report" >&2; exit 1; }
key=$(grep '^<!-- depcheck-key: ' "$report" || true) # absent when there are no findings

# Only issues this workflow opened: anyone can open one with the same title.
# REST, because `gh issue list --author app/...` ignores which app is named.
list=$(gh api --paginate 'repos/{owner}/{repo}/issues?state=all&per_page=100&creator=github-actions%5Bbot%5D')
issue=$(jq -sc --arg t "$title" '[add[] | select(.title == $t and .user.login == "github-actions[bot]"
  and .pull_request == null)] | max_by(.number) // empty' <<<"$list")

if [ -z "$issue" ]; then
  [ -z "$key" ] || gh issue create --title "$title" --label needs-triage --body-file "$report"
  exit 0
fi
number=$(jq -r .number <<<"$issue")
state=$(jq -r .state <<<"$issue")

if [ -z "$key" ]; then
  if [ "$state" = open ]; then
    # The new body has no key, so findings that come back reopen the issue.
    gh issue edit "$number" --body-file "$report"
    gh issue close "$number"
  fi
elif ! jq -r .body <<<"$issue" | grep -qF -- "$key"; then
  [ "$state" = open ] || gh issue reopen "$number"
  gh issue edit "$number" --body-file "$report" --add-label needs-triage
fi

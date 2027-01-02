#!/usr/bin/env bash
set -euo pipefail

# Only a successful push to this repository's main on this exact commit can
# satisfy the release gate. Missing data or a GitHub outage means test locally
# in the tag workflow. No cached build or PR artifact can serve as proof.
repo="repos/$GITHUB_REPOSITORY/actions"
runs="$repo/workflows/race.yml/runs?event=push&branch=main&head_sha=$GITHUB_SHA&per_page=1"

reuse_main() {
  local result id jobs
  # Main and its tag often arrive seconds apart. Wait alongside packaging
  # for the matching run, never for an unrelated commit or indefinitely.
  while (( SECONDS < 720 )); do
    result=$(gh api "$runs" | jq -c '.workflow_runs[0]') || return 1
    if [[ "$result" == null && $SECONDS -lt 30 ]]; then
      sleep 5
      continue
    fi
    jq -e --arg repo "$GITHUB_REPOSITORY" --arg sha "$GITHUB_SHA" '
      .event == "push" and .head_branch == "main" and
      .path == ".github/workflows/race.yml" and .head_sha == $sha and
      .repository.full_name == $repo and .head_repository.full_name == $repo' <<< "$result" >/dev/null || return 1
    id=$(jq -er '.id | numbers' <<< "$result") || return 1
    case $(jq -r '.status' <<< "$result") in
      completed) break ;;
      queued|in_progress|waiting|pending) sleep 15 ;;
      *) return 1 ;;
    esac
  done
  jq -e '.status == "completed" and .conclusion == "success"' <<< "$result" >/dev/null || return 1
  jobs=$(gh api "$repo/runs/$id/jobs?filter=latest") || return 1
  jq -e --arg sha "$GITHUB_SHA" '
    [.jobs[] | select(.head_sha == $sha and .conclusion == "success" and
      any(.steps[]; .name == "Run race shard" and .conclusion == "success")) | .name] | sort ==
    ["Race (desktop-ai)", "Race (desktop-other)", "Race (packages)"]' <<< "$jobs" >/dev/null || return 1
  echo "Reusing all three race checks for $GITHUB_SHA from run $id."
}

if reuse_main; then
  echo 'verified=true' >> "$GITHUB_OUTPUT"
else
  echo 'Running the complete race suite for this tag.'
  echo 'verified=false' >> "$GITHUB_OUTPUT"
fi

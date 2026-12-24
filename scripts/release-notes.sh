#!/bin/sh
# Prints the GitHub Release notes for HEAD of the current git repository (KIN-236), used by
# .github/workflows/release.yml:   release-notes.sh [-v NEXT_VERSION] [-r REPO_URL] > notes.md
# The range starts at the highest stable tag vX.Y.Z not on HEAD (the release job runs after tagging HEAD); it need
# not be an ancestor (a dry run on dev, where release tags sit on main's merge commits). No tag = all history.
# It collects the pull requests merged in the range from the merge commits ("Merge pull request #n from ..."), their
# title/body/labels from one read-only `gh pr list` call (the merge commit stands in when gh cannot answer), the migration files added and the commit
# messages, and lets cmd/release-notes classify and format them.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
version='' repo=${GITHUB_SERVER_URL:+$GITHUB_SERVER_URL/${GITHUB_REPOSITORY:-}}
while getopts v:r: opt; do
  case $opt in
    v) version=$OPTARG ;;
    r) repo=$OPTARG ;;
    *) echo "usage: release-notes.sh [-v NEXT_VERSION] [-r REPO_URL]" >&2; exit 2 ;;
  esac
done

stable='^v[0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*$'
base=$(git tag -l --no-contains HEAD | grep "$stable" | sort -V | tail -n1 || true)
if [ -n "$base" ]; then
  range="$base..HEAD"
else
  range=HEAD
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
git log --format=%B "$range" >"$work/commits"
# The first release (no base tag) has nothing to upgrade from: no migration note then.
: >"$work/migrations"
[ -z "$base" ] || git diff --name-only --diff-filter=A "$base" HEAD -- internal/platform/db/migrations >"$work/migrations"

# The merged PRs in the range, from the merge commits: "<sha> <number> <branch>"; the release PR into main
# (from dev or release/*) is left out. Their details come from one `gh pr list` call; a PR gh does not return (or no gh at all) is described
# by its merge commit instead (title = first body line, head branch from the subject).
git log --merges --format='%H %s' "$range" |
  sed -n 's/^\([0-9a-f]*\) Merge pull request #\([0-9]*\) from [^/]*\/\(.*\)$/\1 \2 \3/p' |
  awk '$3 != "dev" && $3 !~ /^release\//' >"$work/merges"
since=''
if [ -n "$base" ]; then
  # GitHub compares merged:>= in UTC; a day earlier is safe, the merge commits decide which PRs are kept.
  since=$(TZ=UTC git log -1 --date=format-local:%Y-%m-%d --format=%cd "$base^{commit}")
  since=$(date -u -d "$since -1 day" +%Y-%m-%d 2>/dev/null || echo "$since")
fi
if ! gh pr list --state merged --limit 1000 ${since:+--search "merged:>=$since"} \
  --json number,title,body,labels,author,headRefName,baseRefName >"$work/gh.json" 2>"$work/gh.err"; then
  echo "release-notes.sh: gh pr list failed ($(head -c 200 "$work/gh.err")); using the merge commits only" >&2
  echo '[]' >"$work/gh.json"
fi
while read -r sha number branch; do
  title=$(git log -1 --format=%b "$sha" | sed -n '/./{p;q;}')
  jq -n --argjson n "$number" --arg t "$title" --arg h "$branch" \
    '{number: $n, title: $t, body: "", labels: [], author: {login: "", is_bot: false}, headRefName: $h, baseRefName: ""}'
done <"$work/merges" >"$work/git.ndjson" # a file, not a pipe: set -e sees a failing jq (no pipefail in sh)
jq -s --slurpfile gh "$work/gh.json" \
  'map(. as $git | ($gh[0] | map(select(.number == $git.number)) | first) // $git)' "$work/git.ndjson" >"$work/prs.json"

compare=''
[ -n "$base" ] && [ -n "$version" ] && compare="$base...$version"

# Hand-written highlights for this version (docs/guide/ci-and-releases.md, KIN-295), read from the released commit.
set --
if [ -n "$version" ] && git cat-file -e "HEAD:docs/releases/$version.md" 2>/dev/null; then
  git show "HEAD:docs/releases/$version.md" >"$work/highlights.md"
  set -- -highlights "$work/highlights.md"
fi
(cd "$here/.." && go run ./cmd/release-notes -prs "$work/prs.json" -migrations "$work/migrations" \
  -commits "$work/commits" "$@" -repo "$repo" -compare "$compare")

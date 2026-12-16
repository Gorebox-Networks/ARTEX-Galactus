#!/usr/bin/env bash
# Keeps links in this fork pointing at the fork, not at upstream.
#
# Upstream merges (.github/workflows/upstream-sync.yml) bring back links to
# BaaRai/ARTEX: clone URLs, raw files, releases, images, the update check. The
# fork itself moved from cbk914 to Gorebox-Networks, so links to the old owner
# count too. This script lists every such link in the tracked files; --fix
# rewrites the mechanical ones (clone, blob, raw, releases, API, ghcr.io
# images, and every link to the old owner) in place.
#
# A link to upstream is allowed when:
#   - it names an upstream issue, pull request, commit, tree or advisory
#     (history that exists only upstream);
#   - its line carries the marker "fork-links: upstream" (in a comment), or
#     "fork-links: old-owner" for a deliberate link to the old owner (such as
#     images published before the move);
#   - its file is listed in ALLOWED_FILES below.
#
# Exit status: 0 when nothing is left to fix, 1 otherwise.
set -euo pipefail

FORK=Gorebox-Networks/ARTEX-Galactus
FORK_IMAGE=ghcr.io/gorebox-networks/artex-galactus
OLD_FORK='cbk914/ARTEX-Galactus'
UPSTREAM='BaaRai/ARTEX'

# Files that describe upstream on purpose.
ALLOWED_FILES=(
  CHANGELOG.md
  .github/workflows/upstream-sync.yml
  docs/galactus/UPSTREAM-PROVENANCE.md
  docs/galactus/IMPLEMENTATION-STATE.md
  docs/galactus/INTEGRATION-PLAN.md
  scripts/check-fork-links.sh
  scripts/test-check-fork-links.sh
)

fix=false
if [ "${1:-}" = "--fix" ]; then
  fix=true
elif [ $# -gt 0 ]; then
  echo "usage: $0 [--fix]" >&2
  exit 2
fi

cd "$(git rev-parse --show-toplevel)"

# A link to upstream: github.com, raw.githubusercontent.com, the REST API,
# "gh --repo", or upstream's container images. Any link to the fork's old
# owner (github.com, raw, API, --repo, ghcr.io/cbk914) counts as well.
link_re="(github\.com/${UPSTREAM}([/#.\"')> ]|\$)|githubusercontent\.com/${UPSTREAM}/|repos/${UPSTREAM}/|--repo ${UPSTREAM}([^-[:alnum:]_]|\$)|ghcr\.io/baarai/|${OLD_FORK}|ghcr\.io/cbk914/)"
# Links to upstream history, removed from a line before it is checked.
history_re="github\.com/${UPSTREAM}/(issues/[0-9]+|pull/[0-9]+|commit/[0-9a-f]{7,}|tree/[0-9a-f]{7,}|security/advisories/GHSA-[0-9a-z-]+)"

is_allowed_file() {
  local f
  for f in "${ALLOWED_FILES[@]}"; do
    [ "$1" = "$f" ] && return 0
  done
  return 1
}

rewrite() {
  sed -E -i \
    -e "s#${OLD_FORK}#${FORK}#g" \
    -e "s#ghcr\.io/cbk914/#ghcr.io/gorebox-networks/#g" \
    -e "s#https://github\.com/${UPSTREAM}\.git#https://github.com/${FORK}.git#g" \
    -e "s#github\.com/${UPSTREAM}/(blob|raw|releases|actions)#github.com/${FORK}/\1#g" \
    -e "s#raw\.githubusercontent\.com/${UPSTREAM}/#raw.githubusercontent.com/${FORK}/#g" \
    -e "s#api\.github\.com/repos/${UPSTREAM}/#api.github.com/repos/${FORK}/#g" \
    -e "s#--repo ${UPSTREAM}([^-[:alnum:]_]|\$)#--repo ${FORK}\1#g" \
    -e "s#ghcr\.io/baarai/artex-#${FORK_IMAGE}-#g" \
    -e "s#ghcr\.io/baarai/artex([^-[:alnum:]_]|\$)#${FORK_IMAGE}\1#g" \
    "$1"
}

found=0
while IFS= read -r f; do
  is_allowed_file "$f" && continue
  [ -f "$f" ] || continue
  if $fix; then
    # Only lines without the marker are rewritten.
    if grep -Eq "$link_re" "$f" && ! grep -qE "fork-links: (upstream|old-owner)" "$f"; then
      rewrite "$f"
    elif grep -Eq "$link_re" "$f"; then
      tmp=$(mktemp)
      while IFS= read -r line || [ -n "$line" ]; do
        if [[ "$line" == *"fork-links: upstream"* || "$line" == *"fork-links: old-owner"* ]]; then
          printf '%s\n' "$line"
        else
          printf '%s\n' "$line" > "$tmp.line"
          rewrite "$tmp.line"
          cat "$tmp.line"
        fi
      done < "$f" > "$tmp"
      cat "$tmp" > "$f"
      rm -f "$tmp" "$tmp.line"
    fi
  fi
  while IFS=: read -r n line; do
    [[ "$line" == *"fork-links: upstream"* || "$line" == *"fork-links: old-owner"* ]] && continue
    rest=$(printf '%s' "$line" | sed -E "s#${history_re}##g")
    if grep -Eq "$link_re" <<<"$rest"; then
      printf '%s:%s: %s\n' "$f" "$n" "$(printf '%s' "$line" | cut -c1-160)"
      found=$((found + 1))
    fi
  done < <(grep -nE "$link_re" "$f" || true)
done < <(git ls-files -z | tr '\0' '\n' | grep -vE '(^|/)(node_modules|vendor|testdata)/|\.(png|jpg|jpeg|gif|ico|svg|woff2?|ttf|zip|gz|pdf)$|^go\.(mod|sum)$|^docs/security/sbom/')

if [ "$found" -gt 0 ]; then
  echo
  echo "$found link(s) point at upstream ${UPSTREAM} or the old owner ${OLD_FORK} instead of ${FORK}."
  if $fix; then
    echo "The ones above need a manual fix, or the marker \"fork-links: upstream\" when the link is meant for upstream."
  else
    echo "Run scripts/check-fork-links.sh --fix, then fix the rest by hand or mark them \"fork-links: upstream\"."
  fi
  exit 1
fi
echo "No upstream links outside the allowed places."

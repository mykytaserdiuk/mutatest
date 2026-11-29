#!/usr/bin/env bash
# Helper for the feature loop (see SKILL.md). Short outputs, so agents need
# few tool calls and little context. Item IDs: v0.5-2 = section
# "## v0.5 — planned", item "### 2.".
#
#   loop.sh item <ID>              print one planned roadmap item of TODO.md
#   loop.sh items [vX.Y]           list open planned items (ID + heading)
#   loop.sh nextbug                next free B-number (B-numbers are never reused)
#   loop.sh gate | mt | snapshot | usage
#                                  same as .claude/skills/bugfix-loop/loop.sh
#                                  (own temp dir, so both loops can run at once)
#   loop.sh branch <ID> <N>        create + switch to loop-<ID>-round-<N>
#                                  (round 1 from master, N>1 from round N-1)
#   loop.sh commit <ID> <N> <verdict>
#                                  commit the round on its branch (never master)
#   loop.sh finish <ID> <N> <title>   (PR status report on stdin)
#                                  push the item's loop-* branches, open ONE PR
#                                  loop-<ID>-round-<N> -> master (never merges)
set -euo pipefail

root=$(git rev-parse --show-toplevel)
here=$(cd "$(dirname "$0")" && pwd)
bugfix="$here/../bugfix-loop/loop.sh"

die() { echo "loop.sh: $*" >&2; exit 1; }

checkid() { # <ID> -> "<version> <number>"
	[[ ${1:-} =~ ^(v[0-9]+\.[0-9]+)-([0-9]+)$ ]] || die "item ID must look like v0.5-2, got '${1:-}'"
	echo "${BASH_REMATCH[1]} ${BASH_REMATCH[2]}"
}

item() {
	local v n; read -r v n < <(checkid "${1:-}")
	local out
	out=$(awk -v v="$v" -v n="$n" '
		/^## /  { sec = (index($0, "## " v " ") == 1 && $0 ~ /planned/); on = 0 }
		/^### / { on = sec && index($0, "### " n ".") == 1 }
		on { line[++k] = $0 }
		END { while (k > 0 && line[k] ~ /^(---)?$/) k--; for (i = 1; i <= k; i++) print line[i] }
	' "$root/TODO.md")
	[ -n "$out" ] || die "item $1 not found under '## $v — planned' in TODO.md"
	echo "$out"
}

items() {
	local want=${1:-}
	awk -v want="$want" '
		/^## v[0-9]+\.[0-9]+ .*planned/ { v = $2; sec = (want == "" || v == want); next }
		/^## / { sec = 0 }
		sec && /^### [0-9]+\./ { n = $2; sub(/\.$/, "", n); t = $0; sub(/^### [0-9]+\. */, "", t); print v "-" n "  " t }
	' "$root/TODO.md"
}

nextbug() {
	local max
	max=$({
		cat "$root/TODO.md" "$root/IDEA.md" "$root/DECISIONS.md" "$root/README.md" 2>/dev/null || true
		git -C "$root" log --all --format=%B 2>/dev/null || true
	} | grep -oE '\bB[0-9]+\b' | sed 's/^B//' | sort -n | tail -1)
	echo "B$((${max:-0} + 1))"
}

shared() { # run a bugfix-loop helper with a separate temp dir
	[ -x "$bugfix" ] || die "$bugfix not found"
	export TMPDIR="${TMPDIR:-/tmp}/feature-loop"
	mkdir -p "$TMPDIR"
	exec "$bugfix" "$@"
}

# --- branches, commits and the pull request (owner's rules in CLAUDE.md) ---
# The loop may only create/push branches named loop-<ID>-round-<N>, commit
# on them and open one PR into master. It never merges, never touches master
# on the remote, never force-pushes.

loopbranch() { # <ID> <N> -> branch name, validated
	checkid "${1:-}" >/dev/null
	[[ ${2:-} =~ ^[1-9][0-9]*$ ]] || die "round must be a positive number, got '${2:-}'"
	echo "loop-$1-round-$2"
}

current() { git -C "$root" symbolic-ref --quiet --short HEAD || echo "(detached)"; }

branch() {
	local name; name=$(loopbranch "${1:-}" "${2:-}")
	cd "$root"
	[ -z "$(git status --porcelain)" ] || die "working tree not clean; commit or stash first (owner)"
	git show-ref --verify --quiet "refs/heads/$name" && die "branch $name already exists"
	local base=master
	if [ "$2" -gt 1 ]; then
		base="loop-$1-round-$(($2 - 1))"
		if ! git show-ref --verify --quiet "refs/heads/$base"; then
			git fetch --quiet origin "refs/heads/$base:refs/heads/$base" 2>/dev/null ||
				die "previous round's branch $base not found (locally or on origin)"
		fi
	fi
	git switch --quiet -c "$name" "$base"
	echo "on $name (from $base at $(git rev-parse --short HEAD))"
}

commit() {
	local name; name=$(loopbranch "${1:-}" "${2:-}")
	local verdict=${3:?usage: loop.sh commit <ID> <N> <verdict>}
	cd "$root"
	[ "$(current)" = "$name" ] || die "on '$(current)', expected $name"
	# New files only from code/test locations; anything else (coverage
	# files, logs, binaries, stray files) stops the commit for review.
	local f bad=() add=()
	while IFS= read -r f; do
		[ -z "$f" ] && continue
		if [[ $f =~ \.(cover|out|test|prof|log)$ ]]; then
			bad+=("$f")
		elif [[ $f =~ ^(internal|cmd|testdata)/ ]]; then
			add+=("$f")
		else
			bad+=("$f")
		fi
	done < <(git ls-files --others --exclude-standard)
	[ ${#bad[@]} -eq 0 ] || die "unexpected untracked files, not committing: ${bad[*]}"
	git add -u
	[ ${#add[@]} -eq 0 ] || git add -- "${add[@]}"
	if git diff --cached --quiet; then echo "nothing to commit on $name"; return 0; fi
	git commit --quiet -m "loop $1 round $2: $verdict" \
		-m "Automated feature-loop round (implementer -> reviewer -> recorder). Reports: .claude/feature-runs/." \
		-m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
	echo "committed $(git rev-parse --short HEAD) on $name"
}

finish() {
	local name; name=$(loopbranch "${1:-}" "${2:-}")
	local title=${3:?usage: loop.sh finish <ID> <N> <title>  (status report on stdin)}
	[ ! -t 0 ] || die "pipe the PR status report into stdin (see SKILL.md, 'PR status report')"
	cd "$root"
	git show-ref --verify --quiet "refs/heads/$name" || die "branch $name does not exist"
	[ -z "$(git status --porcelain --untracked-files=no)" ] || die "uncommitted changes; run loop.sh commit first"
	# The status report is the PR description; it is kept outside the repo.
	local body; body=$(mktemp "${TMPDIR:-/tmp}/loop-pr-XXXX")
	cat >"$body"
	[ -s "$body" ] || die "empty PR status report"
	grep -q 'Generated with \[Claude Code\]' "$body" ||
		printf '\n%s Generated with [Claude Code](https://claude.com/claude-code)\n' '🤖' >>"$body"
	local b
	for b in $(git for-each-ref --format='%(refname:short)' "refs/heads/loop-$1-round-*"); do
		[[ $b =~ ^loop-v[0-9]+\.[0-9]+-[0-9]+-round-[0-9]+$ ]] || die "refusing to push '$b'"
		git push --quiet -u origin "refs/heads/$b:refs/heads/$b" # never --force
		echo "pushed $b"
	done
	if command -v gh >/dev/null 2>&1; then
		local url
		url=$(gh pr list --head "$name" --base master --state open --json url --jq '.[0].url' 2>/dev/null || true)
		if [ -n "$url" ]; then
			gh pr comment "$url" --body-file "$body" # later run: status as a comment
			echo "PR already open, status report added as comment: $url"
		else
			gh pr create --base master --head "$name" --title "$title" --body-file "$body"
		fi
	else
		local repo
		repo=$(git remote get-url origin | sed -E 's#^(git@github\.com:|https://github\.com/)##; s#\.git$##')
		echo "gh is not installed: open the PR yourself (master <- $name)."
		echo "This link pre-fills title and status report:"
		python3 - "$repo" "$name" "$title" "$body" <<'PY'
import sys, urllib.parse
repo, head, title, path = sys.argv[1:]
body = open(path, encoding="utf-8").read()
base = f"https://github.com/{repo}/compare/master...{head}?expand=1&title={urllib.parse.quote(title)}"
url = base + "&body=" + urllib.parse.quote(body)
if len(url) > 7500:  # browsers/GitHub reject very long URLs
    print(base)
    print("(status report too long for the link — paste it from below)")
    print("-----"); print(body); print("-----")
else:
    print(url)
PY
	fi
	echo "The loop never merges. Review and merge the PR yourself."
}

cmd=${1:-}; shift || true
case $cmd in
item | items | nextbug | branch | commit | finish) "$cmd" "$@" ;;
gate | mt | snapshot | usage) shared "$cmd" "$@" ;;
*) sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'; exit 2 ;;
esac

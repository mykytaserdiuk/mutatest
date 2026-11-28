#!/usr/bin/env bash
# Helper for the bugfix loop (see SKILL.md). Every subcommand prints a short
# summary so agents need few tool calls and little context; full logs are
# kept under $TMPDIR and their path is printed.
#
#   loop.sh entry <Bxx>            print one "Bugs & Problems" entry of TODO.md
#   loop.sh gate                   gofmt -l, go vet, go test ./... (summary)
#   loop.sh mt <new|head> [args]   build mutatest from the working tree (new) or
#                                  from HEAD (head, via git archive) into $TMPDIR
#                                  and run it with args in that tree's root
#   loop.sh snapshot               fingerprint of the working tree (git status,
#                                  diff, untracked files) to prove read-only runs
#   loop.sh usage <jsonl>...       measured token usage of agent transcripts
#   loop.sh branch <Bxx> <N>       create + switch to loop-<Bxx>-round-<N>
#                                  (round 1 from master, N>1 from round N-1)
#   loop.sh commit <Bxx> <N> <verdict>
#                                  commit the round on its branch (never master)
#   loop.sh finish <Bxx> <N> <title>   (PR status report on stdin)
#                                  push the bug's loop-* branches, open ONE PR
#                                  loop-<Bxx>-round-<N> -> master (never merges)
set -euo pipefail

root=$(git rev-parse --show-toplevel)
tmp=${TMPDIR:-/tmp}/bugfix-loop
mkdir -p "$tmp"

entry() {
	local id=${1:?usage: loop.sh entry <Bxx>}
	awk -v id="$id" '
		/^### / { on = ($0 ~ "^### " id "\\.") }
		/^## /  { on = 0 }
		on' "$root/TODO.md"
}

gate() {
	cd "$root"
	local log="$tmp/gate.log" ok=1
	{
		echo "== gofmt -l ."; gofmt -l .
		echo "== go vet ./..."; go vet ./... 2>&1 || ok=0
		echo "== go test ./..."; go test ./... 2>&1 || ok=0
	} >"$log" 2>&1 || ok=0
	local unformatted
	unformatted=$(awk '/^== gofmt/{f=1;next} /^== /{f=0} f' "$log")
	[ -n "$unformatted" ] && ok=0
	echo "gofmt: ${unformatted:-clean}"
	grep -E '^(FAIL|--- FAIL|panic:|ok  )' "$log" | sed 's/^/  /' | head -40 || true
	grep -E '^(vet:|#)' "$log" | head -20 || true
	if [ "$ok" = 1 ]; then echo "GATE: PASS"; else echo "GATE: FAIL (full log: $log)"; fi
}

mt() {
	local which=${1:?usage: loop.sh mt <new|head> [args]}; shift
	local src bin
	case $which in
	new) src=$root; bin="$tmp/mt-new" ;;
	head)
		local sha; sha=$(git -C "$root" rev-parse --short HEAD)
		src="$tmp/head-$sha"; bin="$tmp/mt-head-$sha"
		if [ ! -d "$src" ]; then
			mkdir -p "$src"; git -C "$root" archive HEAD | tar -x -C "$src"
		fi ;;
	*) echo "mt: first argument must be new or head" >&2; return 2 ;;
	esac
	(cd "$src" && go build -o "$bin" ./cmd/mutatest)
	local log; log=$(mktemp "$tmp/mt-$which-XXXX")
	local rc=0
	(cd "$src" && "$bin" "$@") >"$log" 2>&1 || rc=$?
	echo "mt $which in $src, exit $rc"
	grep -E '^(COMPILE_ERROR|TIMEOUT|warning:|mutatest:|Mutants:|Mutation score)' "$log" | head -60 || true
	echo "mutants listed: $(grep -cE '^[0-9a-f]{12}  ' "$log" || true) · full log: $log"
}

snapshot() {
	cd "$root"
	{
		git rev-parse HEAD
		git status --porcelain=v1 --untracked-files=all
		git diff --binary
		git ls-files --others --exclude-standard -z | xargs -0 shasum 2>/dev/null || true
	} | shasum | awk '{print $1}'
}

usage() {
	python3 - "$@" <<'EOF'
import json, sys
# Relative price factors (assumption: standard Anthropic ratios), in units
# of one uncached input token.
F = {"input": 1.0, "cache_write": 1.25, "cache_read": 0.1, "output": 5.0}
print(f"{'transcript':40} {'calls':>5} {'input':>8} {'cache_wr':>10} {'cache_rd':>11} {'output':>8} {'ctx_max':>8} {'~units':>10}")
total = 0
for path in sys.argv[1:]:
    seen, s = set(), dict(calls=0, input=0, cache_write=0, cache_read=0, output=0, ctx=0)
    for line in open(path):
        try: d = json.loads(line)
        except ValueError: continue
        m = d.get("message") or {}
        u = m.get("usage") if isinstance(m, dict) else None
        if d.get("type") != "assistant" or not u or m.get("id") in seen: continue
        seen.add(m.get("id")); s["calls"] += 1
        i, w, r, o = (u.get(k, 0) for k in ("input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens", "output_tokens"))
        s["input"] += i; s["cache_write"] += w; s["cache_read"] += r; s["output"] += o
        s["ctx"] = max(s["ctx"], i + w + r)
    units = sum(s[k] * F[k] for k in F); total += units
    name = path.rsplit("/", 1)[-1][:40]
    print(f"{name:40} {s['calls']:>5} {s['input']:>8,} {s['cache_write']:>10,} {s['cache_read']:>11,} {s['output']:>8,} {s['ctx']:>8,} {units:>10,.0f}")
print(f"total ~ {total:,.0f} input-token units (measured token counts x assumed price factors {F})")
EOF
}

# --- branches, commits and the pull request (owner's rules in CLAUDE.md) ---
# The loop may only create/push branches named loop-<Bxx>-round-<N>, commit
# on them and open one PR into master. It never merges, never touches master
# on the remote, never force-pushes.

die() { echo "loop.sh: $*" >&2; exit 1; }

loopbranch() { # <Bxx> <N> -> branch name, validated
	[[ ${1:-} =~ ^B[0-9]+$ ]] || die "bug ID must look like B9, got '${1:-}'"
	[[ ${2:-} =~ ^[1-9][0-9]*$ ]] || die "round must be a positive number, got '${2:-}'"
	echo "loop-$1-round-$2"
}

current() { git -C "$root" symbolic-ref --quiet --short HEAD || echo "(detached)"; }

branch() {
	local name; name=$(loopbranch "${1:-}" "${2:-}")
	cd "$root"
	# The owner's untracked .claude/settings.json does not count as dirty.
	[ -z "$(git status --porcelain | grep -v '^?? .claude/settings.json$')" ] || die "working tree not clean; commit or stash first (owner)"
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
	local verdict=${3:?usage: loop.sh commit <Bxx> <N> <verdict>}
	cd "$root"
	[ "$(current)" = "$name" ] || die "on '$(current)', expected $name"
	# New files are only taken from code/test locations; anything else (e.g.
	# a stray testdata/calc/baseline.cover) stops the commit for review.
	local f bad=() add=()
	while IFS= read -r f; do
		[ -z "$f" ] && continue
		# The owner's own config is never committed by the loop and does not block it.
		[ "$f" = .claude/settings.json ] && continue
		if [[ $f =~ ^(internal|cmd)/ || $f =~ ^testdata/.*\.go$ || $f =~ ^testdata/[^/]+/go\.(mod|sum)$ ]]; then
			add+=("$f")
		else
			bad+=("$f")
		fi
	done < <(git ls-files --others --exclude-standard)
	[ ${#bad[@]} -eq 0 ] || die "unexpected untracked files, not committing: ${bad[*]}"
	git add -u
	[ ${#add[@]} -eq 0 ] || git add -- "${add[@]}"
	if git diff --cached --quiet; then echo "nothing to commit on $name"; return 0; fi
	git commit --quiet -m "loop $1 round $2: $verdict" -m "Automated bugfix-loop round (fixer -> verifier -> decider). Reports: .claude/bugfix-runs/." \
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
		[[ $b =~ ^loop-B[0-9]+-round-[0-9]+$ ]] || die "refusing to push '$b'"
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
entry | gate | mt | snapshot | usage | branch | commit | finish) "$cmd" "$@" ;;
*) sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'; exit 2 ;;
esac

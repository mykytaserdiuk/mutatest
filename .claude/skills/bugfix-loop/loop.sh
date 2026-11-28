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

cmd=${1:-}; shift || true
case $cmd in
entry | gate | mt | snapshot | usage) "$cmd" "$@" ;;
*) sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'; exit 2 ;;
esac

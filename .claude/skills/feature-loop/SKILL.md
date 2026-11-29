---
name: feature-loop
description: Implement one planned roadmap item from TODO.md (e.g. v0.4-2) with a three-agent round (implementer → independent read-only reviewer → recorder). The recorder deletes the item and records it under Done when it is fully accepted, or files every finding/doubt as a new bug entry in "Bugs & Problems". Use when asked to implement the next roadmap/TODO item automatically or to "run the feature loop".
---

# Feature loop: implementer → reviewer → recorder

One **round** takes one planned item of TODO.md (ID `v0.4-2` = section
`## v0.4 — planned`, item `### 2.`) through three dedicated subagents
(`.claude/agents/feature-*.md`). The orchestrator — the session running this
skill — picks the item, briefs, hands results on, guards the process and
reports; it never implements or reviews itself.

It is the sibling of `/bugfix-loop` and follows the same structure; read
that skill for the measured costs, cost levers and the general failure
modes — they apply here too. This file only states what differs.

```
orchestrator: preflight (clean tree, branch loop-<ID>-round-<N>, run dir)
  │ brief (German)
  ├─▶ feature-implementer (opus)   code + tests + README/IDEA/DECISIONS + item marked
  │      report ──▶ run dir         "IMPLEMENTED (unverified)"; STATUS must
  │ snapshot S1                     be IMPLEMENTED to go on
  ├─▶ feature-reviewer    (opus)   read-only; gets item ID + diff pointer,
  │      report ──▶ run dir         NOT the implementer's report; verdict +
  │ snapshot must equal S1          numbered FINDINGS
  ├─▶ feature-recorder    (sonnet) TODO.md only: delete item + Done row, or
  │      report ──▶ run dir         new B-entries, or Verification bullet
  ├─ postflight: own gate, git status, usage, `loop.sh commit`
  └─ item finished → `loop.sh finish` → ONE PR into master; owner merges
```

## Verdicts and what the recorder writes into TODO.md

| Reviewer verdict | Item in "planned" | "Done" | "Bugs & Problems" | Next step |
|---|---|---|---|---|
| ACCEPTED (no findings) | deleted (no renumbering) | row in `### vX — in progress`, "verified <date>" | — | `finish` → PR |
| ACCEPTED WITH FINDINGS | deleted | row with "open: Bn, …" | **one new open entry per finding**, also for suspected ones ("(suspected)") | `finish` → PR; the bugs go to `/bugfix-loop` later |
| REJECTED | stays, heading `— NOT ACCEPTED`, Verification bullet | — | — | next round (max. 3) |
| INCONCLUSIVE | stays `— IMPLEMENTED (unverified)`, Verification bullet | — | — | rerun the reviewer only |

Rule of thumb: the core of the item works → it leaves the roadmap, and every
doubt becomes a bug (B-numbers continue from `loop.sh nextbug`, never
reused). The core does not work → the item stays and gets another round.

## Branches and the pull request (owner's rule, CLAUDE.md)

Same rules as the bug-fix loop; only `loop.sh` does git, the agents never.

| Step | Command |
|---|---|
| start round 1 | `loop.sh branch v0.4-2 1` — clean tree; `loop-v0.4-2-round-1` from `master` |
| start round N | `loop.sh branch v0.4-2 N` — from `loop-v0.4-2-round-(N-1)` |
| end of each round | `loop.sh commit v0.4-2 N "<verdict>"` — only on its branch; new files only under `internal/`, `cmd/`, `testdata/` (no `*.cover`, `*.out`, logs) |
| item finished | `<status report> | loop.sh finish v0.4-2 N "loop v0.4-2: <verdict> after N round(s)"` — pushes only `loop-v0.4-2-round-*`, never `--force`, never `master`; opens ONE PR (or prints the compare URL when `gh` is missing) |
| merge | **never by the loop** — the owner |

## Running next to the bug-fix loop

- Both loops need a clean working tree and switch branches, so **one
  checkout runs one loop at a time**. To run both at once, run the feature
  loop in its own worktree (`git worktree add ../mutatest-feature master`,
  start a session there). A file created in the other loop's checkout would
  change its snapshot and void its verifier.
- `gate`/`mt`/`snapshot`/`usage` are the bug-fix loop's helpers, called with
  a separate `$TMPDIR` (`…/feature-loop`), so built binaries and logs of
  the two loops never overwrite each other.
- A feature and a bug that touch the same files are not run in parallel;
  the later PR must be rebased by the owner.

## Roles: model, tools, context

| Role | Agent type | Model | Tools | Gets in the brief | Must not get |
|---|---|---|---|---|---|
| Implementer | `feature-implementer` | opus | Bash, Read, Edit, Write, Grep, Glob | item ID, broad cmd, round no. | — |
| Reviewer | `feature-reviewer` | opus | Bash, Read, Grep, Glob | item ID, broad cmd, "diff = `git diff` vs HEAD + untracked files" | implementer's report, reasoning, own hypotheses |
| Recorder | `feature-recorder` | sonnet | Read, Edit, Bash (`loop.sh item/nextbug`, `grep -n '^##' TODO.md`) | date, item ID + text, reviewer report **verbatim**, `git diff --stat`, next free B-number | the repo, all of TODO.md |

The reviewer is the safety instance and is never downgraded. Agents in
`.claude/agents/` are loaded at session start: after creating or changing
them, start a new session. Without them use `general-purpose` with the
agent file's body pasted into the brief.

## Preflight (orchestrator)

1. `git status` clean (except files the owner explicitly keeps), then
   `loop.sh branch <ID> <N>`.
2. Pick **one** item: the ID the owner named, otherwise the first line of
   `loop.sh items` (items are ordered by expected value). Skip items marked
   `— NOT ACCEPTED` after 3 rounds. Items that are a list of independent
   sub-points (e.g. "Housekeeping") or contain an open owner decision: ask
   the owner which sub-point / which option first.
3. Broad command: by default `go run ./cmd/mutatest -v testdata/calc/calc_test.go`
   plus the `testdata/inventory` example; add what the item needs
   (e.g. `-json -`, `-dry-run`).
4. Run dir `.claude/feature-runs/<YYYY-MM-DD>-<ID>-r<N>/` (git-ignored);
   save every agent's final message there **immediately** (`implementer.md`,
   `reviewer.md`, `recorder.md`).

## Briefs — always in German

- **Implementer:** „Punkt <ID>, Runde <N>. Breitenlauf: `<cmd>`. <bei Runde
  ≥ 2: Beginne beim letzten Verification-Punkt im Eintrag.> <Entscheidung
  des Owners, falls gegeben.>“
- **Reviewer:** „Prüfe die behauptete Umsetzung von <ID> (Diff: `git diff`
  gegen HEAD und unversionierte Dateien, Punkt: `loop.sh item <ID>`).
  Breitenlauf: `<cmd>`.“ — nothing about the implementer's approach.
- **Recorder:** „Datum <YYYY-MM-DD>. Punkt <ID>: <Text von `loop.sh item`>.
  Nächste freie B-Nummer: <`loop.sh nextbug`>. `git diff --stat`: <…>.
  Prüfbericht (wörtlich): <…>“

## Between the stages

- Implementer `BRAUCHT ENTSCHEIDUNG` or `UNVOLLSTÄNDIG`: do **not** start
  the reviewer; report to the owner with the options.
- `S1=$(loop.sh snapshot)` before the reviewer, compare after it; a
  difference voids its verdict (record it, rerun).
- Pass the reviewer's final message to the recorder **verbatim**.
- Stopped agents (limit, waiting): resume with `SendMessage`, do not start
  a new one.

## Postflight

1. `loop.sh gate` yourself — never trust "tests green" from a report.
2. `git status`: only the item's files + TODO.md/README.md/IDEA.md/DECISIONS.md.
   Check `git diff TODO.md`: only the item, the Done row and the new
   B-entries changed.
3. `loop.sh usage <transcripts>` → append to the run dir.
4. `loop.sh commit <ID> <N> "<verdict>"`.
5. REJECTED → next round (new branch from this one). INCONCLUSIVE → reviewer
   again, same round. ACCEPTED / ACCEPTED WITH FINDINGS / round limit →
   follow "After the loop ends": write the PR status report (see "PR
   status report" below) and pipe it into `loop.sh finish` (no pr.md).
6. Tell the owner: verdict, proven numbers, new bugs (B-numbers and
   titles), cost, PR link or compare URL.
7. **Max. 3 rounds per item** (the owner may set another limit, e.g.
   „maximal 2 Runden“); after that finish with a PR anyway and hand over.

## After the loop ends (owner's rule)

The loop ends when the item is ACCEPTED / ACCEPTED WITH FINDINGS, or the
round limit is reached. Then, in this order and nothing else:

1. Own gate (`loop.sh gate`, `go test -count=1 ./...`) and `git status`.
2. `loop.sh commit` of the last round.
3. Write the **status report** (next section) — the result of the loop.
4. Pipe it into `loop.sh finish <ID> <N> "<title>"`: one PR into `master`
   whose **description is that result** (no `pr.md`). Without `gh` the
   printed link pre-fills title and result; give the owner that link. If
   the PR already exists (and `gh` is installed), the report becomes a PR
   comment.
5. Tell the owner the same result in the chat, with the PR link.
6. **Stop.** Never start another round, another item or another loop on
   your own — only when the owner explicitly asks for it in that message.

## PR status report (owner's rule: replaces pr.md)

Title: `loop <ID>: <verdict> after N round(s)`. Headings in this order:

1. **Implemented?** — `Yes` / `Partly` / `No`, final verdict, rounds used
   of the limit (e.g. `ACCEPTED WITH FINDINGS, 1 of 3 rounds`).
2. **If not (or partly): why** — which acceptance criteria fail (case,
   file:line), why the implementation did not get there (design question,
   wrong assumption, round limit, budget), where a next round would start.
3. **If yes: how easy was it** — rounds needed, what each reviewer found
   that the implementer had missed (or "accepted on the first try"),
   interruptions (limits, resumes), measured cost (`loop.sh usage`) or
   "not measured".
4. **Acceptance criteria** — each criterion with its result and evidence.
5. **New bugs found** — every new B-number the recorder filed, with title
   and one line why; "none" if none. Decisions taken (DECISIONS.md).
6. **What changed** — behaviour, files, docs (README/IDEA/TODO).
7. **Checks** — own gate, broad runs with numbers, reviewer snapshot.
8. **Open / for review** — untested cases, risks, tooling commits on the
   branch, local round reports (`.claude/feature-runs/…`).

End with: "Opened by the loop. The loop never merges — please review and
merge yourself." (`finish` appends the Claude Code line.)

## Failure modes specific to features

| Failure mode | Safeguard |
|---|---|
| Item too large for one round (scope creep, half a feature) | implementer stops with BRAUCHT ENTSCHEIDUNG and proposes a split; owner decides |
| Open design question decided silently | implementer records it in DECISIONS.md; reviewer checks docs vs behaviour |
| Reviewer only re-runs the implementer's acceptance list | reviewer must test own edge cases and flag weak acceptance criteria |
| Doubts get lost because the item is "accepted" | every finding, also suspected, becomes its own B-entry |
| Recorder renumbers items or touches other entries | IDs stay stable; orchestrator checks `git diff TODO.md` |
| New dependency or invariant broken | reviewer check 4 → REJECTED |

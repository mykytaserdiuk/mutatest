---
name: bugfix-loop
description: Fix one entry of "Bugs & Problems" in TODO.md with a three-agent round (fixer → independent read-only verifier → decider), following the lifecycle rules in CLAUDE.md/TODO.md. Use when asked to fix bugs from TODO.md automatically, to "run the bug-fix loop/round", or to verify a fix independently.
---

# Bug-fix loop: fixer → verifier → decider

One **round** takes one bug entry (e.g. `B9`) through three dedicated
subagents (`.claude/agents/`). The orchestrator — the session running this
skill — picks the bug, briefs, hands results on, guards the process and
reports; it never fixes or verifies itself.

```
orchestrator: preflight (clean tree, branch loop-<Bxx>-round-<N>, run dir)
  │ brief (German)            ▼
  ├─▶ bugfix-fixer    (opus)   code + tests + TODO entry "FIXED (unverified)"
  │      report ──▶ saved to run dir; STATUS must be FIXED to go on
  │ snapshot S1
  ├─▶ bugfix-verifier (opus)   read-only; gets bug ID + diff pointer, NOT the
  │      report ──▶ saved      fixer's report; verdict VERIFIED / FIX NOT
  │ snapshot must equal S1     WORKING / INCONCLUSIVE
  ├─▶ bugfix-decider  (sonnet) docs only; everything it needs is inlined
  │      report ──▶ saved
  ├─ postflight: own gate, git status, usage, `loop.sh commit` on the branch
  └─ after the bug's LAST round: `loop.sh finish` → push loop-* branches,
     ONE pull request into master; the owner reviews and merges
```

The entry rules (states, who may delete, read-only verification) are in
CLAUDE.md ("How agents should work") and TODO.md ("Lifecycle of an entry").
`loop.sh` (next to this file) does the mechanical work with short outputs:
`entry <Bxx>`, `gate`, `mt <new|head> <args>`, `snapshot`, `usage <jsonl>`,
`branch <Bxx> <N>`, `commit <Bxx> <N> <verdict>`,
`finish <Bxx> <N> <title>` (PR status report on stdin).

## Branches and the pull request (owner's rule, CLAUDE.md)

Only the orchestrator does git, and only through `loop.sh` — the three
agents never run `git commit`, `git switch`, `git push` or `gh`.

| Step | Command | Rule enforced by `loop.sh` |
|---|---|---|
| start round 1 | `loop.sh branch B9 1` | clean tree; branch `loop-B9-round-1` from `master` |
| start round N | `loop.sh branch B9 N` | branch `loop-B9-round-N` from `loop-B9-round-(N-1)` (fetched from origin if needed) — every round inherits the previous one |
| end of each round | `loop.sh commit B9 N "<verdict>"` | only on `loop-B9-round-N`, never on `master`; new files only under `internal/`, `cmd/`, `testdata/**.go`/`go.mod` — anything else (e.g. a stray `*.cover`) stops the commit |
| bug done (VERIFIED, PARTLY FIXED, or round limit reached) | `<status report> \| loop.sh finish B9 N "<title>"` | pushes only `loop-B9-round-*` (never `--force`, never `master`), opens ONE PR `loop-B9-round-N → master`; adds the Claude Code line to the body |
| merge | — | **never by the loop.** The owner reviews and merges. |

- The fix of round N is `git diff` against `HEAD` = the previous round's
  commit (or `master` in round 1), so `loop.sh mt head` builds exactly the
  state before this round.
- The PR is opened **even if the bug is not solved**; its description is
  the loop's status report (see "PR status report").
  Title: `loop B9: <verdict> after N round(s)`.
- `gh` is not installed on the owner's Mac: `finish` then pushes the
  branches and prints a compare URL with title and status report
  pre-filled; the owner opens the PR there.
  With `gh` installed and logged in it creates the PR itself (and reports
  an already open one instead of a duplicate).
- Ask the owner to protect `master` on GitHub (require a pull request /
  review before merging), so the rule "the loop never merges" is also
  enforced technically.

## After the loop ends (owner's rule)

The loop ends when the bug is VERIFIED, accepted as PARTLY FIXED, or the
round limit is reached. Then, in this order and nothing else:

1. Own gate (`loop.sh gate`, `go test -count=1 ./...`) and `git status`.
2. `loop.sh commit` of the last round.
3. Write the **status report** (next section) — the result of the loop.
4. Pipe it into `loop.sh finish <ID> <N> "<title>"`: one PR into `master`
   whose **description is that result** (no `pr.md`). Without `gh` the
   printed link pre-fills title and result; give the owner that link.
5. Tell the owner the same result in the chat, with the PR link.
6. **Stop.** Never start another round, another bug or another loop on
   your own — only when the owner explicitly asks for it in that message.

## PR status report (owner's rule: replaces pr.md)

No `pr.md` file any more. When the rounds end, the orchestrator writes a
**status report of the loop** and pipes it into `loop.sh finish <ID> <N>
"<title>"` (stdin). It becomes the PR description; with `gh`, a later
`finish` on an already open PR adds it as a PR comment. Without `gh` the
printed compare link pre-fills title and report (long reports are printed
for pasting). Title: `loop <ID>: <verdict> after N round(s)`.

The report answers the owner's questions first, in this order and with
these headings:

1. **Solved?** — one line: `Yes` / `Partly (~N %)` / `No`, final verdict,
   rounds used of the limit (e.g. `VERIFIED, 2 of 2 rounds`).
2. **If not (or partly): why** — what still fails (case, file:line), why
   the fix did not get there (wrong assumption, design question, round
   limit, budget/limit hit), and what the next round would start from.
3. **If yes: how easy was it** — rounds needed, what each verifier found
   that the fixer had missed (or "verified on the first try"), surprises,
   interruptions (limits, resumes, refused briefs), measured cost if
   available (`loop.sh usage`), otherwise say "not measured".
4. **New bugs found** — every new B-number with title and one line why;
   "none" if none. Also decisions taken (where recorded, e.g. DECISIONS.md).
5. **What changed** — short list of the behaviour change and the files.
6. **Checks** — orchestrator's own gate (`go test -count=1`, vet, gofmt),
   broad runs and their numbers, snapshot of the read-only verifier.
7. **Open / for review** — untested cases, risks, tooling commits on the
   branch, where the local round reports are (`.claude/bugfix-runs/…`).

End with: "Opened by the loop. The loop never merges — please review and
merge yourself." (`finish` appends the Claude Code line.)

## Roles: model, tools, context

| Role | Agent type | Model | Tools | Gets in the brief | Must not get |
|---|---|---|---|---|---|
| Fixer | `bugfix-fixer` | opus | Bash, Read, Edit, Write, Grep, Glob | bug ID, repro cmd, broad cmd, round no. | — |
| Verifier | `bugfix-verifier` | opus | Bash, Read, Grep, Glob (no Edit/Write) | bug ID, repro cmd, broad cmd, "diff = `git diff` vs HEAD" | fixer's report, reasoning, own hypotheses |
| Decider | `bugfix-decider` | sonnet | Read, Edit, Bash (only `loop.sh entry`) | entry text, verifier report **verbatim**, `git diff --stat`, date | the repo, all of TODO.md |

Why: fixer and verifier do open-ended reasoning on code (strong model
needed; the verifier is the safety instance and is never downgraded). The
decider applies fixed rules to a report — a rule-following task suited to
Sonnet; it gets no tools to go exploring. Haiku is not recommended for the
decider: a wrong "VERIFIED → delete" is the most expensive error in the
system, and the decider must recognise missing evidence in a long report.

Agents in `.claude/agents/` are loaded at session start: after creating or
changing them, start a new session before using them. If they are not
available, use `general-purpose` with the agent file's body pasted into the
brief (higher base cost, same rules).

## Preflight (orchestrator)

1. `git status` clean except files the owner explicitly keeps. Otherwise
   stop and ask the owner to commit: the fix must be exactly `git diff` vs
   HEAD, and `mt head` must build the pre-fix code. Then
   `loop.sh branch <Bxx> <N>` (round 1 from `master`, later rounds from the
   previous round's branch).
2. Pick **one** bug (see "Many bugs"). Write down: repro command, broad
   command (e.g. `-v -mutators return-zero ./internal/...`), round number.
3. Create a run dir `.claude/bugfix-runs/<YYYY-MM-DD>-<Bxx>-r<N>/` (git-
   ignored). Every agent's final message is saved there **immediately**
   (`fixer.md`, `verifier.md`, `decider.md`) — handoffs survive session
   ends and limits (a round-2 report was lost when the session ended).
4. Budget: see "Measured costs"; stop and ask before starting a 4th round.

## Briefs — always in German

The organisation rule rejects English prompts, also inside subagents (an
English brief made a fixer refuse: ≈ 59 k context spent, 0 work). The
agent files hold the rules; briefs stay short:

- **Fixer:** „Bug <Bxx>, Runde <N>. Repro: `<cmd>`. Breitenlauf: `<cmd>`.
  <bei Runde ≥ 2: Beginne beim letzten Verification-Punkt im Eintrag.>“
- **Verifier:** „Prüfe den behaupteten Fix für <Bxx> (Diff: `git diff` gegen
  HEAD, Eintrag: `loop.sh entry <Bxx>`). Repro: `<cmd>`. Breitenlauf:
  `<cmd>`.“ — nothing about the fixer's approach.
- **Decider:** „Datum <YYYY-MM-DD>. Eintrag <Bxx>: <Text von `loop.sh
  entry`>. `git diff --stat`: <…>. Prüfbericht (wörtlich): <…>“

## Between the stages (orchestrator)

- Fixer report says `NICHT REPRODUZIERBAR` or `UNVOLLSTÄNDIG`: do **not**
  start the verifier; report to the owner (a fix verified on an incomplete
  run is the classic false positive).
- Before the verifier: `S1=$(loop.sh snapshot)`. After it: snapshot must be
  identical, else the verifier wrote into the repo → its verdict is void
  (record it, rerun).
- Pass the verifier's final message to the decider **verbatim**. If it
  goes via a file in the run dir, the file must exist **before** the
  decider starts (B5 round 2: the decider started first, correctly found
  no report and said INCONCLUSIVE; it had to be resumed).
- Agents waiting on background work: they are told to run long commands in
  the foreground (Bash timeout 600 000 ms); if one still stops "waiting",
  resume it with `SendMessage` instead of starting a new agent.
- Spend limit / API error: resume the same agent with `SendMessage` after
  the reset (its state is kept). Note: the prompt cache (≈ 5 min) is gone by
  then, so the resume re-writes the whole context once (measured: decider
  148 898 cache-write tokens).

## Postflight (orchestrator)

1. `loop.sh gate` yourself — never report "tests green" from an agent's
   report alone; a gate FAIL means the round is not done.
2. `git status`: only the files of this bug + TODO.md (+ README/IDEA/DECISIONS if the
   decider said so). Report anything else (one round left an untracked
   `testdata/calc/baseline.cover` of unknown origin).
3. `loop.sh usage <transcripts>` for the three agents (transcripts:
   `~/.claude/projects/<project>/<session>/subagents/agent-<id>.jsonl`) and
   append the table to the run dir.
4. `loop.sh commit <Bxx> <N> "<verdict>"` — the round's code, tests and
   TODO.md changes are committed on its branch (nothing on `master`).
5. Next round or finish: FIX NOT WORKING starts the next round (new branch
   from this one, starting at the new Verification bullet); INCONCLUSIVE
   reruns the verifier only (same round, same branch). When the bug is
   VERIFIED, accepted as PARTLY FIXED, or the round limit is reached:
   write the status report (see "PR status report") and pipe it into
   `loop.sh finish` — one PR into `master`, solved or not.
6. Tell the owner: verdict, what is proven (numbers), what is left, cost,
   the PR link (or the compare URL). The owner merges.
7. **Max. 3 rounds per bug** (the owner can set another limit in the
   request, e.g. „maximal 2 Runden“), then finish with a PR and hand it to the owner: after three rounds
   the remaining problem is usually a design question, and each round costs
   ≈ 1–1.6 M token units. Exceptions only with the owner's OK.

## Measured costs (do not confuse with context size)

`subagent_tokens` in task notifications is the **final context size**, not
consumption. Real usage is the sum over all API calls; each call re-reads
the whole context from the prompt cache. Measured with `loop.sh usage`
(price factors assumed: cache read 0.1, cache write 1.25, output 5 × input):

| Run (B9) | calls | cache write | cache read | output | ctx start → max | ≈ units |
|---|---|---|---|---|---|---|
| R1 fixer (general-purpose) | 41 | 125 105 | 4 166 639 | 27 165 | 59 031 → 125 107 | 708 956 |
| R1 verifier | 37 | 121 379 | 3 662 883 | 31 130 | 58 879 → 121 381 | 673 736 |
| R1 decider (incl. resume) | 7 | 148 898 | 352 232 | 5 191 | 60 055 → 94 913 | 247 313 |
| **Round 1 total** | 85 | | | | | **≈ 1.63 M** |
| R2 fixer | 34 | 183 101 | 3 111 313 | 17 047 | 58 764 → 111 800 | 625 317 |

Cost drivers (measured): ~59 k tokens of fixed context per agent before any
work (shared cached prefix 37 742); cache reads = calls × context are
≈ 60 % of fixer/verifier cost; output ≈ 20 %; the decider read all of
TODO.md (58 KB, its largest tool result: 25 290 chars).

### Optimisations in this version and expected effect (estimates)

| Change | Lever | Expected (not yet measured) |
|---|---|---|
| Dedicated agents with 4–6 tools instead of all tools/MCP schemas | smaller fixed context for every call | unknown share of the 59 k; measure in the next round |
| `loop.sh entry` instead of reading TODO.md (58 KB) | −≈15 k context per agent | fixer/verifier/decider |
| `loop.sh gate` / `mt` (one call, short output) | fewer calls, smaller tool results | fixer 41 → ~25 calls |
| Decider on Sonnet with inlined inputs, no repo reading | 7 → 2–3 calls, cheaper model | ≈ 250 k → ≈ 100–120 k units |
| Short fixed report formats | less output (5 × price) | fixer/verifier −20–30 % output |
| Older rounds condensed in the entry | entry stops growing (B9: 200 lines) | later rounds |
| Verifier: unchanged checks | — (quality first) | savings only from base context/batching |

Estimated round: ≈ 0.9–1.1 M units instead of ≈ 1.63 M (−35–45 %). In the
old metric (sum of final contexts) the target of 200–250 k corresponds to
≈ 95 k + 100 k + 70 k. These are estimates; the next round must measure.

## Failure modes and safeguards

| Failure mode | Effect | Safeguard |
|---|---|---|
| Verifier sees fixer's reasoning | anchored, false positive | brief contains no fixer report; agent file forbids it |
| Old bug not reproduced on HEAD | check would not catch it → false positive | verifier step 2 mandatory; else at most INCONCLUSIVE |
| Only listed causes checked | other causes missed (happened in B9 R1) | verifier must test the title's symptom with own edge cases |
| Broad run aborted / incomplete | false "green" | fixer status UNVOLLSTÄNDIG blocks the verifier; foreground + 600 s timeout, split by package |
| Verifier writes into the repo | verdict based on its own change | snapshot before/after; no Edit/Write tools |
| Decider deletes without full evidence | false positive, bug lost | decider treats any missing evidence as INCONCLUSIVE; never deletes otherwise |
| Decider edits wrong/other entries | broken TODO.md | brief carries one entry; orchestrator checks `git diff TODO.md` |
| Lost handoff (session end, limit) | round half done, nobody knows | reports saved to the run dir at once; resume via SendMessage |
| Mixed uncommitted changes | unclear what a fix contains, wrong HEAD baseline | clean tree in preflight; owner commits between rounds |
| Agents report "tests green" | false success | orchestrator runs `loop.sh gate` itself |
| False negative: fixed bug stays open | wasted rounds | INCONCLUSIVE ≠ FIX NOT WORKING: rerun only the verifier with the missing check |
| English brief | refusal, wasted start | German briefs only |
| Entry grows each round | every agent pays for it | condense older rounds (TODO.md lifecycle) |
| Changes outside the bug's files | side effects | postflight `git status` review; fixer file rules |

## Many bugs

- **Order:** (1) bugs that falsify results (score, status) before
  cosmetics, (2) entries with a concrete repro command and file:line cause,
  (3) cheap ones first when equal. Design questions (no clear right answer)
  go to the owner, not into the loop.
- **Dependencies / shared causes:** before starting, list each candidate's
  files from its entry (`loop.sh entry`). Bugs that share a file or a
  function, or whose entries reference each other (e.g. B12/B13 → B1), are
  one queue, run sequentially, the root one first.
- **Parallel rounds:** only for bugs with disjoint files and no reference to
  each other; each fixer with `isolation: "worktree"`; verifier and decider
  run in that worktree too; the owner merges. Never two fixers on one file.
- **No duplicate investigation:** a new round always starts from the last
  Verification bullet; the run dirs keep all reports.
- **Cost control:** record `loop.sh usage` per round in the run dir; stop
  the batch when a bug reaches 3 rounds or the owner's budget is used up.

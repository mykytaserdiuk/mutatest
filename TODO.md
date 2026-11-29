# TODO — status and roadmap

This file is the single place for **what is done and what comes next**.
Agents: read it before starting work, and update it when you finish
something (move the item to "Done", say what changed and why it makes the
project better). Design details stay in [IDEA.md](IDEA.md), decisions in
[DECISIONS.md](DECISIONS.md).

Current version: **v0.3** (all tests green, including the end-to-end tests
on `testdata/calc` and `testdata/inventory` and a real hanging mutant).

---

## Bugs & Problems

Found in an external review of the project (2026-11-28) and checked
against the code. Ordered by impact on the honesty of the mutation score.
Each entry: problem, evidence, consequence, fix idea. "Reported" means the
claim comes from the review's self-test and has not been reproduced yet.

**Lifecycle of an entry (mandatory, see also CLAUDE.md):**

1. **Open** — no marker.
2. **Fixed, not verified** — the agent that fixed it appends
   `— FIXED (unverified)` to the heading and keeps the whole entry. It adds
   two bullets: **Done:** what exactly was changed (files, tests, effect)
   and **To verify:** what must be checked to be 100 % sure the problem is
   gone (commands, cases, edge cases, things the fix may not cover). The
   fix is also described under "Done".
3. **Verified** — a **separate agent** (not the one that wrote the fix)
   runs the checks from **To verify** independently. Only if it is 100 %
   sure the problem is gone may it delete the entry. Otherwise it records
   its findings in the entry and the entry stays.
   **To verify is not the primary source:** it comes from the fixing agent
   and may be incomplete or wrong. The verifier first checks the list
   itself against **Problem**/**Evidence** and the real diff, then designs
   its own independent test of the fix (reproduce the original failure,
   extra cases, edge cases, a throwaway test). Passing only the listed
   checks is never enough to delete an entry.
4. **Fix not working** — if the verifier finds the problem is *not* (or
   only partly) gone, it replaces `— FIXED (unverified)` in the heading
   with `— FIX NOT WORKING` and adds a **Verification (<date>):** bullet
   that describes **what exactly was wrong with the fix**: which case
   still fails or was never covered, why (wrong assumption, missed code
   path, incomplete change, misleading **To verify**), the exact
   command/input with actual vs expected result, and file:line evidence.
   "Does not work" alone is not enough — the next agent must be able to
   start from this description. The entry stays open for the next fix.

**Verification is read-only for code (owner's rule, 2026-11-28):** a
verification task only checks whether a bug still exists and updates the
documentation (TODO.md, README.md, CLAUDE.md, IDEA.md, DECISIONS.md). It **never changes
code, tests or `testdata/`** — not even to "quickly fix" what it found.
Throwaway tests go into a copy outside the repository. Fixing is a separate
task that the owner starts explicitly.

5. **Partly fixed (owner decision)** — the owner may stop the rounds and
   accept a partial fix: heading `— PARTLY FIXED (~N %, owner decision
   <date>)`; the entry is shortened to the latest state (problem, current
   fix, latest evidence, open rest, To verify) — older rounds are removed.
6. **Inconclusive** — the verifier could not finish a reliable check (e.g.
   the bug did not reproduce on HEAD, a run was incomplete). The heading
   keeps `— FIXED (unverified)`; a **Verification (<date>): INCONCLUSIVE**
   bullet says what is missing. Never deleted; the next step is only
   another verification, not another fix.
7. **Keep entries short** — when a new round starts, the fixer condenses
   every older round of that entry to one line `Round N: <what was done>
   → <verdict, key number>` and keeps in full only: Problem, Evidence, the
   latest Verification, and the current Done/To verify. Full reports of
   automated rounds are kept in `.claude/bugfix-runs/` (git-ignored).

Automated rounds: skill `/bugfix-loop` (`.claude/skills/bugfix-loop/`),
agents `bugfix-fixer`, `bugfix-verifier`, `bugfix-decider`
(`.claude/agents/`). The feature loop (`/feature-loop`) also adds entries
here: every finding or doubt from reviewing a roadmap item becomes a new
open entry ("Found by: review of v0.5-N").

B-numbers are never reused, so references elsewhere stay valid.

### B1. The same behaviour change is counted several times — FIXED (unverified)
- **Problem:** different mutators produced mutants with identical
  behaviour, and each one counted in the score: `negate-cond` `!(a == b)`
  vs `equality` `a != b`; `const-num` and `return-zero` both
  `return 5 → return 0`; `const-bool` and `return-zero` both
  `return true → return false`.
- **Done:** `internal/mutant/mutant.go` keeps one mutant per distinct
  mutated file (SHA-256 of the result; first in report order wins; kept
  one is ignored if any duplicate was ignored). `NegateCond`
  (`internal/mutator/conditions.go`) skips `==`/`!=` conditions. Tests:
  `TestGenerateRemovesDuplicates`, negate-cond cases in `mutator_test.go`,
  updated expectations in `TestRunV02`. Self-test of the review: 420 → 372
  mutants; `testdata/inventory` 68.4 % → 62.5 %.
- **To verify:** run `mutatest -dry-run -json - ./internal/...` and
  check that no two mutants produce the same file (apply each and hash);
  add the same "no duplicates" assertion to an E2E test (missing today —
  only a tiny unit file is checked); check `if (a == b)`, `if !(a == b)`
  and `for a != b` produce no `negate-cond`. Known side effects are
  tracked separately in B12 and B13.
- **Verification (2026-11-28, separate agent): FIX NOT WORKING (partly).**
  Byte-level dedup works: a throwaway checker in a scratch copy
  (`mutant.Generate` with all mutators + `Uncovered`, apply each mutant,
  SHA-256 of the result) finds 0 byte-identical duplicates in
  `./internal/...` (1136 mutants), `testdata/calc` (25) and
  `testdata/inventory` (20); merging `Ignored` across duplicates works.
  **What is wrong with the fix:** the same B1 pairs still count twice when
  the source text differs slightly. Wrong assumption: "same behaviour ⇒
  same file" only holds for a bare literal result. `dedup.add` only hashes
  bytes (`internal/mutant/mutant.go:123-127`), and the negate-cond skip
  only matches a bare `==`/`!=` (`internal/mutator/conditions.go:27`).
  Still two mutants each (expected: one):
  - `if !(a == b)` → negate-cond `!(!(a == b))` + equality `!(a != b)`,
    both ≡ `a == b` (To verify wrongly claims no negate-cond here);
  - `return -1` → return-zero `return 0` + const-num `return -0`;
  - `return int64(5)` → `return 0` + `int64(0)`;
  - `return (5)` → `return 0` + `(0)`;
  - `return 5 * time.Second` → `return 0` + `0 * time.Second`
    (const-num replaces only the literal, `constnum.go:31,44`; return-zero
    the whole result, `returnzero.go:36`);
  - same class, other pair: `if x == true` → equality `x != true` +
    const-bool `x == false`.
  No clear remaining case in the real targets, only in these probes.
  Weaknesses of To verify: `-dry-run -json -` prints text with shortened
  before/after, so the hash check cannot be done from it; only byte
  identity was checked; negative, converted, parenthesised and compound
  return values were not covered. The E2E "no duplicates" assertion is
  still missing (`pipeline_test.go:231` only checks the key count).
  Fix idea: dedupe on a normalised form (or skip const-num `→ 0` when
  return-zero covers the same return value); let negate-cond also skip
  `!(a == b)` / `!(a != b)`; add the E2E assertion.
- **Done (second fix, after the verification):**
  - `negate-cond` skips any `==`/`!=` comparison behind parentheses and any
    number of `!` (`isComparison`, `internal/mutator/conditions.go`).
  - `const-bool` skips operands of `==`/`!=` (`operandOfComparison`,
    `internal/mutator/constbool.go`): `x == true → x == false` ≡ equality's
    `x != true`.
  - Semantic key for constant return results (`semanticKey`,
    `internal/mutant/mutant.go`): for a mutation inside a return result
    whose original value is constant, the mutated result text is evaluated
    with `types.Eval`; key = result range + new constant value. `dedup.add`
    merges a mutant if its file hash **or** its semantic key is known.
    Covers `return -1`, `int64(5)`, `(5)`, `5 * c` vs return-zero.
  - Tests: `TestGenerateMergesEqualConstantResults` (all probes of the
    verification + a non-constant `5 + x` that must stay 3 mutants),
    negate-cond cases `!(a == b)`, `!(!(a != b))`, `!ok` (still mutated),
    const-bool cases `x == (true)` (no mutant), `x && true` (mutated).
  - E2E: `assertNoDuplicates` in `TestRun` and `TestRunV02` applies every
    mutant and fails on two identical files.
  - `-dry-run ./internal/...`: 1004 mutants, no crash.
- **To verify (second fix):** rerun the verifier's probes from above
  against the real binary; additionally: constant results with typed
  named constants (`return time.Second`), string constants (`return "a"`
  vs a future `const-string`), results inside func literals in a return,
  multiple results (`return 5, nil`), and that non-constant results
  (`return 5 + x`) are never merged. Check that `types.Eval` cannot panic
  on unusual expressions (it returns errors) and that the kept mutant is
  stable in report order. Byte-level checks from the first verification
  still apply. Known side effects remain in B12/B13 (B13's
  `!(a < b)` example is still hypothetical).

### B2. Equivalent mutants are reported (and locked in) as test gaps
- **Problem:** some mutants cannot be detected by any test, but are
  reported as `SURVIVED`.
- **Evidence:** `Max`: `a > b → a >= b` (`testdata/calc/calc.go:12`) — for
  `a == b` both branches return the same value. The E2E test expects it as
  `SURVIVED` with a wrong comment "Max(a, a) is never tested"
  (`internal/pipeline/pipeline_test.go:158`). `i := 1 → i := 0` in `SumTo`
  only adds an extra 0. Reported: 11 of 65 survivors of the self-test come
  from one line (`sc.Buffer(...)`, only a buffer size).
- **Consequence:** noise among the survivors; users chase gaps that do not
  exist; the test suite of mutatest documents a false claim.
- **Fix idea:** mark the equivalent mutants in `testdata/` with
  `//mutatest:ignore` and fix the comment; consider heuristics for obvious
  cases (see v0.5 item 9) and fewer mutants on pure tuning constants
  (buffer sizes, capacities).
- **Note (2026-11-28):** an uncommitted partial fix (`//mutatest:ignore`
  on `Max`, `TestRun` expecting `SKIPPED`) was **reverted** on the owner's
  order before it was verified; the patch is kept at
  `.git/reverted-fixes-2026-11-28.patch`. Still open: `i := 1 → i := 0`
  in `SumTo` cannot be marked per line/mutator without also hiding the
  non-equivalent `i := 1 → i := 2`.
- **Check (2026-11-28, separate agent):** still present. `testdata/calc/calc.go:12` has no ignore; `pipeline_test.go:158` still expects `SURVIVED` with the false comment. `i := 1 → i := 0` (calc.go:31) is only reported, not locked in (`TestRun` does not select `const-num`).

### B3. `KILLED` / `TIMEOUT` without evidence that a test detected the mutant
- **Problem:** the classification treats every failure as detection.
- **Evidence:** `runner.classify` (`internal/runner/runner.go:122`): a
  non-zero exit without a failing test and without a build failure is
  `Killed` ("panic in init, TestMain exit, …") — this also covers failures
  of the go command itself, OOM kills or signals. When the hard kill limit
  fires, the result is always `Timeout` (`runner.go:106`), even if only
  the build was slow (e.g. under parallel load) and no test ever started.
- **Consequence:** infrastructure problems raise the score.
- **Fix idea:** a separate status (e.g. `ERROR`) that does not count in the
  score for: hard kill before any test started (no `run` event), failures
  without any test or build evidence. Keep `Killed` for panics inside tests
  and failing `TestMain` only when there is evidence in the output. Add
  tests for these paths (build timeout, failure without failing test).
- **Check (2026-11-28, separate agent):** still present; references moved: `classify` is `runner.go:122-147` (default `Killed` at 142-145), hard kill → `Timeout` at `runner.go:106-108`; `runner_test.go:39-43` locks "failure without failing test → Killed" in. No `ERROR` status (`runner.go:20-27`). Hard kill during the build not reproduced.

### B4. Flaky tests and shared resources produce false `KILLED`
- **Problem:** the baseline runs once, sequentially and with coverage; the
  mutants run in parallel, with `-vet=off` and without coverage — under
  different conditions.
- **Consequence:** tests that are flaky or share ports, files or databases
  fail under the worker pool and count as killed mutants.
- **Fix idea:** a control run before the mutants: the unmodified code run
  exactly like a mutant (same flags, same parallelism), ideally twice. If
  it fails or is unstable, stop or warn (and suggest `-workers 1`).
- **Check (2026-11-28, separate agent):** reproduced: a test binding a fixed port gives 0 % with `-workers 1` and 75 % (6 false `KILLED`) with `-workers 8`. The baseline is one `go test` call with vet and coverage; mutants use `-failfast -vet=off` without coverage (`coverage.go:164-175`, `runner.go:78-79`).

### B6. The report hides how much code the tests never execute
- **Problem:** since mutants are only generated in executed code (decided
  after v0.3, see "Done"), unexecuted code no longer appears anywhere: calc
  reports `not covered: 0` although `Unused` / `IsZero` exist.
- **Evidence:** a score of 100 % is possible while the selected tests run
  only a small part of the code. Package-level variable initializers never
  get mutants, because they have no coverage blocks.
- **Consequence:** the score is easy to misread as "the code is well
  tested".
- **Fix idea (keeps the decision not to mutate unexecuted code):** show the
  denominator in text and JSON report — executed vs. total statements of
  the mutated packages from the coverage profile (or the number of
  mutation points in unexecuted code, counted but never generated/run) —
  plus a breakdown per mutator (relates to v0.5 item 5). Document the
  package-level-initializer gap in the README limitations.
- **Check (2026-11-28, separate agent):** still present; `-json - testdata/calc` reports `not_covered: 0` although `Unused` (calc.go:48) never runs. calc has no `IsZero` (stale comment in `pipeline_test.go:254`). Initializer gap confirmed: `var W = twice(5) + 1` gets no mutants by default and is shown `(not covered)` with `-uncovered` although it always runs.

### B7. Kills are not traceable, reports not comparable
- **Problem:** neither text nor JSON report says which test killed a
  mutant or how many tests ran; the JSON has no metadata.
- **Consequence:** a `KILLED` cannot be verified without `-log-out`;
  reports from different runs (Go version, `-run`, flags, commit) cannot be
  compared reliably (blocks v0.5 item 4, `-compare`).
- **Fix idea:** record the first failing test and the number of tests run
  per mutant; add `meta` to the JSON: Go version, mutatest version, flags,
  `-run`/`-skip`, git commit (read-only), start time.
- **Check (2026-11-28, separate agent):** still present: `jsonReport` has only `summary` and `mutants` (`json.go:9-12`); no killing test / test count per mutant (`json.go:25-38`, `report.Entry` `report.go:15-20`).

### B8. `-dry-run` shows ignored mutants as "covered"
- **Evidence:** `report.WriteMutants` (`internal/report/report.go`)
  prints only `covered` / `not covered` and ignores `Mutant.Ignored`, so
  `-dry-run` lists mutants suppressed by `//mutatest:ignore` as if they
  would be tested.
- **Fix idea:** print `(ignored)` (and `(ignored, not covered)` with
  `-uncovered`) for mutants suppressed by `//mutatest:ignore`; test all
  states; mention it in README "Ignoring mutants".
- **Note (2026-11-28):** an uncommitted fix (`mutantState` in
  `report.go`, `TestWriteMutantsStates`) was **reverted** on the owner's
  order before it was verified; patch kept at
  `.git/reverted-fixes-2026-11-28.patch`. The bug is present again.
- **Check (2026-11-28, separate agent):** reproduced: `-dry-run testdata/inventory` shows both ignored mutants of `inventory.go:36` (`return-zero`, `relational`) as `(covered)`; `WriteMutants` is `report.go:91-102`.

### B9. `return-zero` still produces mutants that do not compile — PARTLY FIXED (~90 %, owner decision 2026-11-28)
- **Problem:** `return-zero` replaced results so that the mutant did not
  build ("declared and not used", "imported and not used", "X is not a
  type"). Original repro: `-v -mutators return-zero ./internal/mutator` →
  58 mutants, 3 `COMPILE_ERROR`.
- **Status:** the owner stopped further rounds and accepts the current fix
  as ~90 % solved. Causes 1 and 2 are fixed **and independently verified**;
  cause 3 is fixed but **not verified**.
- **Current fix (`internal/mutator/returnzero.go`):**
  1. *Only reads count* (`dropsLastUse`, `prepareUses`, `reads`): plain
     assignment targets (`x = …`, `(x) = …`, `:=` redeclarations,
     `for k = range`) are not reads; `x++`, `x += 1`, `x.f = …` are (as
     the compiler sees it). Counted per file.
  2. *Imports count* (named, renamed via `*types.PkgName`, dot imports via
     `countDotUse`): the last use of an import is never replaced.
  3. *Zero value must still resolve:* `zeroValue` returns the objects its
     text relies on (`T{}` → TypeName, `*new(X)` → universe `new` + type
     parameter, `nil`/`false` → universe) and `Context.resolvesTo` checks
     them with `LookupParent` at the return position; a shadowed name
     (`token := …; return token` → `token{}`) skips the mutant.
  Also: `COMPILE_ERROR` mutants are listed without `-v`
  (`report.WriteText`); the test helper in `mutator_test.go` type-checks
  every proposed mutation of every mutator.
- **Evidence (latest):** `-v -mutators return-zero ./internal/mutator`:
  58 mutants, compile error 0. `./internal/...` return-zero: 176 mutants,
  0 compile errors (verified after causes 1–2; not re-run after cause 3).
  Shadowing module: 14 mutants / 6 `COMPILE_ERROR` → 8 / 0; `-dry-run` of
  `./internal/...` identical before/after cause 3 (no safe mutant lost).
  `go test ./...` green.
- **Remaining ~10 % (open):** cause 3 is unverified; `-mutators
  return-zero ./internal/...` was not re-run after it; untested: results
  inside `if`/`switch`/`for` init statements and `case` clauses (does
  `Scope.Innermost` find the right scope?), packages with type errors
  (incomplete scopes could miss a shadowing local), shadowing by a dot
  import or a declaration in another file, aliases to own struct types
  (`type A = S`).
- **To verify (if picked up again):** rerun the repro and the broad
  `./internal/...` run with a fresh binary; build a throwaway module with
  the untested cases above and check for `COMPILE_ERROR`; compare
  `-dry-run` old/new on a larger project — only shadowed zero values may
  disappear.

### B10. Weak spots in mutatest's own tests
- `runner.Run` and `coverage.RunBaseline` have no direct tests (reported
  package coverage: runner 22 %, coverage 42 %); they are only exercised
  through the E2E tests.
- No tests for the error paths of B3–B5 (build timeout, failure without a
  failing test, flakiness).
- The example modules are tiny: missing are a module with several packages
  (the "which packages test this code" logic), `TestMain`, subtests and
  `t.Parallel`.
- **Check (2026-11-28, separate agent):** still present: coverage runner 22.2 %, coverage 42.3 %; no direct tests of `Run` / `RunBaseline`; two one-package example modules without `TestMain`, subtests or `t.Parallel`.

### B11. Repository and documentation hygiene — FIXED (unverified)
- **Problem:** IDEA.md was outdated: line 3 said "No code yet"; the CLI
  draft in §6 listed flags that do not exist (`-files`, `-diff`,
  `-exclude-mutators`) without marking them as planned, and lacked the
  implemented ones (`-timeout`, `-log-out`, `-test-output`, `-uncovered`).
- **Done:** IDEA.md header now says "implemented (v0.3)", points to
  TODO.md/README and names §10 as authoritative where the concept differs;
  §6 lists exactly the flags of `internal/cli/flags.go` (incl. `-C`,
  `-baseline-timeout`) with current defaults; `-diff`, `-files`,
  `-exclude-mutators` are listed as planned; the timeout line in the §3
  pipeline diagram matches v0.3.
- **To verify:** compare IDEA.md §6 flag by flag with
  `go run ./cmd/mutatest -h` (names, defaults, meaning); read IDEA.md
  §1–§9 for other statements that contradict the code (e.g. timeout
  minimum, "optionally counted as NOT_COVERED", status table) and for
  claims that something is planned although it exists or vice versa.
- **Verification (2026-11-28, separate agent): NOT verified, entry stays.**
  §6 matches `internal/cli/flags.go` and `-h` exactly (17 flags: names,
  types, defaults, meaning); header and §3 timeout line are fixed. The
  To verify list was too narrow (only §1–§9, two of its examples were
  already fine, no check against `mutator.All()` / `go.mod` / TODO.md
  cross-references). Remaining contradictions in IDEA.md:
  1. §4 table lists `unary`, `bitwise`, `const-string`, `branch` as if
     implemented; `mutator.All()` (`internal/mutator/mutator.go:77-81`)
     has 12 mutators, these are planned (TODO v0.5 #8).
  2. §1 score `killed / (killed + survived)` ignores TIMEOUT; code:
     `(killed+timeout)/(killed+timeout+survived)` (`report.go:49-58`).
  3. §7 says coverage uses `golang.org/x/tools/cover`; `go.mod` has no
     dependencies, `internal/coverage/coverage.go` parses the profile.
  4. §6 "Planned (see TODO.md)" names `-files`, `-exclude-mutators`;
     TODO.md v0.5 only has `-diff`.
  5. §5 SKIPPED lacks "no test package links this code"
     (`pipeline.go` `test()`, `runner.go:26`).
  6. §4 rule "check with go/types that the mutation type-checks" is not
     done; only the original package is type-checked (`mutant.go:206-214`).
  7. §4 remove-call / if-err rows and the `_ = x` rule describe deletion;
     the code disables (§10); remove-call skips `panic` (`statements.go:68`).
  8. §1 / §3 step 6 "diff per survivor" does not exist and is not marked
     planned (report shows Before → After, `report.go:63-76`).
  9. §3.1 says files with `//mutatest:ignore` are excluded; §10 and
     `internal/mutant/ignore.go` generate them and report `SKIPPED`.
  10. §2: cgo is skipped per package (`mutant.go:160-161`), not per file;
      `//go:embed` is not handled anywhere in `internal/`.
  11. §7 draft interfaces differ from the code (`Mutations(n, c *Context)`
      `mutator.go:51-54`; `Mutant` fields `mutant.go:26-40`; ID hash also
      covers `End` `mutant.go:302`; no `Result{Output}`, `report.Entry`).
  12. §3 sketch: `go list` / `go test` flags and the temp path
      (`$TMPDIR/mutatest-XXXX/<id>/<base>`, `overlay.go:22,53`) differ.
  13. §6 sample output: summary line differs from `report.go:80`; KILLED
      lines only appear with `-v`.
  14. §9 config `.mutatest.yaml` vs TODO v0.5 #7 `.mutatest.json`.
  README: the "Planned" mutators point to the roadmap in IDEA.md, which
  does not list them (they are in TODO.md v0.5 #8).
- **Done (second fix):** all 14 points and the README pointer:
  (1) §4 table lists exactly the 12 mutators of `mutator.All()`, the 4
  planned ones in a note pointing to TODO v0.5 #8; (2) §1 score formula
  with timeout; (3) §7 coverage "own parser, no dependency"; (4) §6
  planned: only `-diff` is in TODO, `-files`/`-exclude-mutators` marked as
  unscheduled ideas; (5) §5 SKIPPED includes "no test package links the
  code"; (6) §4 rule: only the original package is type-checked; (7) §4
  remove-call/if-err rows and the unused-variables rule describe disabling,
  remove-call skips `panic`; (8) §1/§3 step 6: no diff, before → after;
  (9) §3.1: `//mutatest:ignore` lines are generated and `SKIPPED`,
  `ignore-file` excludes; (10) §2: cgo per package, `//go:embed` not
  handled; (11) §7 core types copied from the code (`Mutator`, `Mutation`,
  `Mutant`, `report.Entry`, ID hash with `End`); (12) §3 diagram: real
  `go list`/`go test` flags and temp path; (13) §6 sample output with the
  real summary line and "without -v only SURVIVED"; (14) §9 config
  `.mutatest.json`, remaining mutators listed. README "Planned" points to
  TODO.md v0.5 #8 and IDEA §9.
- **To verify (second fix):** repeat the first verification's method on
  the whole IDEA.md (§1–§11, not only the listed points) against the
  code, `go.mod`, `-h`, README and TODO.md; especially §7 types vs
  `internal/mutator/mutator.go`, `internal/mutant/mutant.go`,
  `internal/report/report.go`; §3 flags vs `internal/coverage/coverage.go`
  and `internal/runner/runner.go`; §10 entries still true after the B1,
  B14, B15 fixes. Note: §6 sample output now says "without -v only
  SURVIVED" — this changes if B9's "show COMPILE_ERROR without -v" is
  implemented again.

### B12. Mutant IDs depend on the selected mutators (side effect of B1)
- **Problem:** when duplicates are merged, the alphabetically first
  mutator wins. `return 5 → return 0` is `const-num` with all mutators, but
  `return-zero` with `-mutators return-zero` — a different mutant ID for
  the same change.
- **Consequence:** comparing reports by ID (v0.5 item 4 `-compare`, B7)
  breaks when the mutator selection differs between runs.
- **Fix idea:** derive the ID from the mutated file content (or file +
  range + replacement, without the mutator), so equal changes get equal
  IDs regardless of the selection; at least document the limitation in
  DECISIONS.md and the README.
- **Check (2026-11-28, separate agent):** reproduced: `return 5 → return 0` at `inventory.go:55:10` is `2baacaba9493` (const-num) with all mutators and `21a5e9ab9de9` (return-zero) with `-mutators return-zero`; the ID hash includes the mutator (`mutant.go:302`).

### B13. Other side effects and gaps of the B1 fix
- `negate-cond` skips `==`/`!=` always — also when `equality` is not
  selected or is ignored with `//mutatest:ignore equality`; then that
  condition gets no mutant at all.
- Ignoring crosses mutators: `//mutatest:ignore return-zero` also turns the
  identical `const-bool` mutant into `SKIPPED`. Correct by behaviour, but
  may surprise users; not explained in the README next to the directive.
- Only byte-identical results are merged; behaviourally equal mutants that
  look different (e.g. `!(a < b)` vs `a >= b`) still count twice.
- **Fix idea:** make the negate-cond skip depend on `equality` being active
  and not ignored on that line; document the ignore behaviour at
  "Ignoring mutants"; consider normalising simple negations.
- **Check (2026-11-28, separate agent):** still present, doc point partly done. `-mutators negate-cond` on `if a == b` yields no mutant (`conditions.go:27`). Cross-mutator ignoring is documented, but under "Mutators" (README), not under "Ignoring mutants". The `!(a < b)` vs `a >= b` example does not occur today: `relational` only shifts boundaries (`binary.go:40-43`); replace the example or mark it hypothetical.

### B14. Toolchain warning: wrong rebuild hint, missing when only the toolchain is newer — FIXED (unverified)
- **Found by:** verification of "Fixed after v0.3" (2026-11-28, separate
  agent); the fix "a file the tests never execute could abort the run"
  works only partly.
- **Problem:** (a) for a module with `go 1.27` (no patch version, the
  usual form) the warning suggests `GOTOOLCHAIN=go1.27 go build …`, which
  the go command rejects: `go: invalid toolchain: go1.27 is a language
  version but not a toolchain version (go1.27.x)`. (b) No up-front warning
  when the toolchain that actually runs `go list`/`go test` is newer than
  mutatest's build while the go directive is not (`toolchain go1.27.4`
  line, `GOTOOLCHAIN=go1.27.4`, or the system Go upgraded after mutatest
  was built). Then every import fails ("export data version 5 is greater
  than maximum supported version 2") and the user only sees per-package
  "type-checking … (mutations needing type information are skipped)"
  warnings without cause or rebuild hint.
- **Evidence:** `internal/pipeline/pipeline.go:401-408` builds the hint as
  `"go"+moduleGo` and compares only `res.GoVersion` (go directive) with
  `runtime.Version()`. Repro (a): module `go 1.27`, mutatest built with
  1.26.5 → hint `GOTOOLCHAIN=go1.27`. Repro (b): module `go 1.26.0` +
  `toolchain go1.27.4`, `GOTOOLCHAIN=auto mutatest -dry-run .` → no
  toolchain warning, only the type-checking warning.
- **Consequence:** silently weaker mutation set (type-dependent mutators
  lose information in every package); the suggested fix command fails.
- **Fix idea:** compare `runtime.Version()` with the toolchain the go
  command really uses (`go env GOVERSION` in the module dir, or the
  compiler version in the export data), and suggest a valid toolchain
  name (that version, or `go<directive>.0` / the `toolchain` line when the
  directive has no patch).
- **Done:** `goToolchain` (`internal/pipeline/pipeline.go`) runs
  `go env GOVERSION` in the module directory (after GOTOOLCHAIN switching);
  `toolchainWarning(toolchain, moduleGo, built)` uses that version, falls
  back to the go directive, compares only language versions (patch
  releases change neither syntax nor export data) and never suggests a
  bare language version (`go1.27` → `go1.27.0`). Tests:
  `TestToolchainWarning` (10 cases incl. both repros), `TestGoToolchain`.
  Manual repro with a mutatest built by Go 1.26.5 in a scratch module:
  (a) `go 1.27` → hint `GOTOOLCHAIN=go1.27.0`; (b) `go 1.26.0` +
  `toolchain go1.27.4` → warning with `GOTOOLCHAIN=go1.27.4` before the
  type-checking warnings.
- **To verify:** both repros again; check that `GOTOOLCHAIN=go1.27.0 go
  build …` and the suggested hints are accepted by the go command; a
  module whose toolchain equals mutatest's build (no warning); `GOTOOLCHAIN=local`
  with an older local Go (no false warning); a failing `go env` (warning
  falls back to the directive, no crash); `devel` builds of mutatest.

### B15. Unexecuted unparsable files still cause type-checking warnings — FIXED (unverified)
- **Found by:** verification of "Fixed after v0.3" (2026-11-28, separate
  agent).
- **Problem:** a file the selected tests never execute and that mutatest's
  go/parser cannot parse is skipped silently (correct), but its partial AST
  is still type-checked, so the package gets a type-checking warning that
  names that file, claiming "mutations needing type information are
  skipped" although types of the executed files are still available.
  Also, the "Done" text says the parse warning states whether the tests
  execute the file — the message (`internal/mutant/mutant.go:188`) does not.
- **Evidence:** module `go 1.27.4`, package without imports, `r.go`
  executed, `r_gen.go` (method with type parameters) not executed;
  mutatest built with Go 1.26.5: `warning: type-checking ex.com/m127/r:
  r/r_gen.go:5:37: undefined: T (mutations needing type information are
  skipped)`, yet the arith mutant in r.go is still generated.
  Code: `mutant.go:186-195` keeps the partial AST, `:215-217` warns with
  the first type error.
- **Consequence:** noise from code the tests cannot reach (contradicts the
  stated benefit of the executed-code-only change) and a misleading
  warning text.
- **Done:** `generatePackage` (`internal/mutant/mutant.go`) reports a type
  error only if it is located in a file that gets mutants (executed and
  parsed); errors in skipped files are ignored. The warning text now says
  "mutations that need the missing type information are skipped". The
  wrong claim in "Done" ("the warning says whether the tests execute the
  file") is corrected. Test: `TestGenerateTypeErrorsOnlyFromMutatedFiles`
  (type errors only in an unexecuted unparsable file and an unexecuted
  file → no warning; type error in an executed file → warning).
- **To verify:** the verifier's repro (Go 1.27.4 module, executed `r.go`,
  unexecuted `r_gen.go` with a generic method, mutatest built with
  1.26.5) must print no type-checking warning; an import error in an
  executed file must still warn; type errors *caused* in an executed file
  by a declaration that lives in a skipped file (e.g. executed code calls
  a function from the unparsable file) still warn — decide whether that
  is wanted.
- **Fix idea:** suppress or downgrade type errors located in unparsed or
  unexecuted files (`types.Error.Pos` → file), word the warning as "type
  information may be incomplete", and make the doc text match the parse
  warning (or add "executed"/"not executed" to it).

### B16. Code that only runs in `init()` of a linked package is `SURVIVED` although no test exercises it — FIXED (unverified)
- **Problem:** `Mutant.Tested` is derived from baseline coverage, and
  execution during `init()` counts as covered. If any test runs in the
  test binary, a mutant in code that only `init()` runs (e.g. package `c`
  linked into the binary of `a`, whose `TestA` never calls it) stays
  `SURVIVED`.
- **Evidence (2026-11-29, verifier of B5 round 2):** m5 (c's code only in
  `init()`, c linked into a's binary where `TestA` runs, `TestA` never
  calls lib): 17 `SURVIVED` on HEAD and on the B5 fix.
- **Cause:** `internal/mutant/mutant.go`, `newMutant` (`Tested` from
  coverage); `init()` execution is indistinguishable from execution by a
  test. A test ran, but none exercised the code.
- **Consequence:** the same false `SURVIVED` as in B5 for this case; does
  not match B5's title literally.
- **Fix idea:** measure coverage after `init()` (profile difference to a
  run with `-run '^$'`) and treat blocks covered only by that run as not
  tested.
- **Evidence (2026-11-29, owner's run on a real module):** the same in
  one package: `init()` of `cron_jobs.go` registers ~40 jobs
  (`registerCron(&cronJob{Interval: 5 * time.Minute, …})`); with
  `-run '^TestEnergyManagementOnOffs$'` (a test that never touches them)
  their `const-num`/`const-bool`/`remove-call`/`arith` mutants were
  `SURVIVED`.
- **Done (2026-11-29, fixed outside the loop on the owner's request;
  second version the same day after the owner's decision "init-only code
  gets no mutants at all" — the first version made them `NO_TESTS`):**
  `internal/coverage/coverage.go`: the baseline uses `-covermode=atomic`
  (counts, safe with parallel tests); new `Profile.Beyond(base)` returns a
  set-mode profile of the blocks executed more often than in `base`
  (counts of duplicate blocks from several binaries summed).
  `internal/coverage/pertest.go`: per-test binaries also use `atomic`
  (same build flags as the baseline, so the build cache is shared;
  `Select` still uses `Count > 0`). `internal/pipeline/pipeline.go`: new
  `initOnly` runs the same test binaries with `-run '^$'` (`-skip`
  cleared) and returns `prof.Beyond(initRun)`; `newSession` passes
  `initOnly(baseline)` as `mutant.Options.Coverage`, so init-only code
  gets no mutants (`NOT_COVERED` with `-uncovered`, never run; files with
  only such code are not analysed); `testedCoverage` (B5 mixed case)
  applies `initOnly` to its second baseline too ("tested-init"). A failing
  extra run gives a warning and the old behaviour. New progress line
  "running the test binaries without tests (code run only from init() gets
  no mutants)…". Code that a test executes on top of init stays mutated
  (`SURVIVED` if unchecked). Given up (owner's choice): a test that only
  checks init's result can no longer kill such a mutant. Tests:
  `TestBeyond` (`internal/coverage/coverage_test.go`); `TestNoTests`: no
  mutant for `TestNone$`, `TestIntegration$`, `TestNothing$`, `TestResult$`
  (was `NO_TESTS`/`NO_TESTS`/`SURVIVED`/–); `TestCompute$` and
  `TestNothing$|TestCompute$` → `SURVIVED`; subtest `uncovered` →
  one `NOT_COVERED`; `TestNoTestsPerPackage`: `x + 1` (only c's init, the
  m5 case) has no mutant in both cases. Both tests in both `-per-test`
  modes. Docs: README (status table, `NOT_COVERED`/`NO_TESTS` reasoning),
  IDEA.md (pipeline step 2, status table), DECISIONS.md (bullet "Package
  initialization (B16)", per-test covermode). Gate green
  (`go build ./...`, `go vet ./...`, `go test ./...`).
- **To verify:** the m5 reproduction from the evidence on HEAD vs. the
  fix (expect `SURVIVED` → no mutant); a same-package case like the
  owner's (struct literal constants in `init()`, a test that does not use
  them; package variable initializer `var x = f()`; `TestMain` setup);
  code called both from `init()` and by a test is still mutated and
  `SURVIVED` (also with `t.Parallel` subtests calling it from several
  goroutines — atomic counts must not lose increments); a `TestMain` that
  fails when no test runs → warning and old behaviour, no abort; the B5
  mixed case (binaries with and without a running test) with init code in
  both; `-schemata` statuses unchanged against the overlay mode; timing on
  a large package (owner's module: baseline and per-test time
  before/after, build cache reuse between baseline and per-test builds,
  fewer mutants); non-determinism: code that goroutines started in
  `init()` keep running — counts may differ between runs, the claim is
  only that this errs towards mutating. Not checked on the owner's module
  (only on the test examples).

### B17. `TestResolveTargets` fails with a `TMPDIR` containing `//`, so the gate is red — FIXED (unverified)
- **Found by:** review of v0.5-1, 2026-11-29, separate agent.
- **Problem:** `internal/cli` `TestResolveTargets` expects the path built
  from `TMPDIR` verbatim (with `//`), while `resolveTargets` normalises it.
- **Evidence:** `loop.sh gate` fails in `internal/cli` `TestResolveTargets`
  (the gate's `TMPDIR` contains `//`); everything else green. Same failure
  on a HEAD copy with the gate's `TMPDIR`; the item's code passes with a
  clean `TMPDIR`.
- **Consequence:** the gate cannot report green, independent of the change
  under review; every loop round is affected.
- **Fix idea:** in the test, compare with `filepath.Clean` / `filepath.EvalSymlinks`
  of the expected path.
- **Done (found 2026-11-29 while choosing a bug, not fixed in this step):**
  already changed in commit c024433 (v0.5-10 round 1):
  `internal/cli/args_test.go` `newModule` uses
  `filepath.Clean(t.TempDir())`. Checked: `TMPDIR=$TMPDIR/b17x` (macOS
  `TMPDIR` ends in `/`, so the path has `//`) and `TMPDIR=/tmp//b17y/`
  → `go test -count=1 ./internal/cli/` ok.
- **To verify:** run the gate itself (`.claude/skills/feature-loop/loop.sh
  gate` / bugfix gate, both build `TMPDIR` as `${TMPDIR}/…-loop`); check that
  no other test in the repo compares raw `t.TempDir()` paths with resolved
  ones (e.g. `TestResolveTests*`, `TestResolveTargetsWithoutGoMod`) and that
  a `TMPDIR` behind a symlink (`/tmp` → `/private/tmp`) passes too.

### B18. An explicit `testdata`, `_x` or `.x` directory passes the early `-tests` check and fails only after discovery
- **Found by:** review of v0.5-10, 2026-11-29, separate agent.
- **Problem:** `hasTestFiles` never skips the start directory
  (`if path == dir { return nil }`), but `go` leaves `./tests/testdata/...`,
  `./onlyunderscore/_x/...` and `./.hid/...` empty.
- **Evidence:** in module m1, `mt-new -dry-run -tests tests/testdata` prints
  "discovering packages…" and then "mutatest: discover: no package of the
  module containing … matched"; `go list ./tests/testdata/...` reports
  "matched no packages". Same for `-tests onlyunderscore/_x` and
  `-tests .hid`. Location: `internal/cli/args.go`, `hasTestFiles`,
  `path == dir`. README promises "Rules, all checked before the baseline
  runs … like ./..., testdata … not searched".
- **Consequence:** the message comes late and does not help; contradicts
  "wrong paths fail before the baseline" (before `go list`) of Acceptance 4.
- **Fix idea:** also check the start directory and its path parts below the
  module root for `testdata`, `_` and `.` prefixes; alternatively call
  `go list` early for paths that find nothing. Add test cases.

### B19. A symlink to a test directory is wrongly rejected by `-tests`
- **Found by:** review of v0.5-10, 2026-11-29, separate agent.
- **Problem:** `filepath.WalkDir` does not follow a symlinked start path,
  while `os.Stat` reports a directory.
- **Evidence:** with `ln -s tests linktests`, `mt-new -dry-run -tests
  linktests` says "no *_test.go file in this directory or below", although
  `go list ./linktests/...` finds `m1/linktests/a` and `m1/linktests/b`.
  `-tests linktests/a` and the positional directory work. Location:
  `internal/cli/args.go`, `hasTestFiles`.
- **Consequence:** a valid call fails with a wrong message.
- **Fix idea:** resolve the start path with `filepath.EvalSymlinks` first;
  add a test case.

### B20. Docs say a positional directory means "mutate this package", but all executed module code is mutated
- **Found by:** review of v0.5-10, 2026-11-29, separate agent.
- **Problem:** README.md (around line 52, "Directories and package patterns
  say "mutate this package""), the former v0.5-10 item ("positional
  directories … stay "mutate this package"", "mutant.Generate only walks
  the selected packages") and DECISIONS.md (6) are wrong.
- **Evidence:** `mt-4a61518 -dry-run testdata/split/tests/add` and `mt-new`
  with the same argument both mutate `calc/calc.go:6`, i.e. code outside
  the given directory's package. The premise "Generate walks only the
  selected packages" is false (already true at 4a61518).
- **Consequence:** readers assume a positional directory mutates only its
  own package; the real difference to `-tests` is only recursion and the
  runtime filter.
- **Fix idea:** README and IDEA: a directory selects the tests of that one
  package and likewise mutates all executed code of the module.
- **Note (2026-11-29, while fixing B22/B23, not a fix of this entry):** the
  README paragraph after the argument table now says that a directory
  selects the tests and all executed module code is mutated, and
  `cli.TestPositionalDirectoryLikeTests` shows it for
  `testdata/split/tests/add`. Still open: the argument table row, IDEA.md
  and DECISIONS.md decision (6) / "Positional `*_test.go`" entry ("mutate
  this package").

### B21. Done entry "`-files` filter" in TODO.md still describes the removed flag — FIXED (unverified)
- **Found by:** review of v0.5-10, 2026-11-29, separate agent.
- **Problem:** the entry still says the flag exists.
- **Evidence:** TODO.md:825 "### `-files` filter …" with "Improved: With
  `-files x.go` only that file is mutated"; the code rejects it with "flag
  provided but not defined: -files". The implementer named this in "To
  verify".
- **Consequence:** TODO.md, the single status source, contradicts the code.
- **Fix idea:** mark the entry "removed in v0.5-10" or point to DECISIONS.md.
- **Done (2026-11-29):** the Done entry "`-files` filter" in TODO.md now
  has the heading suffix "— REMOVED in v0.5-10" and a first bullet saying
  the flag no longer exists, that `-tests` replaced it and that the rest is
  history. No code change (the rejection of `-files` was already tested in
  `TestParseFlagsTests`).
- **To verify:** read the Done entry; `go run ./cmd/mutatest -files x.go`
  still prints "flag provided but not defined: -files"; no other place in
  TODO.md/README.md/IDEA.md describes `-files` as existing
  (`grep -n -- '-files' *.md`).

### B22. (suspected) `-tests` in a `go.work` workspace mutates only the module of the tests; docs and invariant 9 are imprecise, no test — FIXED (unverified)
- **Found by:** review of v0.5-10, 2026-11-29, separate agent.
- **Problem:** in a workspace, code of other workspace modules that the
  tests execute is not mutated; this is neither documented for `-tests` nor
  tested. CLAUDE.md invariant 9 says "only the module containing the working
  directory".
- **Evidence:** workspace `ws` (modules `app`, `lib`): `-tests app/tests`
  mutates only `app.go`, never the executed `lib.Add`; called from `ws/lib`
  it mutates `app`, not the working directory's module. Behaviour measured,
  matches positional directories; not measured: which reading the owner
  intends ("the module code these tests execute" can be read differently).
- **Consequence:** unclear contract; the invariant wording does not match.
- **Fix idea:** state "the module of the selected tests" in README, DECISIONS.md
  and CLAUDE.md invariant 9; add a workspace test case.
- **Done (2026-11-29):** behaviour kept, contract documented: README
  (positional arguments section and "What is never mutated"), DECISIONS.md
  ("Workspaces: the module of the selected tests is mutated", with the
  reason) and CLAUDE.md invariant 9 now say "the module that contains the
  given directories/test files (the working directory of the go
  commands)". New end-to-end test `cli.TestTestsInWorkspace`: temp
  workspace `app`+`lib`, `-tests app/tests` with `-C ws` and `-C ws/lib`
  lists only mutants of `example.com/app`, although the test executes
  `lib.Add`.
- **To verify:** the owner still has to confirm that this reading is
  intended (the entry was "suspected"/unclear contract); run
  `go test -run TestTestsInWorkspace ./internal/cli/`; check the docs
  against the measured behaviour, also for positional directories in a
  workspace (not covered by the new test) and for a call without paths
  from inside `lib`.

### B23. Test gaps for `-tests` — FIXED (unverified)
- **Found by:** review of v0.5-10, 2026-11-29, separate agent.
- **Problem:** not covered automatically: `-C` together with `-tests`,
  symlinked directories, explicit `testdata`/`_`/`.` roots, workspaces, the
  log line "test packages:" for `-tests <file>`, positional directory vs
  `-tests` with the same directory (recursion), spaces and duplicates in
  `-tests`.
- **Evidence:** `TestResolveTargetsTestFileLikeTests` compares two calls that
  both go through `resolveTestPaths`; a shared error there would show only
  in `TestResolveTests`. B18 and B19 would not be noticed by any test.
  Acceptance 3 of the item compared only calc and inventory (no
  cross-package positional case, no JSON comparison).
- **Consequence:** regressions in these paths go unnoticed.
- **Fix idea:** add cases for B18, B19 and `-C` to `TestResolveTestsErrors`
  / `TestResolveTests`, plus the other gaps listed above.
- **Done (2026-11-29):** new tests: `TestConfigTests`
  (`internal/cli/flags_test.go`, through `parseFlags`+`config`): `-C` with
  a relative `-tests` directory and with a relative test file from below
  the root, spaces and duplicates in the list (`" suite , suite ,"` →
  one `./suite/...`), the log lines "test packages: …" (also for
  `-tests <file>`) and "selected tests: …", a positional directory
  (`./suite/deep`, not recursive) vs. `-tests` with the same directory
  (`./suite/deep/...`), each with explicit expected values instead of
  comparing two calls. `TestPositionalDirectoryLikeTests`
  (`internal/cli/cli_test.go`, end-to-end with `pipeline.List` on
  `testdata/split/tests/add`): positional directory and `-tests` give the
  same mutant IDs, and both include `calc/calc.go` (cross-package
  positional case). Workspace: `TestTestsInWorkspace` (B22).
- **To verify:** not covered on purpose: symlinked directories (B19) and
  explicit `testdata`/`_`/`.` roots (B18) — both bugs are still open, a
  test for them would fail today; add the cases when B18/B19 are fixed.
  No JSON comparison of a full run between positional and `-tests` (only
  the `-dry-run` mutant list). Check that the new tests fail when the
  respective code is broken (e.g. drop `appendUnique` in `buildTarget`, or
  the `-C` base in `config`).

### B24. Temp directory is left behind on SIGPIPE — FIXED (unverified)
- **Found by:** review of v0.5-10, 2026-11-29, separate agent (older problem,
  not part of v0.5-10).
- **Problem:** with output piped to a closing reader the `mutatest-*` temp
  directory is not removed. Invariant 8 only covers SIGINT/SIGTERM.
- **Evidence:** `mt-4a61518 -dry-run testdata/calc 2>&1 | head -1` raises
  the number of `$TMPDIR/mutatest-*` from 53 to 54; with `mt-new` and
  `| head` empty directories also remain.
- **Consequence:** piping the output accumulates temp directories.
- **Fix idea:** ignore or catch SIGPIPE, tolerate write errors on stderr and
  ensure cleanup via `defer`.
- **Done (2026-11-29):** `cli.Main` ignores SIGPIPE
  (`signal.Ignore(syscall.SIGPIPE)`), so a write to a closed stdout/stderr
  returns EPIPE instead of killing the process; stdout and stderr are
  wrapped in `pipeWriter`, which cancels the run's context on EPIPE, so the
  pipeline stops like after SIGINT and the deferred workspace cleanup runs.
  Test `TestBrokenPipeCleanup` (`internal/cli/cli_test.go`): re-runs the
  test binary as mutatest (`-dry-run testdata/calc`) with stdout+stderr on
  a pipe that is closed after the first line and its own `TMPDIR`; fails
  if the child is killed by a signal or a `mutatest-*` directory remains
  (fails without `signal.Ignore`, checked). Manual: `TMPDIR=… mt -dry-run
  testdata/calc 2>&1 | head -1` (and `2>/dev/null | head -1`): old binary
  leaves 1 directory, new 0. CLAUDE.md invariant 8 mentions it.
- **To verify:** a full run (not `-dry-run`) piped into `head -1`: the run
  must stop soon (EPIPE on the next progress line cancels it) and leave no
  `mutatest-*`/`go-build*`; exit code is 1 then (write error) — check that
  this is acceptable; Windows has no SIGPIPE (test skipped there).

---

### B25. `remove-call` on logging calls floods the survivors with noise — FIXED (unverified)
- **Found by:** real run on an external project (gobrain, `main` package,
  `energymanagement_1_test.go` with mutatest 4a61518
  `-files energymanagement.go`, built with go1.27.4), 2026-11-29.
- **Problem:** `remove-call` removes logger calls such as
  `d.ctx.L("prio run started", …)` / `ctx.L(…)`. Tests practically never
  assert log output, so these mutants always survive.
- **Evidence:** 18 of 62 `SURVIVED` in that run were removed `ctx.L(…)`
  calls (e.g. `energymanagement.go:104`, `:158`, `:173`, `:195`, `:216`,
  `:348`).
- **Consequence:** almost a third of the survivors are noise; the score is
  pushed down (60.8 % instead of ~71 % without them and B26) and the real
  gaps are harder to find. Each such mutant also costs a full test run
  (median 7.5 min there).
- **Fix idea:** skip calls to well-known logging APIs (`log.*`, `slog.*`,
  logger methods like `Debug*`/`Info*`/`Warn*`/`Error*`/`Print*`) and make
  it configurable for project loggers (e.g. `-skip-calls regexp`, or the
  config file v0.5-7). Decide and document the rule in IDEA.md;
  table-driven cases per skipped and per still-mutated call.
- **Done (2026-11-29, manual fix outside the loop):**
  `internal/mutator/statements.go`: `RemoveCall` got a field
  `Skip *regexp.Regexp`, matched against the called function's
  `types.Func.FullName()` (methods, interface methods, generic functions
  via `Origin`) or the callee's source text; `DefaultSkipCalls` = plain
  logging of `log` / `log/slog` (`Print*`, `Debug*`, `Info*`, `Warn*`,
  `Error*`, `Log`, `LogAttrs`, `*Context`), not `Fatal*`/`Panic*`/`Set*`,
  not `fmt.Print*`. `mutator.All()` uses the default; `WithSkipCalls`
  replaces it. New flag `-skip-calls regexp` (`internal/cli/flags.go`,
  validated before the baseline; replaces the default, `''` disables) →
  `pipeline.Config.SkipCalls *string` (nil = default). Tests:
  `mutator_test.go` (default skips 9 log/slog forms; keeps `log.Fatal`,
  `l.Panicf`, `log.SetFlags`, `fmt.Println`, plain call; zero value keeps
  log; skip by full name `(*p.Ctx).L`, by callee text `\.L$`, interface
  method, generic function), `flags_test.go` (default, `''`, invalid
  regexp). README flag table + mutator table, IDEA §4, §6, decision in DECISIONS.md.
  Manual: module with `log.Printf`, `slog.Info`, `c.L(…)`, `bump()` →
  `-dry-run -mutators remove-call`: default 2 mutants (`c.L`, `bump`),
  `-skip-calls='\.L$'` 3 (log/slog again, no `c.L`), `-skip-calls=` 4.
- **To verify:** rerun the gobrain case (`energymanagement_1_test.go`) with
  `-skip-calls '<default>|\.L$'` (or its full name `(*…).L`) and check the
  18 `ctx.L` survivors are gone and nothing else disappeared; check that
  mutant IDs of the remaining mutants are unchanged against 4a61518 (B12:
  IDs may depend on the mutant set); check third-party loggers (zap,
  logrus) are reachable by full name; decide whether "replaces the
  default" is the wanted UX (the owner may prefer an additive flag); the
  config file (v0.5-7) does not exist yet, so only the flag configures it.

### B26. Mutators produce mutants that are always equivalent — FIXED (unverified)
- **Found by:** same run as B25, 2026-11-29. Specific cases of B2.
- **Problem / evidence:**
  - `arith` turns `x * -1` into `x / -1`; for integers both are `-x`.
    4 such `SURVIVED` (`energymanagement.go:193`, `:214`, `:301`, `:379`,
    `parent.power * -1`).
  - `const-bool` mutates the result of a function whose result no caller
    uses (`disableLastLowerPriority` returns `bool`; its only call
    `m.disableLastLowerPriority(d, m.priorities, i+1)` discards it):
    `return true → false` (`:385`) and `return false → true` (`:400`)
    can never be detected.
- **Consequence:** 6 more false gaps in one 409-line file; users chase
  tests that cannot exist.
- **Fix idea:** in `arith`, do not swap `*`↔`/` when one operand is the
  constant `1` or `-1`; for result mutations, skip unexported functions
  whose results are discarded at every call site in the package. "No
  mutation" cases for both in `mutator_test.go`.
- **Done (2026-11-29, manual fix outside the loop):** `arith`
  (`internal/mutator/binary.go`, `isUnitConst`): no `*`↔`/` swap when the
  right operand is the constant 1 or -1. New `internal/mutator/discarded.go`:
  `Context.resultDiscarded` / `inDiscardedFunc` / `discardedFuncs` — an
  unexported function or method, called ≥1× and only as a statement
  (`f()`, `go f()`, `defer f()`), never used as a value, its name not used
  in any in-package `*_test.go` (`mutator.TestNames`), for methods no
  interface method of the package with the same name; then `const-bool`,
  `const-num` (whole result only) and `return-zero` skip its return
  results. `mutator.Context` got `Files` and `TestNames`;
  `internal/mutant/mutant.go` fills them (`inPackageTestNames`; analysis
  off if a package or test file does not parse). Tests in
  `mutator_test.go`: 7 arith cases (±1 skipped; `1 * a`, `a * -2`, `a + 1`,
  `a % 1` still mutated), 12 discarded-result cases (statement/defer/go
  calls skipped; used once, exported, never called, func value, named in
  test, interface method name, func literal, partial result still
  mutated; const-num, return-zero, generic). Docs: README mutator table +
  "Results nobody reads", IDEA §4, DECISIONS.md. Manual (`-dry-run`, module
  with `v.disable(p)` discarded, `_ = checked(p)`, `p * -1`): HEAD 4
  mutants, fix 2 (`false→true` in `disable` and `p * -1 → p / -1` gone),
  the remaining IDs unchanged.
- **To verify:** rerun the gobrain file and check the 4 `parent.power * -1`
  and the 2 `disableLastLowerPriority` survivors are gone and no killed
  mutant disappeared; try a function only called from another package's
  code via an exported wrapper (must still be skipped only if all its uses
  are statements); method values (`f := v.g`), method expressions
  (`(*m).g`), calls through embedded structs, `//go:linkname`, build-tag
  variants of test files; whether reflect-based callers (e.g. `reflect`
  `MethodByName`) matter — unexported methods are not reachable by
  reflection calls, so they should not.

### B27. Slow suites make each timeout mutant cost ~36 minutes — FIXED (unverified)
- **Found by:** same run as B25, 2026-11-29.
- **Problem:** the automatic timeout is `-timeout-factor` (5) × the test
  time of the affected packages. With a slow suite (minutes, tests wait
  real seconds) a mutant that deadlocks runs until that limit.
- **Evidence:** the 3 `TIMEOUT` mutants (removed `m.lock.Unlock()` at
  `energymanagement.go:136`, `:167`, `:171`) took 2147 s each, together
  107 of ~517 minutes of mutant run time; `SURVIVED` took 7.5 min median,
  `KILLED` 26 s median.
- **Consequence:** a few deadlock mutants dominate the runtime; users do
  not know they should set `-timeout`.
- **Fix idea:** base the automatic limit on the time of the tests that
  actually run for the mutant (per-test data exists since v0.5-1) instead
  of the whole package; or cap it and print a hint ("slow suite: consider
  -timeout"). Document in README "Timeouts".
- **Done (2026-11-29, manual fix outside the loop):**
  `internal/gotest/gotest.go` `TestTimes` (baseline time of each
  top-level test per package). `internal/pipeline/pipeline.go`:
  `timeoutPolicy.limit(pkgs, tests)` uses, when per-test selected `tests`,
  the package's time outside top-level tests + the selected tests' times,
  capped at the package time (`testRunTime`); `slowest` + a log note
  "slow suite … consider a fixed -timeout" if some mutant may wait > 5 min
  (`slowSuiteHint`). Tests: `TestTimeoutPolicyPerTest` (9 cases: all,
  fast/slow/both/unknown test, parallel cap, missing data, minimum; the
  note helper), `TestTestTimes`. Docs: README flag table + "Timeouts",
  IDEA §6, DECISIONS.md. Manual: module with `TestFast` (hits the mutant,
  an endless loop) and `TestSlow` (sleeps 4 s): HEAD limit test 21.7 s /
  kill 31.7 s (run 32 s), fix test 5 s / kill 15 s (run 15 s), both
  `TIMEOUT`.
- **To verify:** rerun the gobrain case and compare the 3 `TIMEOUT` run
  times (were 2147 s each); check that no mutant becomes a false `TIMEOUT`
  because the baseline time of a test is much lower than with the mutant
  (cache warm-up, `TestMain` setup attributed to overhead); check with
  `t.Parallel` tests and with `-per-test=false` (must keep the old limit);
  check that the note appears only for slow suites; the kill allowance
  (build time) is unchanged and dominates for fast tests (15 s for a 5 s
  test limit).

### B28. (reported) Wall time far above the sum of mutant run times — FIXED (unverified)
- **Found by:** same run as B25, 2026-11-29. **Not reproduced.**
- **Problem:** the run took 8 h 53 min wall time (`time`: 26 % CPU), but
  the per-mutant `duration_ms` in the JSON report sum to ~517 min, i.e.
  ~1 h with 9 workers; baseline + per-test coverage took ~10 min.
- **Possible causes (unchecked):** the machine slept during the overnight
  run; workers effectively serialised (go build cache / build of a huge
  `main` package); `duration_ms` not covering build or queue time.
- **Next step:** reproduce on a machine that does not sleep, log start/end
  per worker and compare with `duration_ms`; only then decide whether this
  is a mutatest bug.
- **Done (2026-11-29, diagnosis, the reported run was not reproduced):**
  every `duration_ms` and the phase times are measured with Go's monotonic
  clock, which on macOS does not advance while the computer sleeps; `time`
  measures wall-clock time. That explains the report if the machine slept
  overnight. `pipeline.Run` now logs after the mutant phase "tested N
  mutants in <run time> (sum of mutant run times <sum>, <W> workers)" and,
  if the wall clock advanced more than max(1 min, 10 %) beyond the
  monotonic clock, "the wall clock advanced …: the computer was probably
  asleep for about …, which no run time counts" (`runSummary`, test
  `TestRunSummary` with the reported numbers).
- **To verify:** reproduce: start a run on a slow module, put the Mac to
  sleep for a few minutes, wake it; the summary must name the sleep. Run
  on a machine that does not sleep and compare run time × workers with
  the sum: a large gap there would mean serialised workers (still open,
  not investigated). Whether the build/queue time per mutant is part of
  `duration_ms`: build yes (`runner.Run` times the whole `go test`), queue
  time no.

### B30. With `-schemata`, expression guards change the evaluation order of the original code; statuses differ — FIXED (unverified)
- **Found by:** review of v0.4-12, 2026-11-29, separate agent.
- **Problem:** the expression guard `func() T {…}()` turns an ordinary
  operand into a function call. gc evaluates calls before ordinary
  operands. If an expression reads a variable that another call in the same
  expression modifies, the result changes even with the switch off. The
  item required "evaluated exactly as before — … same order" and statuses
  that "must mean the same as today".
- **Evidence:** `order/order.go` in a throwaway module (reviewer scratch,
  `$S/m1/order/order.go`) contains `return counter*2 + bump()` where `bump`
  does `counter++`. `go test` gives `F=4`; the `baseline-schemata` log with
  `-schemata` gives `F=2`. Status comparison new vs. `-schemata`:
  `1cb5a23ec98b` SURVIVED → KILLED, `98657c4375ce` KILLED → SURVIVED,
  `cff1ecea6999` (incdec) KILLED → SURVIVED. Code:
  `internal/schema/schema.go:672-681` (render, expression form) and
  `exprSwitchable` from line 380.
- **Consequence:** mutation results can be silently wrong with `-schemata`.
  The schema baseline catches it only if a test fails on the changed
  original value (see check 2f of the review: then the whole package falls
  back to per-mutant overlays). `-schemata` must not become the default
  before this is fixed.
- **Fix idea:** set no expression guard if the enclosing expression, up to
  the statement, (a) contains a call or receive outside the guard and (b)
  the guard reads ordinary operands (variables, fields, index, dereference).
  Use the statement form or fall back to a per-mutant overlay instead.
  Alternatively always use the statement form when the expression contains
  further calls. Add the regression case `x*2 + bump()` to
  `testdata/schemata`.
- **Done (2026-11-29):** `internal/schema/schema.go`: new
  `analyzer.keepsOrder` (with `readsVar`), called in `guardFor` before an
  expression guard is accepted. A guard that reads any variable is only
  placed if the rest of the enclosing expression up to its statement or
  declaration (other statements, e.g. `if` init or bodies, and function
  literal bodies excluded) has no call except conversions and no receive;
  otherwise the search climbs to the next enclosing node (an expression
  that contains the call, the statement form) or the mutant falls back
  with the new reason `ReasonOrder` ("guard would change the evaluation
  order"). Tests: `TestBuild` cases `Order` (`counter*2 + bump()`: the
  `*` mutant is guarded only together with `bump()`, regex check) and
  `OrderDefine` (`x, y := counter * 3, bump()` → `ReasonOrder`); both fail
  without the check (checked by disabling it). End-to-end: B32.
- **To verify:** the reviewer's original module (`return counter*2 +
  bump()`, `F=4` with go test) with `-schemata`: `baseline-schemata` log
  must give the same value and all statuses must equal the run without
  `-schemata`. Edge cases not covered by a test: method calls with
  pointer receivers that change a field read elsewhere in the expression,
  `x[i] = f()` (statement form), map index with a call in the key, a
  package-level `var v = counter*2 + bump()` (root is the ValueSpec),
  guards nested in other guards. Measure how many guards the conservative
  rule loses on `./internal/...`.

### B31. Documentation understates B30 (README, DECISIONS.md) — FIXED (unverified)
- **Found by:** review of v0.4-12, 2026-11-29, separate agent.
- **Problem:** the README says the order of reads versus calls is kept only
  as far as the specification defines it; DECISIONS.md calls it
  "unspecified anyway". Nowhere does it say that the behaviour of the
  original can change, that statuses can differ between the modes, and that
  only the schema baseline remains as a safeguard. The README also states
  that statuses are "identical", which is only shown for calc and
  inventory.
- **Evidence:** `git diff -- README.md DECISIONS.md` (README diff lines
  about 64 and 106; DECISIONS.md section "Semantics").
- **Consequence:** the owner could make `-schemata` the default without
  knowing the risk.
- **Fix idea:** fix B30. Until then document the deviation and its
  consequence explicitly, and record in TODO.md as a condition before any
  default switch.
- **Done (2026-11-29):** README "Mutant schemata" has a paragraph
  "Evaluation order" (why a guard can change the original's behaviour, the
  rule now applied, the fallback reason, the schema baseline as second
  safeguard and its new warning), the "identical statuses" sentence now
  says it is a test on calc/inventory/schemata, not a proof; the
  Limitations bullet and DECISIONS.md "Semantics" no longer say "only as
  far as the spec defines it / unspecified anyway" but describe B30 and
  its fix. Example summary line updated to 20 of 24.
- **To verify:** read README and DECISIONS.md against the code of B30;
  decide whether TODO.md needs an explicit condition before `-schemata`
  becomes the default (e.g. a run on a larger real module with equal
  statuses) — not added here.

### B32. No test detects a changed evaluation order with `-schemata` — FIXED (unverified)
- **Found by:** review of v0.4-12, 2026-11-29, separate agent.
- **Problem:** `TestSchemata` and `testdata/schemata` check only single
  evaluation (`f() < g()`), not reading a variable versus a call. A likely
  error of this class goes unnoticed; B30 itself passes the gate.
- **Evidence:** `internal/pipeline/schemata_test.go`,
  `testdata/schemata/schemata.go` — no such case.
- **Consequence:** regressions in the guard choice stay undetected.
- **Fix idea:** add a case `counter*2 + bump()` with a test that enforces
  the original order to `testdata/schemata`; the statuses of both modes
  must be equal.
- **Done (2026-11-29):** `testdata/schemata/schemata.go` has `Order`
  (`counter = 1; return counter*2 + bump()`), `schemata_test.go` has
  `TestOrder` (expects 5, i.e. bump before the read). `TestSchemata`
  (`internal/pipeline/schemata_test.go`) now expects "20 of 24 mutants
  switched …" for testdata/schemata: with a guard that changes the order
  `TestOrder` fails in the schema baseline, the package falls back and the
  summary differs — checked by disabling `keepsOrder` (summary "0 of 24
  … schema build or its baseline fails: 20"). The statuses of both modes
  are still compared.
- **To verify:** run `go test -run TestSchemata ./internal/pipeline/`; break
  `keepsOrder` (return true) and see `TestSchemata/schemata` and
  `TestBuild` fail.

### B33. Package-level schema fallback discards all switched mutants; the warning is hard to read — FIXED (unverified)
- **Found by:** review of v0.4-12, 2026-11-29, separate agent.
- **Problem:** one problem in the schema baseline (as in B30) switches the
  whole package to per-mutant overlays; in the reviewer's module `m2` that
  were 9 mutants. The warning "the tests fail with the schema build
  (KILLED)" names a mutant status instead of "baseline red" and names
  neither the failing test nor the cause.
- **Evidence:** console output of `m2` (reviewer scratch);
  `internal/pipeline/schemata.go`, warning in `prepareSchemata`
  (`s.cfg.logf("warning: …%s", out.Status, …)`).
- **Consequence:** the user does not learn why the speed-up is lost; only
  speed is affected, not correctness.
- **Fix idea:** reword to "baseline fails" and name the first failing test.
  Optionally bisect by mutant instead of discarding whole packages.
- **Done (2026-11-29, wording part):** the warning in
  `prepareSchemata` (`internal/pipeline/schemata.go`) now reads "warning:
  the baseline fails with the schema build (<cause>); per-mutant overlays
  for <packages>", where `schemaFailure` names the first package that does
  not build, else the first failing test (`pkg.TestName`), else the first
  failing package, else points to the `baseline-schemata` log. Test
  `TestSchemaFailure`.
- **To verify:** trigger a schema baseline failure (e.g. disable
  `keepsOrder` on testdata/schemata) and read the warning. **Not done:**
  bisecting by mutant instead of dropping the whole package (optional part
  of the fix idea; speed only) — decide whether it stays open as its own
  item.

### B34. `go-build*` directories remain in `$TMPDIR` after SIGINT (existing behaviour) — FIXED (unverified)
- **Found by:** review of v0.4-12, 2026-11-29, separate agent.
- **Problem:** after SIGINT the `go-build*` working directories of the
  aborted go command stay in `$TMPDIR`. HEAD behaves the same without
  `-schemata`; v0.4-12 did not cause it.
- **Evidence:** `ls $S/tx` and `ls $S/ty` after `kill -INT` (reviewer
  scratch, `TMPDIR` set per run); `mutatest-*` itself was removed.
- **Consequence:** litter in `$TMPDIR`.
- **Fix idea:** put `GOTMPDIR` into the workspace so the workspace removal
  cleans it up as well.
- **Done (2026-11-29):** `overlay.NewWorkspace` creates `<workspace>/gotmp`,
  `Workspace.Env()` returns `GOTMPDIR=<that>`. It is passed to every go
  command that builds: `discover.LoadEnv` (new, `Load` calls it without
  env), the coverage baseline (`BaselineConfig.Env`), `go test -c` of the
  per-test coverage (`PerTestConfig.Env`), and all `runner` runs
  (`runner.Config.Env`, the schema env var is now appended instead of
  replacing it). The workspace is now created before discovery
  (`pipeline.open`), because `go list -export` builds too. Test `TestEnv`
  (`go env GOTMPDIR` sees it, removed by `Close`). Manual: `kill -INT`
  after 1/3/6/10 s on testdata/inventory with own `TMPDIR` and empty
  `GOCACHE`: old binary leaves a `go-build*`, new leaves nothing.
- **To verify:** SIGINT during each phase (discovery, baseline, per-test
  coverage, mutants, schema baseline) with a separate `TMPDIR`; `-keep`
  must keep `gotmp` inside the kept workspace; side effect: with `-keep`
  a failing discovery now leaves an (empty) workspace and prints "kept
  temporary files"; `go env GOVERSION` (toolchain check) still runs
  without `GOTMPDIR` (does not build).

### B35. `-diff`: changed files with a space in the name are never recognised
- **Found by:** review of v0.5-2, 2026-11-29, separate agent (F1).
- **Problem:** if a file name contains a space, git appends a TAB to the
  `+++ b/<name>` header line. `Parse` takes the name including that TAB
  (`internal/gitdiff/gitdiff.go:155-156`, `cur = name[2:]`), so the key never
  matches the real path.
- **Evidence:** raw output of `git diff --unified=0 … HEAD -- "sp ä.go"` ends
  with `+++ b/sp ä.go<TAB>`. In the reviewer's throwaway module m1,
  `mt-new -dry-run -diff HEAD` lists only `a.go:8`, nothing for
  `sp ä.go:4` (changed line 4), although the log counts "2 changed … files".
  The quoted-name case in `TestParse` is hand-written and has no TAB.
- **Consequence:** changed code is silently counted as unchanged, without a
  warning.
- **Fix idea:** strip a trailing `\t` from the `+++` line. Add a `TestLoad`
  case with real git and a file name containing a space.

### B36. `-diff A...B` / `A..B` do not compare against the working tree
- **Found by:** review of v0.5-2, 2026-11-29, separate agent (F2).
- **Problem:** README (line 155) and `TestDiffFlag` recommend
  `origin/master...HEAD`. For range refs git compares merge-base with B, so
  the line numbers belong to B, not to the files that are mutated.
  Untracked files are added on top anyway.
- **Evidence:** module m1 with 3 inserted lines in the working tree:
  `-diff HEAD~1...HEAD` gives "0 mutants on changed lines, 15 outside";
  `-diff HEAD~1` correctly gives `a.go:11` (2 mutants).
- **Consequence:** locally, with uncommitted changes, wrong lines are
  selected or changed lines are missing. The documented statement "the
  working tree … against `<ref>`" is false for range refs.
- **Fix idea:** reject range refs, or resolve `A...B` with `git merge-base`
  and then compare against the working tree. Adjust docs and test.

### B37. `-diff`: the git setting `diff.interHunkContext` changes the result
- **Found by:** review of v0.5-2, 2026-11-29, separate agent (F3).
- **Problem:** the fixed git options lack `--inter-hunk-context=0`.
  DECISIONS.md claims the user configuration cannot change the format. With
  the setting, git merges hunks and unchanged lines in between count as
  changed (`internal/gitdiff/gitdiff.go:70-73`).
- **Evidence:** `git -C m1 config diff.interHunkContext 10`, then
  `-dry-run -diff HEAD~1`: 4 mutants including the unchanged `a.go:7`
  (`return a + b`); without the setting 2. Raw output shows hunk
  `@@ -3,6 +3,9 @@` with context lines.
- **Consequence:** too many mutants are added; the score is no longer the
  score of the changed lines.
- **Fix idea:** add `--inter-hunk-context=0`. Additionally count only `+`
  lines in `Parse` instead of the length from the hunk header. Test with
  `-c diff.interHunkContext=…`.

### B38. README: the previous example now sits in the new "Only changed lines" section
- **Found by:** review of v0.5-2, 2026-11-29, separate agent (F4).
- **Problem:** the new section "Only changed lines" was inserted before the
  block `mutatest -workers 8 -json report.json -threshold 80 ./...`, which
  belongs to the examples before it.
- **Evidence:** README.md:142-177 — the example and the exit codes now stand
  under `-diff`.
- **Consequence:** the reader attributes the example to `-diff`.
- **Fix idea:** move the section behind the exit codes.

### B39. (suspected) `-diff`: pure deletions produce no mutants, so a deleting pull request is "n/a"
- **Found by:** review of v0.5-2, 2026-11-29, separate agent (F5).
- **Problem:** when only code is deleted (e.g. a check), no remaining line
  counts as changed, not even the neighbouring one. This is documented, but
  in CI it is a gap: the behaviour change stays untested.
- **Evidence:** `TestParse` case "pure deletion" and README:157-159. Not yet
  measured: how often this hides a real behaviour change on a realistic pull
  request.
- **Consequence:** a pull request that only deletes reports "n/a" and
  `-threshold` does not trigger.
- **Fix idea:** optionally mark the lines around a deletion, or print a
  notice. An entry in DECISIONS.md is enough for now.

### B40. `-dry-run -diff`: the outside count appears only on stderr
- **Found by:** review of v0.5-2, 2026-11-29, separate agent (F6).
- **Problem:** Acceptance 1 names `-dry-run` together with the outside count.
  In a dry run there is only the progress line on stderr; neither the list
  nor JSON contains the number, because `-dry-run` ignores `-json` (as
  before).
- **Evidence:** `-dry-run -diff HEAD testdata/inventory`: 0 listed, stderr
  line "18 outside"; stdout has no count.
- **Consequence:** a script evaluating stdout does not see the number.
- **Fix idea:** make the acceptance precise, or print a footer line in the
  dry run.

### B41. Embedded fixture subdirectories without a `.go` file are not in the cache key; the cache returns stale results
- **Found by:** review of v0.5-3, 2026-11-29, separate agent (F1).
- **Problem:** `HashTree` takes non-Go files only when they sit next to a
  `.go` file, under `testdata/`, or are root files. A subdirectory such as
  `cases/`, `static/` or `migrations/` is never hashed, although such
  directories are often embedded with `//go:embed` or read by tests via a
  relative path.
- **Evidence:** module with a test that embeds `cases`: run 1 → SURVIVED
  `n > 10 → n >= 10` (75 %). Then the line `10 false` was appended to
  `cases/a.txt`. Run 2: "4 of 4 … cached", SURVIVED, 75 %. `-no-cache` →
  KILLED, 100 %. Expected per the notes of v0.5-3: "any change in a
  dependency of the tests must invalidate the entry". Code:
  `internal/cache/hash.go:128-129`.
- **Consequence:** silently wrong statuses and a wrong score, without any
  warning.
- **Fix idea:** hash everything below every directory that holds a Go file,
  recursively, except VCS directories, nested modules and the outputs.
  Alternatively take `EmbedFiles`/`TestEmbedFiles` from `go list -json`. Add
  a case `pkg/a/static/x.txt` to `TestHashTree` and an E2E case with an
  embedded non-Go subdirectory.

### B42. The cache key holds a hash of the whole module tree, so editing any Go file re-runs every mutant
- **Found by:** review of v0.5-3, 2026-11-29, separate agent (F2).
- **Problem:** "Better" of v0.5-3 promises that after a small change only
  mutants with changed inputs run. The tree hash over the whole module is in
  every key, so any change of any `.go` file, even a comment, invalidates all
  entries. DECISIONS.md fixes this on purpose and postpones the refinement.
- **Evidence:** `internal/pipeline/cache.go:131-134` (by design).
- **Consequence:** the cache helps only unchanged re-runs, interrupted runs,
  new mutators and a different `-diff`. The main case "edit code, run
  again" does not profit.
- **Fix idea:** a follow-up roadmap item: key per package from the
  dependency closure of the affected test packages, fixtures added
  conservatively.

### B43. README describes the limits of the cache key incorrectly
- **Found by:** review of v0.5-3, 2026-11-29, separate agent (F3).
- **Problem:** README, section "Result cache", last list item, says only
  "other environment variables, files outside the module, network, time"
  are missing from the key. IDEA.md says more correctly "files outside the
  hashed set". Inputs inside the module that tests really use (see B41) are
  not named.
- **Evidence:** README section "Result cache" against the measurement in
  B41.
- **Consequence:** users rely on every file of the module being covered.
- **Fix idea:** correct together with B41, or name the exception explicitly
  (non-Go subdirectories outside `testdata/`).

### B44. (suspected) A load-dependent `TIMEOUT` is cached permanently
- **Found by:** review of v0.5-3, 2026-11-29, separate agent (F4).
- **Problem:** a `TIMEOUT` caused by machine load counts as killed until the
  cache is reset.
- **Evidence:** `cacheable()` in `internal/pipeline/cache.go:182-188`;
  documented in DECISIONS.md. Not measured: how often a load-dependent
  timeout is stored in practice.
- **Consequence:** a distorted score persists until someone uses `-no-cache`.
- **Fix idea:** do not cache `TIMEOUT`, or only with a fixed `-timeout`.

### B45. Misleading progress line when every result comes from the cache
- **Found by:** review of v0.5-3, 2026-11-29, separate agent (F5).
- **Problem:** the line `testing 22 mutants with 9 workers (timeout 5× …)`
  appears although nothing runs. With inventory the summary says `tested 2
  mutants`, but the 2 are the SKIPPED ones. That counting existed before
  (HEAD: `tested 18` incl. SKIPPED) but is more visible now.
- **Evidence:** second calc run with a full cache; second inventory run.
- **Consequence:** cosmetic.
- **Fix idea:** subtract cache hits and SKIPPED in the line.

### B46. (suspected) Test gaps in the new cache logic
- **Found by:** review of v0.5-3, 2026-11-29, separate agent (F6).
- **Problem:** no test would notice these obvious errors: a field such as
  `tested`, `replacement` or `range` missing in `key()`; a field missing in
  `goEnvVars`; `-run`/`-skip`/`-tags` missing in the global key (only
  `-timeout-factor` is tested); a changed production file (the E2E changes
  only `calc_test.go`).
- **Evidence:** `internal/pipeline/cache_test.go:94-141`. Not measured by
  mutating the cache code itself.
- **Consequence:** a regression of the key would return stale results
  unnoticed.
- **Fix idea:** table test over the fields of the global and the mutant key,
  plus an E2E case with a changed `calc.go`.

### B47. (suspected) Cost of hashing a large module is not measured
- **Found by:** review of v0.5-3, 2026-11-29, separate agent (open point of
  "To verify" that nobody measured).
- **Problem:** the tree hash runs before discovery and again before storing.
  Neither the implementer nor the reviewer measured its cost on a large
  module (also not on mutatest itself).
- **Evidence:** nothing measured yet.
- **Consequence:** unknown overhead per run on big repositories.
- **Fix idea:** time `HashTree` on a large module and on `./...` of
  mutatest; if relevant, cache file hashes by mtime/size.


## v0.4 — planned

Owner decision 2026-11-29: mutant schemata become v0.4; everything that
was planned or in progress as v0.4 moved to v0.5 with the same item
number (former `v0.4-N` = `v0.5-N`). Git history, loop branches and pull
requests created before that day still say `v0.4-N`. The schemata item is
numbered 12 (not 1): the old items used `v0.4-1` … `v0.4-11`, and their
loop branches (e.g. `loop-v0.4-1-round-1`) already exist on `origin`.

Ordered by expected value. Each item: what changes, why it is better,
notes for the implementer. Item IDs are `vX.Y-<number>` and are never
renumbered (the move above was a one-time owner decision). Automated
implementation: skill `/feature-loop` — an item gets
`— IMPLEMENTED (unverified)` from the implementer, then a separate
reviewer decides: accepted → the item is deleted here and listed under
"Done"; accepted with findings → the same, plus one bug entry per finding;
not accepted → `— NOT ACCEPTED` with a Verification bullet and another
round.

## v0.5 — planned

Moved from v0.4 on 2026-11-29 (owner decision, see v0.4 above): same item
numbers, same rules; former `v0.4-N` = `v0.5-N`.

### 1. Per-test coverage: run only the tests that reach a mutant — NOT ACCEPTED
- **Change:** record coverage per test (one baseline run per test, or
  `-coverprofile` per `-run ^TestX$`), store which tests cover which
  blocks, and run each mutant with `-run` limited to those tests.
- **Better:** the biggest speed-up available. Today every mutant re-runs all
  tests of every affected package; in real projects most of them never touch
  the mutated line.
- **Notes:** the baseline gets slower (N runs), so cache it (see 3). A
  mutant without covering tests is `NOT_COVERED` as today.
- **Acceptance:**
  1. `go run ./cmd/mutatest -v testdata/calc/calc_test.go` and the same for
     `testdata/inventory`: per-mutant statuses (JSON `id`/`status`) and the
     summary are identical to HEAD (22 mutants 16/5/1, 77.3 %; 18 mutants
     10/6/0, 2 skipped, 62.5 %).
  2. `-dry-run` output on both examples is byte-identical to HEAD (no
     per-test runs for `-dry-run`).
  3. With `-log-out`, every mutant's `_mutant.txt` has a `tests:` line
     naming only the tests whose own coverage reaches it (inventory:
     `qty > 10` → `TestDiscount`; `s.items == 0` → `TestAddTake TestTakeEmpty`).
  4. A test that fails alone (order-dependent) → warning `no per-test
     coverage for <pkg>`, its mutants run all tests (`tests: all (no
     per-test selection)`), statuses unchanged.
  5. `-per-test=false` restores the old run (all tests of all affected
     packages); `NO_TESTS` cases (B5: `-run` without match, `t.Skip`,
     init-only package) give the same statuses with and without it.
  6. User `-run` (also subtest patterns like `TestTable/one`) and `-skip`
     keep their meaning (selection is appended to `-skip`).
- **Done (round 1):** new `internal/coverage/pertest.go`: `RunPerTest`
  (`go test -c -covermode=set -coverpkg` per package, `-test.list`, each
  test alone via `go tool test2json` with `-test.count=1 -test.timeout`,
  coverprofile per test, parallel with `-workers`, own process group),
  `PerTest.Select` (covering tests, package set, fallback), `SkipTests`.
  `runner.setProcessGroup` exported as `SetProcessGroup`.
  `pipeline`: `Config.PerTest`, `session.perTestCoverage` (only packages
  affected by runnable mutants; packages without a running test kept),
  per-mutant `-skip`/package selection in `session.test`, `tests:` line in
  `_mutant.txt`. CLI flag `-per-test` (default true). Tests:
  `TestSkipTests`, `TestSelect` (10 cases incl. nil, error, unknown and
  test-less packages), `TestRunPerTest` (5 run/skip cases on calc),
  `TestRunPerTestBuildError`, `TestPerTestFlag`, pipeline `TestPerTest`
  (temp module: selection, subtest `-run`, alternation `-run`,
  order-dependent package fallback, statuses equal on/off, sources
  unchanged), `TestNoTests`/`TestNoTestsPerPackage` now run with
  `PerTest` false and true, `TestRun` with `PerTest: true`. Docs: README
  flag table + "How it works", IDEA §3.2, §6, §7, §9, §10 "Per-test
  coverage" (decisions: `-skip` instead of `-run`, fallback, default on).
  Numbers: calc 21.2 s vs HEAD 20.2 s, inventory 7.4 s vs 7.1 s (builds
  dominate; +1 `go test -c` and 7 resp. 5 test-binary runs, still one
  `go test` per mutant); `./internal/gotest ./internal/report`
  (relational,equality,const-bool, 31 mutants): 20.7 s → 8.8 s, statuses
  identical.
- **To verify (round 1):** Not covered: Windows (no process group, path
  of `go tool -n`); fuzz targets and examples with output in per-test runs
  (only by reasoning); tests using `t.Parallel` or `TestMain` with setup
  that writes files (per-test runs execute in the package dir, many in
  parallel); a test passing alone but failing together with another
  selected test (documented as `KILLED`); large modules (baseline cost of
  N processes, no cache yet, item 3); `-log-out` does not store the
  per-test runs' logs; JSON report has no test list; the timeout still
  uses the full package test time. `loop.sh gate` fails in
  `internal/cli` `TestResolveTargets` because of the gate's `TMPDIR` with
  `//` — same failure on HEAD, unrelated to this item.
- **Verification (2026-11-29, separate agent): NOT ACCEPTED.**
  - **Works (measured):** calc: 22 mutants 16/5/1, 77.3 %, id/status hash
    identical to HEAD; inventory: 18 mutants 10/6/0 + 2 skipped, 62.5 %,
    hash identical. `-dry-run` on both examples byte-identical to HEAD (no
    per-test phase). `-log-out` inventory: `qty > 10` → `TestDiscount`,
    `s.items == 0` → `TestAddTake TestTakeEmpty`. Throwaway module m3:
    `-run`/`-skip` with subtests, alternation, fuzz (`-skip=TestTable/one`,
    `-run=TestTable/two`, `-run=TestTable|FuzzMax`,
    `-skip=TestTable/one|TestMin`, `-run=Fuzz`, `-skip=Test`) give equal
    statuses on/off. m4 (test hangs alone, `-baseline-timeout 3s`): warning,
    all tests, 4x KILLED. SIGINT during the per-test phase: exit 1, TMPDIR
    empty, process group gone. Workspace app+lib started in app: only app
    mutated, sources hash-identical. Snapshot before/after identical.
  - **Not working:**
    - **F1 (high, measured): order-dependent tests turn KILLED into
      SURVIVED.** `TestCheck` passes alone but detects the broken global
      state together with `TestInc`; a mutant reached only by `TestInc` runs
      with `TestInc` only and survives. Module m1, `-per-test=true|false
      ./...`: `calls += 2 → calls -= 2` and `→ calls += 3` SURVIVED with,
      KILLED without; score 40 % with, 60 % without. Acceptance 4 only
      covers "fails alone", not "passes alone, detects combined". Fix idea:
      document as known limit (README, DECISIONS.md); optionally run tests with
      shared state together, or hint to re-check SURVIVED with
      `-per-test=false`.
    - **F2 (medium, measured): coverage of skipped tests is discarded.**
      `runOne` returns nil when `TestsRan` is false
      (`internal/coverage/pertest.go:336-337`), so a test that asserts and
      then calls `t.Skip` never counts as covering; if a weak test covers
      the line, only it runs. Module m2: with per-test all 4 SURVIVED
      (`tests: TestWeak`); without, `!(x < 0)` and `return 0` KILLED, 50 %.
      Fix idea: keep the profile of skipped tests when a coverprofile file
      exists; B5's "skip does not count" applies to NO_TESTS, not to the
      selection.
    - **F3 (medium, measured): docs promise too much.** README "How it
      works" step 5 and DECISIONS.md only name "fails alone" / "fails combined
      → KILLED"; F1 and F2 are missing, so users take SURVIVED as certain.
      Fix idea: describe both limits and point to `-per-test=false`.
    - **F4 (low, suspected — derived from code, measured only with 3 s):**
      a test that hangs alone blocks until the baseline timeout; every
      single run uses `Timeout: s.cfg.BaseTimeout`
      (`internal/pipeline/pipeline.go:358`), default 10m (+1m). m4 with
      `-baseline-timeout 3s`: per-test phase took 5.06 s, baseline only ms;
      with the default ≈ 10 min (not measured). Fix idea: derive the
      timeout from the package test time (factor x PackageTimes, lower
      bound).
    - **F5 (low, measured, pre-existing on HEAD):** gate red because of
      `internal/cli` `TestResolveTargets` (TMPDIR with `//`); recorded as
      B17, not part of this item.
  - **Weaknesses of Acceptance / To verify:** Acceptance 1–6 compare
    statuses only on calc/inventory and with tests that fail alone; shared
    state that passes alone (F1) and `t.Skip` after an assertion (F2) are
    missing. "Better" (speed) is not an acceptance criterion; the numbers
    given show a slight slowdown on calc/inventory. To verify names "passes
    alone, fails combined", not the opposite, result-distorting direction
    (F1). To verify correctly states the gate failure pre-exists, but the
    gate stays red. The tests in the diff cover selection, fallback,
    subtest `-run` and package fallback, but not F1/F2.

### 4. Score history and comparison
- **Change:** `-compare old.json` reads a previous JSON report and prints
  the score delta plus newly surviving / newly killed mutants (matched by
  mutant ID).
- **Better:** answers "did my tests get better or worse?" and lets CI fail
  on regressions instead of a fixed `-threshold`.

### 5. Per-package / per-file score breakdown
- **Change:** text report and JSON gain a breakdown of the score by package
  (and optionally by file).
- **Better:** shows where the test gaps are concentrated instead of one
  global number.

### 6. HTML report
- **Change:** `-html report.html`: a self-contained page with every file,
  surviving mutants highlighted inline with their diff.
- **Better:** survivors are easier to understand in context than in a list
  of `file:line` entries.

### 7. Config file
- **Change:** a project config (flags, mutators, excluded files/packages,
  threshold) so CI and local runs use the same settings.
- **Better:** no long command lines; settings are versioned with the code.
- **Notes:** open decision — the stdlib has no YAML/TOML parser, so prefer
  `.mutatest.json` or justify a dependency (CLAUDE.md conventions).

### 8. Remaining mutators
- **Change:** `unary` (`!x`→`x`, `-x`→`x`), `bitwise` (`&`↔`|`, `<<`↔`>>`),
  `const-string` (`"abc"`→`""`), `branch` (`break`↔`continue`).
- **Better:** covers more kinds of bugs (sign errors, flag handling, string
  defaults, loop control).
- **Notes:** each needs "must not compile-break" cases in `mutator_test.go`
  (e.g. `continue` outside loops, string constants in const decls).

### 9. Housekeeping and robustness
- Run mutatest on itself (`mutatest ./internal/...`) as an acceptance test
  and fix what it finds.
- Timeouts under parallel load: the baseline is measured with one process;
  consider scaling the automatic timeout with `-workers` (builds on v0.3).
- Windows: untested; test binaries are not killed on timeout there.
- Go version independence: mutatest parses and type-checks with the
  `go/parser` / `go/types` compiled into its binary, so a module that needs
  a newer Go than mutatest was built with can use syntax mutatest cannot
  read (today: warning, and such files are not mutated — see "Fixed after
  v0.3"). Idea: build a small analysis helper with the module's toolchain,
  or document building mutatest with `GOTOOLCHAIN=<module go>`.
- Equivalent mutants: consider heuristics that skip obvious ones
  (e.g. `a > b` vs `a >= b` when both branches return the same value).

### 11. `-skip-failing`: ignore tests that are already red without mutation (owner request 2026-11-29)
- **Change:** new opt-in flag `-skip-failing` (default off). When the
  baseline has failing tests, mutatest does not abort; it collects every
  failing **top-level test per package** from the `-json` events
  (`internal/gotest`), prints a warning listing them, and runs the rest of
  the pipeline as if they did not exist: they never run for any mutant and
  their coverage does not count. Design and rules: IDEA.md §8
  "`-skip-failing`".
- **Better:** projects with a few known-broken tests (or a red test on
  `master` that is not yours to fix) can still be mutation-tested without
  first editing tests or crafting a `-skip` regex by hand; without the flag
  behaviour is unchanged (baseline must be green).
- **Notes for the implementer:**
  - Exclusion must be **per package**: a global `-skip '^TestX$'` would also
    drop a passing `TestX` in another package. Per-test mode already builds
    a per-package `-run` list — remove ignored tests there; for
    `-per-test=false` build a per-package `-skip` (or `-run` without them).
  - Coverage: the baseline profile includes the failing tests' blocks.
    Re-measure coverage without the ignored tests (or use per-test
    coverage and drop their entries) so code executed only by them gets no
    mutants / is `NOT_COVERED` with `-uncovered`.
  - Still abort (with a clear message) on: build or vet failure, baseline
    timeout, a failure not attributable to a top-level test (panic /
    `os.Exit` / `TestMain` failure — later tests never ran), and when no
    test remains after ignoring.
  - A failing subtest ignores its whole top-level test.
  - Report: list ignored tests in the text summary (warning on stderr) and
    in the JSON report (new field, e.g. `ignored_tests: [{package, test}]`);
    `-test-output` / `-log-out` should still show why they failed.
  - Combination with `-tests` / positional `*_test.go`: if every selected
    test fails, abort ("no test left").
  - CLAUDE.md invariant 5 ("the baseline must be green") needs a precise
    wording: with `-skip-failing` it applies to the non-ignored tests.
    Record the decision in DECISIONS.md and update the README flag table.
  - Tests: an example module (or a case in `testdata/`) with one
    deliberately failing test: without the flag → abort as today; with it →
    the run completes, the failing test is listed, never runs per mutant
    (check via `-log-out`), and a mutant killed only by that test is not
    counted as `KILLED`. Plus a same-named passing test in another package
    that must still run.

### 12. Pass `go test` flags through after `--` (owner request 2026-11-29)
- **Change:** everything after a standalone `--` is passed verbatim to
  `go test`, e.g.
  `mutatest -v ./... -- -tags unit -race -ldflags=-X=main.v=1`.
  Before `--` the syntax stays as today (mutatest flags, then packages /
  directories / `*_test.go` files). Today `--` is rejected: Go's `flag`
  package stops at it and the rest ends up in the positional arguments,
  which fails with "flags must come first" (`internal/cli/flags.go`).
- **Better:** any `go test` / build flag a project needs (`-tags`,
  `-race`, `-gcflags`, `-ldflags`, `-mod`, `-shuffle`, `-cpu`, test-binary
  flags such as `-myflag=x`, …) works without mutatest having to mirror
  each one as its own flag; command lines can be copied from the
  project's normal `go test` call.
- **Notes for the implementer:**
  - Split the arguments at the first standalone `--` **before**
    `fs.Parse`: left part as today, right part = pass-through list. Only
    the exact token `--` separates; `--tags` (double dash, no space) stays
    an ordinary flag as today. `--` with nothing after it is allowed
    (empty list). Usage text and the error "flags must come first" should
    mention `--`.
  - The list must reach **every** `go test` call with the same content:
    baseline/coverage (`internal/coverage/coverage.go`), per-test coverage
    (`internal/coverage/pertest.go`), mutant runs (`internal/runner`) and
    the `-schemata` builds. Put it after mutatest's own flags and before
    the package list, never through a shell (CLAUDE.md).
  - Build-affecting flags (`-tags`, `-gcflags`, `-ldflags`, `-asmflags`,
    `-mod`, `-modfile`, `-race`, `-msan`, `-asan`, `-trimpath`, `-pgo`,
    `-buildvcs`) must also go to `go list` in `internal/discover`,
    otherwise discovery and type checking see a different set of files
    than the tests (e.g. files behind `//go:build unit` would neither be
    found nor mutated). Decide which flags are forwarded to `go list`
    (allow-list of build flags) and record it in DECISIONS.md.
  - Reject with a clear usage error (exit 2) the flags mutatest controls
    itself, because they would break invariants or the `-json` parsing:
    `-count`, `-json`, `-overlay`, `-timeout`, `-cover`, `-covermode`,
    `-coverpkg`, `-coverprofile`, `-c`, `-o`, `-exec`, `-run`, `-skip`,
    `-v`, `-list`, `-fuzz`, `-bench` (point the user to mutatest's own
    `-run`, `-skip`, `-timeout` instead). Both forms `-x v` / `-x=v` and
    `--x` must be recognised. Decide whether `-args` (test-binary flags)
    is allowed and how it is checked.
  - `-tags` both as mutatest flag and after `--`: either error or merge —
    decide and document (DECISIONS.md); keep the existing `-tags` flag for
    compatibility.
  - The baseline timing that drives the automatic timeout runs with the
    same pass-through flags (e.g. `-race` makes tests slower), so timeouts
    scale automatically; verify this.
  - Show the pass-through flags in `-v` output and in the JSON report
    (e.g. `go_test_flags: [...]`) so runs stay reproducible.
  - Docs: README flag table / usage example, IDEA.md §6 (CLI).
  - Tests: `parseFlags` table cases (split at `--`, empty list, `--tags`
    without separator, forbidden flags in both forms, `--` right after the
    flags: `mutatest -- -tags unit` = default `./...`); an end-to-end case
    with a `testdata/` module whose production and test file have
    `//go:build unit`: without `-- -tags unit` no mutants there, with it
    the file is mutated and the expected mutants are `KILLED`/`SURVIVED`;
    a check (e.g. via `-log-out` or a fake `go`) that the flags reach the
    baseline, per-test coverage and mutant runs, also with `-schemata`.

---

## Done

### v0.4 — in progress

| What | How it made the project better |
|---|---|
| v0.4-12: opt-in flag `-schemata`: one schema overlay per package with every mutant guarded by a run-time switch (`MUTATEST_MUTANT`), each package built once; per-mutant overlay fallback for constant expressions, guards that do not type-check and failing schema baselines (per package); schema baseline with the switch off; new package `internal/schema`, `internal/pipeline/schemata.go`, example module `testdata/schemata` | Build-heavy packages get faster without losing mutants: reviewer measured 17.0 s → 6.5 s on a generated build-heavy module (implementer: mutant phase ~70 s → ~17 s); calc (18 of 22 switched) and inventory (16 of 16) statuses and summary identical, `-dry-run` byte-identical, panic lines point to original source, sources unchanged, gate PASS; not yet shown on a real project and `-schemata` must stay opt-in until B30 is fixed — verified 2026-11-29, separate agent; open: B30, B31, B32, B33, B34 |

### Bug fixes 2026-11-29 (manual, not yet verified by a separate agent)

| What | How it made the project better |
|---|---|
| B30/B32: `-schemata` places no expression guard that reads a variable when the rest of the expression has a call or receive (`schema.keepsOrder`, reason "guard would change the evaluation order"); regression `Order` in `testdata/schemata` and `internal/schema` | The original code keeps its evaluation order with the switch off (`counter*2 + bump()`), so statuses with and without `-schemata` cannot drift this way; `TestSchemata` now fails if they would |
| B33: schema baseline warning names the cause (first failing test or build) | The user learns why a package lost the speed-up |
| B24/B34: SIGPIPE ignored and EPIPE cancels the run; `GOTMPDIR` inside the workspace, workspace created before discovery | `mutatest … \| head` and SIGINT leave no `mutatest-*` / `go-build*` in `$TMPDIR` |
| B28: summary line after the mutant phase with run time, sum of mutant times and a sleep hint (wall vs. monotonic clock) | Explains wall time far above the sum of `duration_ms` (sleep is not counted) |
| B21/B22/B23/B31: docs (removed `-files`, workspace contract, schemata order) and tests for `-tests` (`-C`, log lines, duplicates, positional vs. `-tests`, workspace) | TODO.md/README/DECISIONS/CLAUDE.md match the code; regressions in `-tests` resolution are caught |

### v0.5 — in progress

| What | How it made the project better |
|---|---|
| v0.5-10: `-tests <dirs\|files>` replaces `-files`: a directory selects every test package below it, a `*_test.go` file its package and Test functions (∩ `-run`); mutatest mutates the main-module code those tests execute (any package) and runs only the selected tests per mutant; positional `*_test.go` = `-tests <file>`; wrong paths fail before discovery; `-files` removed; example module `testdata/split` | One obvious way to say "test my code with these tests"; a test folder needs no package pattern; wrong paths fail in ~0 s instead of after the baseline; calc (22 mutants, 77.3 %) and inventory (18, 62.5 %) results and `-dry-run` lists unchanged; gate PASS — verified 2026-11-29, separate agent; open: B18, B19, B20, B21, B22, B23, B24 |
| B25 (unverified): `remove-call` skips standard-library logging calls (`log`/`log/slog`) by default; new flag `-skip-calls regexp` (full function name or callee text) for project loggers, `''` disables | Logging calls no longer produce always-surviving mutants; project loggers like `ctx.L` can be excluded — not yet verified by a separate agent |
| B26 (unverified): no `*`↔`/` swap with constant ±1; no result mutations (`const-bool`, `const-num`, `return-zero`) in unexported functions whose results every caller discards | Fewer always-equivalent false gaps (6 of 62 survivors in the gobrain run were such cases) — not yet verified by a separate agent |
| B27 (unverified): automatic timeout from the baseline time of the per-test selected tests instead of the whole package; note for slow suites | A hanging mutant in a fast test no longer waits 5× the slowest test of the package (demo: 32 s → 15 s) — not yet verified by a separate agent |
| v0.5-2: `-diff <ref>` mutates only changed lines: new package `internal/gitdiff` (`git diff --unified=0 <ref>` plus untracked non-ignored files as fully changed); mutants outside the changed lines are dropped and counted separately (text line `Outside the diff to <ref>: N`, JSON `summary.diff {ref, outside}`, score `n/a`/`null` when nothing is left); unknown ref / no git work tree fails before the baseline; without `-diff` nothing changes | Practical for CI and pull requests: feedback and score only for the code under review, and the skipped mutants are visible instead of silently hidden; calc (22 mutants, 77.3 %) and inventory (18, 62.5 %) identical with the old and new binary, `-diff HEAD` on a clean tree 0 mutants / 22 resp. 18 outside, `-schemata -diff HEAD~1` works; gate PASS — verified 2026-11-29, separate agent; open: B35, B36, B37, B38, B39, B40 |
| v0.5-3: result cache: each mutant's status is stored under the user cache dir (`internal/cache`, `internal/pipeline/cache.go`), keyed by executable hash, `go env`, go version, flags, a conservative hash of the module tree and the mutant; `-no-cache` and `$MUTATEST_CACHE` (dir or `off`) bypass it; text line `From the result cache: N`, JSON `summary.cached` / `mutants[].cached`; `SKIPPED`/`NOT_COVERED`/cached entries and runs with a file changed during the run are never stored | An unchanged second run reuses every result and runs no mutant (calc 0/22 -> 22/22 hits, 77.3 % both; inventory 0/16 -> 16/16, 62.5 %); `-no-cache` runs all 22; statuses and score equal with and without cache; `-dry-run` identical with HEAD; SIGINT and go.work checked manually; gate PASS. Limits: the key covers the whole module (any Go change re-runs everything), and embedded non-Go subdirectories are not in the key (wrong cached results) - verified 2026-11-29, separate agent; open: B41, B42, B43, B44, B45, B46, B47 |

### `-files` filter (owner request 2026-11-29, outside the roadmap; not reviewed by a separate agent) — REMOVED in v0.5-10
- **Removed:** the flag no longer exists (`-files x.go` fails with "flag
  provided but not defined: -files", checked in `TestParseFlagsTests`). It
  was replaced by `-tests` (v0.5-10, see the table above and DECISIONS.md
  "`-tests` replaces `-files`"). The text below is history only.
- **What:** new flag `-files globs` restricts which files get mutants
  (base-name glob, or module-relative path glob if it contains `/`); tests
  are not restricted. Code: `internal/mutant/mutant.go` (`Options.Files`,
  `MatchFile`, `ValidateFilePatterns`, check in `Generate`),
  `internal/pipeline/pipeline.go` (`Config.Files`), `internal/cli/flags.go`.
  Tests: `TestMatchFile`, `TestGenerateFilesFilter` (filter, excluded
  unparsable file gives no warning, no-match and malformed glob are
  errors), `TestParseFlagsFiles`. Decision in DECISIONS.md.
- **Improved:** `mutatest path/x_test.go` in a large package mutated every
  file the tests touch (real case: 1390 mutants, ~10 h estimated for one
  file under test). With `-files x.go` only that file is mutated, and
  per-test coverage is only recorded for the packages its mutants affect.
- **No-match error explains itself (2026-11-29):** the error names the
  module root and package count and adds hints (`filesHints` in
  `internal/mutant/mutant.go`): a `*_test.go` pattern (test files are never
  mutated; pass the test as a positional argument), an absolute path inside
  the module (suggests the module-relative pattern), an absolute path outside
  it (packages come from the positional arguments, default `./...`). Real
  case: `mutatest -files /abs/x_test.go` run from another repo. Test: hint
  cases in `TestGenerateFilesFilter`.
- **Open:** the baseline still runs all selected tests with coverage of the
  whole module (needed to know what the tests execute). The no-match check
  runs only after discovery and the baseline, so a wrong `-files` costs a
  full baseline run before the error.

### v0.3 — timeouts and test logs

| What | How it made the project better |
|---|---|
| `-timeout d`: fixed per-mutant test timeout, passed to `go test -timeout` | A hanging mutant is stopped after e.g. 2s instead of baseline × 5 (could be 10 minutes). Go reports which test hung, and the mutant is `TIMEOUT`. |
| Automatic timeout per mutant: `-timeout-factor` × pure test time of the affected packages (from the baseline's `-json` `Elapsed`), at least 5s, plus a build allowance for the hard kill | A mutant in a fast package no longer waits as long as the slowest suite of the whole project; build time no longer inflates the limit. |
| Baseline timeout (`-baseline-timeout`, default 10m) with the still-running tests in the error | A hanging test suite fails with a clear explanation instead of looking stuck. |
| Quiet console by default, `-test-output` to show test output | The console shows only mutatest's own messages; even a failing baseline's test output is hidden (with a hint to `-test-output` / `-log-out`) unless `-test-output` is given. |
| `-log-out dir`: one log file per top-level test for the baseline and for every mutant, plus `_package.log` and `_mutant.txt` | Survivors and timeouts can be investigated afterwards without re-running anything; the JSON report links each mutant's `log_dir`. |
| New packages `internal/gotest` (parse `go test -json`) and `internal/testlog` (write per-test logs) | One place for test-output parsing, shared by baseline, runner and logging. |
| E2E test with a real hanging mutant (`i++ → i--` in `SumTo`, `-timeout 2s`) | Proves that timeouts are detected quickly and logs are written. |

Decisions made in v0.3 (details in DECISIONS.md):

- Mutant log directory name: `<file>_<line>_<col>_<mutator>_<id>` —
  readable, and unique thanks to the stable mutant ID.
- `-log-out` reuses a directory only if it contains the `.mutatest-logs`
  marker of a previous run; other non-empty directories are refused, so
  user files are never deleted.
- Subtest output goes into the parent test's file; output of tests with the
  same name in different packages shares a file, separated by
  `# package …` headers.
- `-timeout` and an explicit `-timeout-factor` together are rejected.

Fixed after v0.3:

- **Fully generated packages were type-checked (B29).** A
  package of only `// Code generated … DO NOT EDIT.` files whose code runs
  (e.g. `init()`) is no longer parsed or type-checked: no more type
  warnings for packages that never get mutants.
  **Verified (2026-11-29, separate agent):** symptom reproduced on HEAD
  (owner repro `gobrain/energymanagement_1_test.go`, `-dry-run`: 13
  `type-checking` warnings, 10 in `api/amazonseller/*`, 1386 mutants; all
  10 packages checked to be fully generated, 158 files with header) and
  gone on the new state (3 warnings left, all in handwritten mutated
  packages `brain`, `errs`, `obiscalc`, caused by the go1.26.5/go1.27.4
  toolchain difference; 1386 mutants, list identical to HEAD per `cmp`).
  Breadth `-dry-run -v ./internal/...`: 1492 → 1497, the +5 only in
  `internal/mutant/mutant.go` (new `generatedFiles`), all other files
  identical, no warnings. New test `TestGenerateSkipsGeneratedPackages`:
  4 of 6 cases fail on HEAD. Edge cases (copy outside the repo): build tag
  before header and CRLF header count as generated; marker mid-line is
  handwritten; generated executed + handwritten unexecuted file → package
  skipped without warning; `-uncovered` in a mixed package mutates only
  handwritten files. `loop.sh gate` PASS, repo checksum unchanged.
  Known limits (not bugs of the B29 symptom): (a) in mixed packages a type
  error located in a generated file is now silent, although it may leave
  handwritten files with partial type info (measured: generated file
  imports a missing package, handwritten file uses its alias → `a + b`
  still mutated, no warning; HEAD warned) — deliberate trade-off; (b)
  `//mutatest:ignore-file` and `-files` are not part of the early exit (a
  package of only ignored files is still type-checked), B15-adjacent; (c)
  `/* … */` generated markers are not recognised (`ast.IsGenerated` knows
  only `//`; same as HEAD); (d) an unreadable file is untested (code
  reading only: `os.ReadFile` reports it as before); cost of opening every
  file twice not measured.
- **Mutants no test ran against were `SURVIVED` (B5).** A
  passing run in which no test ran (`-run`/`-skip` select nothing, every
  test calls `t.Skip`) or in which the mutated code only ran in packages
  without a running test (e.g. from `init()`) now gives `NO_TESTS`: left
  out of the score, always listed, with a baseline warning. Repros:
  init-only 8 `SURVIVED` → 8 `NO_TESTS`; per-package lib 12 → 0
  `SURVIVED`; `t.Skip` 8 → 0; calc/inventory unchanged.
  **Verified (2026-11-29, separate agent):** symptom reproduced on HEAD
  and gone on the new state (m2 `-run 'TestA$'`: 12 `SURVIVED` → 0, 17
  `NO_TESTS`; `t.Skip` only: 8 → 8 `NO_TESTS`; TestMain without `m.Run`:
  warning now correct). Real hits are kept (m2b: 12 → 8 `SURVIVED`, exactly
  the branch the test reaches; `KILLED` via panic in `init()` kept). No
  regression: `testdata/calc` 22 (16/5/1, 77.3 %) and `testdata/inventory`
  18 (10/6/0, 62.5 %) identical per mutant, `-dry-run` identical,
  `loop.sh gate` PASS. Subtest filter (`-run 'TestP/none$'`) stays
  `SURVIVED` by documented decision (DECISIONS.md). Not measured: flaky
  second baseline run, runtime on large modules, `go.work`, Windows,
  summary-line parsers, "assert, then `t.Skip`". Limit: see B16.
- **`return-zero` produced mutants that did not compile (B9, ~90 %).**
  Now only reads count (like the compiler), imports (named, renamed, dot)
  are counted per file, and a zero value is only inserted if its names
  are not shadowed at the return. `COMPILE_ERROR` mutants are listed
  without `-v`. Better: `./internal/mutator` 3 → 0 compile errors, every
  mutator test case is type-checked after mutation. Causes 1–2 verified,
  cause 3 unverified; details and the open rest in B9.
- **A file the selected tests never execute could abort the whole run.**
  Reported on a real project (`go 1.27.4`, one package with ~480 files):
  `mutatest: mutant: …/devicehomeconnect.go:453:36: method must have no
  type parameters`, although the selected test never runs that file.
  Cause: (1) the module uses Go 1.27 syntax (type parameters on methods);
  `go test` runs with Go 1.27.4 (`GOTOOLCHAIN=auto`), but mutatest parses
  with the `go/parser` built into its binary (Go 1.26.5), which rejects it;
  (2) `mutant.generatePackage` parses every file of a package before
  coverage is looked at, and a parse error was fatal.
  A test run also showed (3): the export data reader built into mutatest
  (Go 1.26) panics on export data written by the Go 1.27 compiler
  ("export data version 5 is greater than maximum supported version 2").
  Now: a file that cannot be parsed is skipped; a warning is printed only
  if the selected tests execute it (files they never execute are skipped
  silently — corrected after verification, see B15); its partial syntax tree still
  feeds type-checking, and all other files are mutated as before. In
  addition mutatest warns up front when the module's `go` directive is
  newer than the Go version it was built with, including the rebuild
  command (`GOTOOLCHAIN=go1.27.4 go build -o bin/mutatest ./cmd/mutatest`),
  and a panicking import becomes a type-checking warning (mutations that
  need type information are skipped). Checked on the project: with the
  Go 1.26 build the run continues with warnings; built with Go 1.27.4 there
  are no warnings at all.
  **Verification (2026-11-28, separate agent): partly working** — the run
  no longer aborts (checked with a Go 1.27.4 module), but the rebuild hint
  and the toolchain check are wrong/incomplete (B14), and unexecuted
  unparsable files still cause misleading warnings (B15). "Only executed
  code is mutated" / `-uncovered` and `.gitignore`: verified.

- **Only code the selected tests execute is mutated.** Before, every file
  of every main-module package linked into the test binary was parsed,
  type-checked and turned into mutants; the ones in unexecuted code were
  never run but listed as `NOT_COVERED` (on a real project: ~96 000 mutants
  listed, 849 of them executed). Now packages and files without executed
  coverage blocks are skipped before parsing, and only mutants inside
  executed blocks are generated. `-uncovered` restores the old listing.
  Better: faster start, a readable `-dry-run`, no warnings from code the
  tests cannot reach. `testdata/inventory` gained `TestFull` so the
  `//mutatest:ignore` case is still covered end-to-end.
- **Duplicate mutants (B1 of the review).** Different mutators produced
  the same behaviour change and each counted in the score: `negate-cond`
  `!(a == b)` vs `equality` `a != b`; `const-num` and `return-zero` both
  `return 5 → return 0`; `const-bool` and `return-zero` both
  `return true → return false`. Now mutants with an identical mutated file
  are kept once per file (first in report order; ignored if any duplicate
  was ignored), and `negate-cond` skips `==`/`!=` conditions. Better: one
  behaviour counts once — `testdata/inventory` drops from 68.4 % to an
  honest 62.5 % (3 duplicate kills removed). Tests: no two mutants produce
  the same file; negate-cond cases that must not mutate.
- `.gitignore`: build output (`bin/`), `log-out/`, Go test/profile
  artifacts, editor/OS files, local Claude settings, `.env` files.

### v0.2 — more mutators, speed and CI support

| What | How it made the project better |
|---|---|
| 7 new mutators: `const-num`, `negate-cond`, `if-err`, `incdec`, `assign-op`, `return-zero`, `remove-call` (12 total) | Finds many more kinds of test gaps; `if-err` and `return-zero` target the most common Go bug sources (ignored errors, wrong return values). |
| `mutator.Context` + `mutator.Walk` (source, types, package, ancestor stack) | Mutators can render replacements from source and look at parents, which made the new mutators possible while keeping every mutant compilable. |
| "Disable instead of delete" (`if false { … }`, `false && (…)`) | Removing code no longer leaves unused variables/imports, so far fewer wasted `COMPILE_ERROR` runs. |
| `//mutatest:ignore [ids]`, `//mutatest:ignore-file` | Equivalent mutants and intentional code can be excluded, so the score reflects real gaps. Ignored mutants still show up as `SKIPPED`. |
| Worker pool (`-workers`, default half the CPUs) | Mutants run in parallel — several times faster on multi-core machines. `-overlay` makes this safe because nothing is written to the source tree. |
| JSON report (`-json file`, `-json -`) | Results can be processed by CI and other tools. |
| `-threshold P` (exit code 3) | The score becomes a pass/fail gate for CI. |
| Test files and directories as arguments (`mutatest pkg/x_test.go`) | Mutate exactly the code a given test file exercises, from anywhere, also in other modules. |
| E2E module `testdata/inventory` | Locks in the expected outcome of every v0.2 mutator, ignore directives and parallel runs. |

Fixed during v0.2:

- `const-num` skipped literals in the **body** of `case` clauses, not only
  the case values → now only case values are skipped.
- `return-zero` produced mutants that did not compile when the replaced
  value was the last use of a local variable ("declared and not used") →
  such results are skipped; parameters, receivers and named results are
  still mutated.
- Source files are read before workers start, so the worker pool has no
  data race on the file cache.

### v0.1 — MVP

| What | How it made the project better |
|---|---|
| Mutants injected with `go test -overlay` | The source tree is never modified, not even temporarily — safe on Ctrl+C or crashes, and the basis for parallel runs. |
| Discovery via `go list -deps -test -export` | Knows which test binaries link which package and gets export data for exact type-checking without extra dependencies. |
| Baseline run with coverage | Refuses to start on red tests and only mutates code the selected tests execute — no wasted runs on uncovered code. |
| Type-checked mutations, byte-level patches | Mutants compile (e.g. no `-` on strings), and line numbers stay stable in reports. |
| First 5 mutators: `arith`, `relational`, `equality`, `logical`, `const-bool` | Covers the classic operator and boundary bugs. |
| Status classification (`KILLED`, `SURVIVED`, `TIMEOUT`, `COMPILE_ERROR`, `NOT_COVERED`) and mutation score | Clear, comparable result; timeouts kill the whole process group. |
| Text report and `-dry-run` | Readable output; mutants can be inspected before running them. |
| E2E module `testdata/calc` + hash check | Proves the expected survivors and that no file is ever modified. |

Fixed / improved after the first v0.1 cut:

- `cmd/mutatest/main.go` was bloated → split into `internal/cli` (flags,
  output) and `internal/pipeline` (orchestration); `main.go` is a one-liner.
- Long imports → module path shortened to `mutatest`.
- `mutatest ./testdata/calc` failed with "main module does not contain
  package" → arguments are resolved to the module that contains them.
- In a `go.work` workspace all workspace modules could have been mutated →
  only the module containing the working directory is mutated;
  dependencies are never touched.
- Report columns were misaligned → `text/tabwriter`.

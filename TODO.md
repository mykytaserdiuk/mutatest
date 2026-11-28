# TODO — status and roadmap

This file is the single place for **what is done and what comes next**.
Agents: read it before starting work, and update it when you finish
something (move the item to "Done", say what changed and why it makes the
project better). Design details and decisions stay in [IDEA.md](IDEA.md).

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
documentation (TODO.md, README.md, CLAUDE.md, IDEA.md). It **never changes
code, tests or `testdata/`** — not even to "quickly fix" what it found.
Throwaway tests go into a copy outside the repository. Fixing is a separate
task that the owner starts explicitly.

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
  cases (see v0.4 item 9) and fewer mutants on pure tuning constants
  (buffer sizes, capacities).
- **Note (2026-11-28):** an uncommitted partial fix (`//mutatest:ignore`
  on `Max`, `TestRun` expecting `SKIPPED`) was **reverted** on the owner's
  order before it was verified; the patch is kept at
  `.git/reverted-fixes-2026-11-28.patch`. Still open: `i := 1 → i := 0`
  in `SumTo` cannot be marked per line/mutator without also hiding the
  non-equivalent `i := 1 → i := 2`.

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

### B4. Flaky tests and shared resources produce false `KILLED`
- **Problem:** the baseline runs once, sequentially and with coverage; the
  mutants run in parallel, with `-vet=off` and without coverage — under
  different conditions.
- **Consequence:** tests that are flaky or share ports, files or databases
  fail under the worker pool and count as killed mutants.
- **Fix idea:** a control run before the mutants: the unmodified code run
  exactly like a mutant (same flags, same parallelism), ideally twice. If
  it fails or is unstable, stop or warn (and suggest `-workers 1`).

### B5. `SURVIVED` is not checked either
- **Problem:** exit code 0 means `SURVIVED`; mutatest does not check that
  at least one test actually ran (e.g. `-run` matches nothing in an
  affected package).
- **Consequence:** mutants can "survive" tests that never ran.
- **Fix idea:** count `run`/`pass` events per mutant; without any test run
  the status is `ERROR` (or a dedicated `NO_TESTS`), not `SURVIVED`.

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
  plus a breakdown per mutator (relates to v0.4 item 5). Document the
  package-level-initializer gap in the README limitations.

### B7. Kills are not traceable, reports not comparable
- **Problem:** neither text nor JSON report says which test killed a
  mutant or how many tests ran; the JSON has no metadata.
- **Consequence:** a `KILLED` cannot be verified without `-log-out`;
  reports from different runs (Go version, `-run`, flags, commit) cannot be
  compared reliably (blocks v0.4 item 4, `-compare`).
- **Fix idea:** record the first failing test and the number of tests run
  per mutant; add `meta` to the JSON: Go version, mutatest version, flags,
  `-run`/`-skip`, git commit (read-only), start time.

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

### B9. `return-zero` still produces mutants that do not compile
- **Evidence (reproduced):** `mutatest -v -mutators return-zero
  ./internal/mutator` → 58 mutants, 3 `COMPILE_ERROR`:
  `constbool.go:26:9` and `statements.go:23:9` (`return []Mutation{…} →
  return nil`), `mutator.go:109:16` (`return nil, fmt.Errorf(…) →
  return nil, nil`). The text report without `-v` does not show which.
- **Cause (from the code, `dropsLastUse` in
  `internal/mutator/returnzero.go`):**
  1. *Assignments count as uses.* It counts every identifier in
     `types.Info.Uses`, which includes assignment targets. A local that is
     only re-assigned (`to = token.INC`) and read in the `return` looks
     used elsewhere → "declared and not used".
  2. *Imports are not considered.* `fmt.Errorf` as the last use of `fmt`
     in the file → "imported and not used".
- **Consequence:** breaks the rule "mutators only propose mutations that
  compile" and wastes runs.
- **Fix idea:** count only reads (skip LHS of assignments and `x++`), and
  also count uses of imported package names per file (`*types.PkgName`).
  Add `mutator_test.go` cases: last read after re-assignment, last use of
  an import, import used elsewhere (must still mutate); edge cases:
  dot/blank/renamed imports, read only inside a returned closure,
  shadowing, multi-assignment, `pkg.T{}` in a type position. Make
  `COMPILE_ERROR` mutants visible in the text report without `-v`.
- **Note (2026-11-28):** an uncommitted fix along these lines was
  **reverted** on the owner's order before it was verified; patch kept at
  `.git/reverted-fixes-2026-11-28.patch`. The bug is present again.

### B10. Weak spots in mutatest's own tests
- `runner.Run` and `coverage.RunBaseline` have no direct tests (reported
  package coverage: runner 22 %, coverage 42 %); they are only exercised
  through the E2E tests.
- No tests for the error paths of B3–B5 (build timeout, failure without a
  failing test, flakiness).
- The example modules are tiny: missing are a module with several packages
  (the "which packages test this code" logic), `TestMain`, subtests and
  `t.Parallel`.

### B11. Repository and documentation hygiene — FIX NOT WORKING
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
     has 12 mutators, these are planned (TODO v0.4 #8).
  2. §1 score `killed / (killed + survived)` ignores TIMEOUT; code:
     `(killed+timeout)/(killed+timeout+survived)` (`report.go:49-58`).
  3. §7 says coverage uses `golang.org/x/tools/cover`; `go.mod` has no
     dependencies, `internal/coverage/coverage.go` parses the profile.
  4. §6 "Planned (see TODO.md)" names `-files`, `-exclude-mutators`;
     TODO.md v0.4 only has `-diff`.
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
  14. §9 config `.mutatest.yaml` vs TODO v0.4 #7 `.mutatest.json`.
  README: the "Planned" mutators point to the roadmap in IDEA.md, which
  does not list them (they are in TODO.md v0.4 #8).

### B12. Mutant IDs depend on the selected mutators (side effect of B1)
- **Problem:** when duplicates are merged, the alphabetically first
  mutator wins. `return 5 → return 0` is `const-num` with all mutators, but
  `return-zero` with `-mutators return-zero` — a different mutant ID for
  the same change.
- **Consequence:** comparing reports by ID (v0.4 item 4 `-compare`, B7)
  breaks when the mutator selection differs between runs.
- **Fix idea:** derive the ID from the mutated file content (or file +
  range + replacement, without the mutator), so equal changes get equal
  IDs regardless of the selection; at least document the limitation in
  IDEA.md §10 and the README.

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

---

## v0.4 — planned

Ordered by expected value. Each item: what changes, why it is better,
notes for the implementer.

### 1. Per-test coverage: run only the tests that reach a mutant
- **Change:** record coverage per test (one baseline run per test, or
  `-coverprofile` per `-run ^TestX$`), store which tests cover which
  blocks, and run each mutant with `-run` limited to those tests.
- **Better:** the biggest speed-up available. Today every mutant re-runs all
  tests of every affected package; in real projects most of them never touch
  the mutated line.
- **Notes:** the baseline gets slower (N runs), so cache it (see 3). A
  mutant without covering tests is `NOT_COVERED` as today.

### 2. `-diff <ref>`: only mutate changed lines
- **Change:** `git diff --unified=0 <ref>` → changed line ranges per file;
  mutants outside them are skipped (not generated).
- **Better:** makes mutatest practical in CI / pull requests: minutes
  instead of a full run, and feedback focused on the code under review.
- **Notes:** read-only git use only (see the git rules in CLAUDE.md). Count
  skipped mutants separately so the score stays honest.

### 3. Incremental result cache
- **Change:** cache each mutant's status keyed by hash(mutated file content,
  test files of affected packages, go version, flags). Store it under the
  user cache dir; `-no-cache` to bypass.
- **Better:** re-running after a small change only tests mutants whose
  inputs changed — fast local iteration.
- **Notes:** any change in a dependency of the tests must invalidate the
  entry; start conservative (hash all Go files of the module).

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

---

## Done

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

Decisions made in v0.3 (details in IDEA.md §10):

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
  Now: a file that cannot be parsed is skipped with a warning (it says
  whether the selected tests execute it); its partial syntax tree still
  feeds type-checking, and all other files are mutated as before. In
  addition mutatest warns up front when the module's `go` directive is
  newer than the Go version it was built with, including the rebuild
  command (`GOTOOLCHAIN=go1.27.4 go build -o bin/mutatest ./cmd/mutatest`),
  and a panicking import becomes a type-checking warning (mutations that
  need type information are skipped). Checked on the project: with the
  Go 1.26 build the run continues with warnings; built with Go 1.27.4 there
  are no warnings at all.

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

# TODO — status and roadmap

This file is the single place for **what is done and what comes next**.
Agents: read it before starting work, and update it when you finish
something (move the item to "Done", say what changed and why it makes the
project better). Design details and decisions stay in [IDEA.md](IDEA.md).

Current version: **v0.3** (all tests green, including the end-to-end tests
on `testdata/calc` and `testdata/inventory` and a real hanging mutant).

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

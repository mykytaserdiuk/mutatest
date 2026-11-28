# TODO — status and roadmap

This file is the single place for **what is done and what comes next**.
Agents: read it before starting work, and update it when you finish
something (move the item to "Done", say what changed and why it makes the
project better). Design details and decisions stay in [IDEA.md](IDEA.md).

Current version: **v0.2** (all tests green, including both end-to-end
modules).

---

## v0.3 — planned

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
- Add a `.gitignore` with `bin/`; `bin/mutatest` is currently tracked in git
  although CLAUDE.md says build output must not be committed (needs the
  owner's OK, git rules apply).
- Run mutatest on itself (`mutatest ./internal/...`) as an acceptance test
  and fix what it finds.
- Timeouts under parallel load: the baseline is measured with one process;
  consider scaling the timeout with `-workers`.
- Windows: untested; test binaries are not killed on timeout there.
- Equivalent mutants: consider heuristics that skip obvious ones
  (e.g. `a > b` vs `a >= b` when both branches return the same value).

---

## Done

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

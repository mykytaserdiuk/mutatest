# mutatest — Mutation testing for Go built on `go test -overlay`

> Status: implemented (v0.3, see [TODO.md](TODO.md) for what is done and
> what is open). This document is the design reference for all agents and
> developers working on the project; the current flags are in the README.
> Sections 1–8 started as the concept; where the implementation differs,
> §10 "Decisions" is authoritative.

## 1. Goal

`mutatest` is a CLI tool that measures the **quality of Go tests** by
deliberately changing ("mutating") the code under test and checking whether
the tests notice.

- The user specifies **which tests** to run (packages + `-run` filter).
- The tool determines **which production code is executed by exactly those
  tests**.
- For every executed location it generates **mutants**: copies of the source
  file with exactly one small change (operator swapped, constant changed, …).
- Each mutant is injected via **`go test -overlay=<json>`** — the original
  files in the repository are **never touched**.
- Expectation: the tests turn **red** (mutant "killed"). If they stay
  **green**, the mutant "survived" → a gap in the tests.

The result is a report with a **mutation score** =
`(killed + timeout) / (killed + timeout + survived)` and a list of surviving
mutants (`file:line:col`, mutator, `before → after`; no full diff).
Compile errors are listed too.

## 2. Why `-overlay`? (unique selling point)

Existing tools (go-mutesting, gremlins, ooze, …) usually write mutations
directly into the source tree or copy the whole module. Downsides: a broken
working tree on abort, no real parallelism, slow copies.

Since Go 1.16, `go build`/`go test` support the `-overlay=file.json` flag:

```json
{
  "Replace": {
    "/abs/path/to/pkg/calc.go": "/tmp/mutatest/m-0042/calc.go"
  }
}
```

The Go toolchain then reads the replacement file instead of the original.
Benefits:

| Property | Benefit |
|---|---|
| Source tree stays untouched | Safe on Ctrl+C, crash, timeout; no `git checkout` needed |
| One overlay per mutant | Any number of mutants **in parallel** in separate processes |
| Build cache uses content hashes | Unchanged packages are not recompiled → fast |
| Only one file copied per mutant | No copying of the whole module |

Known limitations of `-overlay` (must be documented/handled):
- `go.mod`/`go.sum` cannot be overlaid in a meaningful way (we don't need that).
- cgo and `//go:embed` are only partially supported by `-overlay`.
  Implemented: packages with cgo files are skipped as a whole
  (`mutant.generatePackage`). `//go:embed` is **not handled**: files with
  embed directives are mutated like any other file (the embedded targets
  are never overlaid).
- Paths in the overlay must be **absolute**.

## 3. Flow (pipeline)

```
 Input: packages + -run regex + flags
        │
        ▼
 (1) Discovery      go list -e -json -deps -test -export <pkgs>
        │           → packages, files (GoFiles), import path ↔ absolute path
        ▼
 (2) Baseline       go test -json -count=1 -timeout=<d> -covermode=set -coverpkg=<module>/...
        │             -coverprofile=<tmp> [-tags] [-run] [-skip] <pkgs>
        │           → tests must be GREEN (otherwise abort)
        │           → measure duration (for timeouts)
        │           → coverprofile = which blocks/lines were executed
        ▼
 (3) Mutant         For every executed non-test file: go/parser + go/types,
     generation     walk the AST, only nodes inside covered blocks,
        │           apply mutators → list of mutants (file, position, old→new)
        ▼
 (4) Execution      per mutant (parallel, N workers):
        │             - write mutated file to $TMPDIR/mutatest-XXXX/<id>/<base name>
        │             - write overlay.json next to it
        │             - go test -json -count=1 -failfast -vet=off -timeout=<d>
        │               -overlay=overlay.json [-tags] [-run] [-skip] <affected pkgs>
        │             - timeout = -timeout, or factor × test time of the affected pkgs (min 5s)
        ▼
 (5) Evaluation     exit code / output → status
        ▼
 (6) Report         text (console), JSON (machines/CI); per mutant before → after
                    (a full diff per survivor is not implemented, see the HTML report idea)
```

### 3.1 Which files are executed?

Combine two sources:
1. **`go list -deps -test -json`** returns all files that go into the test
   build, plus the mapping import path → directory (needed because the
   coverprofile contains paths like `example.com/mod/pkg/calc.go`).
2. **Coverprofile** (`-coverpkg` on the own module) returns the blocks that
   were **actually executed** (`count > 0`). Mutating only there saves a lot of
   time: mutants in unexecuted code are guaranteed to survive and are just
   noise. By default they are not generated at all; packages and files
   without executed code are not even parsed (`-uncovered` lists them as
   `NOT_COVERED`, never run).

Excluded: `_test.go`, generated files (`// Code generated … DO NOT EDIT.`),
files outside the main module (dependencies, `vendor/`, stdlib), packages
with cgo files, files with `//mutatest:ignore-file`. Lines with
`//mutatest:ignore` still get mutants, but they are reported as `SKIPPED`
and never run (`internal/mutant/ignore.go`).

### 3.2 Which tests/packages run per mutant?

Only test packages that (transitively) import the package of the mutated file
(from the `go list -deps -test` graph). With per-test coverage (`-per-test`,
default on, v0.4) only the top-level tests whose own coverage contains the
mutant run, and only in the packages that have such a test; see
"Per-test coverage" in §10.

## 4. Mutators (mutation operators)

Each mutator has a stable ID (for config/filters/report).

| ID | Example | Note |
|---|---|---|
| `arith` | `+`↔`-`, `*`↔`/`, `%`→`*` | `+` on `string` must not become `-` (type check) |
| `relational` | `<`↔`<=`, `>`↔`>=` | boundary errors (off-by-one) |
| `equality` | `==`↔`!=` | |
| `logical` | `&&`↔`\|\|` | |
| `negate-cond` | `if c` → `if !(c)` | not for `==`/`!=` conditions (same as `equality`) |
| `incdec` | `i++`↔`i--` | |
| `assign-op` | `+=`↔`-=`, `*=`↔`/=` | |
| `const-num` | `0`→`1`, `n`→`n+1`, `n`→`0` | |
| `const-bool` | `true`↔`false` | not as operand of `==`/`!=` (same as `equality`) |
| `return-zero` | `return x, err` → `return <zero>, err` | zero value via `go/types` |
| `remove-call` | disable a call statement: `f()` → `if false { f() }` | not `panic(…)` |
| `if-err` | disable `if err != nil { … }` (no `else`): `false && (err != nil)` | often important in Go |

These are exactly the 12 mutators of `mutator.All()`. Planned, not
implemented (TODO.md v0.4 #8): `unary` (`!x`→`x`, `-x`→`x`), `bitwise`
(`&`↔`|`, `<<`↔`>>`), `const-string` (`"abc"`→`""`), `branch`
(`break`↔`continue`).

Rules:
- **One mutant = exactly one change.**
- Mutations are applied **at byte level using token offsets** (from
  `token.FileSet`), not by re-printing the whole AST → formatting, comments and
  line numbers stay stable (important for the report and error output).
- Only the **original** package is type-checked; mutators use that type
  information to propose only mutations that compile (e.g. no `-` on
  strings). The mutated file is not type-checked again before running; if a
  non-compiling mutant slips through → status `COMPILE_ERROR` (not counted
  in the score).
- Unused variables/imports: code is **disabled instead of deleted**
  (`if false { … }`, `false && (…)`, see §10), so everything it uses stays
  referenced; `return-zero` skips a result that contains the last read of
  a local variable or the last use of an import of the file, and a zero
  value whose names (`T`, `new`, `nil`, `false`) are shadowed at the return.

## 5. Result status

| Status | Meaning | Score |
|---|---|---|
| `KILLED` | tests red (test failure or panic) | counts as killed |
| `TIMEOUT` | test exceeded the timeout (e.g. infinite loop) | counts as killed |
| `SURVIVED` | tests green → **test gap** | counts as survived |
| `COMPILE_ERROR` | mutant does not build | ignored |
| `NOT_COVERED` | code not executed by the selected tests (only generated with `-uncovered`) | ignored (reported separately) |
| `SKIPPED` | marked with `//mutatest:ignore`, or no test package links the code | ignored |
| `NO_TESTS` | `go test` exited 0 but no test ran (no leaf test ended in pass/fail; skipped tests do not count), or the mutated code only ran in test binaries without a running test | ignored (always listed) |

Distinguishing test failures from compile errors: use `go test -json`
(build errors show up as `[build failed]` / `setup failed` or as
`build-output`/`build-fail` events; test failures as `Action: fail` of a test).

## 6. CLI

Implemented flags (source of truth: `internal/cli/flags.go`; flags must
come before the arguments):

```
mutatest [flags] [packages | directories | *_test.go files]
mutatest [flags] -tests dirs | *_test.go files

  ./pkg/...           package pattern, like go test
  path/to/dir         the package in that directory (in whatever module it lives)
  path/to/x_test.go   same as -tests path/to/x_test.go: that package, running only
                      the Test functions of this file (combined with -run: only
                      the matching ones); cannot be mixed with dirs/patterns

  -C dir              directory to resolve arguments against (default .)
  -run regex          like go test -run: which tests to run
  -skip regex         like go test -skip
  -tags list          build tags, passed through to go list/go test
  -mutators list      only these mutators (e.g. arith,relational)
  -tests list         pick tests instead of packages (exclusive with arguments):
                      a directory = every test package below it (dir/...),
                      a *_test.go file = its Test functions; files and
                      directories cannot be mixed; checked before the baseline
  -workers N          parallel mutants (default: GOMAXPROCS/2)
  -timeout-factor F   automatic per-mutant timeout = F × test time of the
                      affected packages (default 5, minimum 5s)
  -timeout d          fixed per-mutant test timeout (replaces -timeout-factor)
  -baseline-timeout d timeout of the baseline run (default 10m)
  -uncovered          also list mutants in unexecuted code (NOT_COVERED, never run)
  -per-test           run each mutant only with the tests that execute it (default true)
  -test-output        print a failing baseline's test output (hidden by default)
  -log-out dir        write every test log to dir, one file per test
  -json file          write a JSON report ("-": JSON to stdout)
  -threshold P        exit code 3 if mutation score < P %
  -dry-run            only list mutants, run nothing
  -keep               keep temporary mutant files (debugging)
  -v                  verbose output
```

Planned, not implemented: `-diff ref` (only lines changed relative to a
git ref, CI mode; TODO.md v0.4 #2). Further idea, not scheduled in
TODO.md: `-exclude-mutators list`.

Example:

```bash
mutatest -run 'TestCalc' ./internal/calc/...
```

Output (shape; without `-v` only `SURVIVED` and `COMPILE_ERROR` mutants are
listed, with `-v` all of them):

```
SURVIVED  internal/calc/calc.go:42:9   relational  a < b  →  a <= b
SURVIVED  internal/calc/calc.go:51:7   logical     a && b  →  a || b

Mutants: 57  killed: 49  survived: 2  timeout: 1  compile error: 1  not covered: 0  skipped: 4  no tests: 0
Mutation score: 96.2 %
```

## 7. Architecture (Go packages)

```
cmd/mutatest/         main only: calls cli.Main
internal/cli/         flag parsing, signal handling, output
internal/pipeline/    orchestration: discover → baseline → generate → run (List / Run)
internal/discover/    run go list -json, build package/file graph, pick the main module
internal/coverage/    baseline run, per-test coverage (test binaries), parse coverprofile (own parser)
internal/mutator/     Mutator interface + one file per mutator family
internal/mutant/      generate mutants (AST + types), apply byte patch, IDs
internal/overlay/     temp directory, write mutated file + overlay.json, cleanup
internal/runner/      worker pool, run go test, timeout, determine status
internal/report/      text and JSON report, score, threshold
internal/gotest/      parse `go test -json` output (text, package times, timeout panics)
internal/testlog/     write per-test log files for -log-out
testdata/             example modules for end-to-end tests
```

Core types (as implemented; source of truth is the code):

```go
// internal/mutator
type Mutator interface {
    ID() string
    // Mutations returns the mutations proposed for node n. c carries the
    // source, type information, package and ancestor stack.
    Mutations(n ast.Node, c *Context) []Mutation
}

type Mutation struct {
    Start, End  token.Pos // range to replace
    Replacement string
    Context     ast.Node  // node shown as before/after in reports (optional)
}

// internal/mutant
type Mutant struct {
    ID          string // stable: hash(rel file, offset, end, mutator, replacement)
    File        string // absolute path
    RelFile     string // relative to the module root
    Pkg         string // import path
    Mutator     string
    Line, Col   int
    Offset, End int    // byte range replaced in the original file
    Original    string
    Replacement string
    Before      string // shortened context, e.g. "a < b"
    After       string // e.g. "a <= b"
    Covered     bool   // executed by the selected tests
    Ignored     bool   // //mutatest:ignore
}

// internal/report (one result per mutant; test output only via -log-out)
type Entry struct {
    Mutant   mutant.Mutant
    Status   runner.Status
    Duration time.Duration
    LogDir   string
}
```

## 8. Important details & pitfalls

- **Baseline must be green.** If the tests already fail without mutation →
  abort with a clear message.
- **`-count=1`** on every run so no cached test result is used (the overlay
  changes the hash anyway, but being explicit is safer).
- **Timeouts:** mutations easily create infinite loops. Kill the whole process
  group (`Setpgid` + kill the group), otherwise test binaries keep hanging.
- **Parallelism:** the build cache (`GOCACHE`) is safe for concurrent use. Each
  worker has its own temp directory. Test binaries that use fixed ports/files
  can collide → document `-workers 1` as a workaround.
- **Equivalent mutants** (mutation does not change behavior) are unavoidable
  → ignore comment `//mutatest:ignore` or `//mutatest:ignore relational` per line.
- **Global constants/`init()`** affect all tests → long runtimes; do not mutate
  constants in `const` blocks initially (untyped constants can also cause type
  errors, e.g. array lengths).
- **Build tags / GOOS:** pass the same `-tags` to `go list` and `go test`.
- **Workspaces (`go.work`) and multiple modules:** main module only at first.
- **Cleanup:** always remove the temp directory (also on signals), except with `-keep`.
- **Determinism:** stable mutant order and IDs (sorted by file, offset,
  mutator) so reports are comparable.

## 9. Roadmap

**MVP (v0.1)**
1. Discovery via `go list`, baseline with coverprofile.
2. Mutators: `arith`, `relational`, `equality`, `logical`, `const-bool`.
3. Sequential runner with `-overlay`, timeout, status detection.
4. Text report + mutation score.
5. End-to-end test with an example module in `testdata/`.

**v0.2 — done**
- Worker pool (parallelism), JSON report, `-threshold`, `-dry-run`.
- More mutators (`const-num`, `incdec`, `assign-op`, `negate-cond`,
  `return-zero`, `remove-call`, `if-err`).
- `//mutatest:ignore`.
- Positional `*_test.go` files and directories (including other modules).

**v0.3 — done**
- `-timeout`, per-package automatic timeout, baseline timeout.
- No test output on the console by default (`-test-output` turns it on)
  and `-log-out <dir>` (all test logs as files, one per test). Details in [TODO.md](TODO.md).

**v0.4+**
- `-diff <ref>`: only changed lines (CI/PR mode).
- Per-test coverage → run only the relevant tests per mutant (implemented,
  `-per-test`, see §10).
- Incremental mode: cache results (hash of file + tests).
- HTML report, config file (preferably `.mutatest.json`, TODO.md v0.4 #7).
- Remaining mutators: `unary`, `bitwise`, `const-string`, `branch`
  (TODO.md v0.4 #8).

## 10. Decisions (implementation log)

- **Type-checking via export data (v0.1):** discovery runs
  `go list -e -json -deps -test -export`. The `Export` files are fed to
  `importer.ForCompiler(fset, "gc", lookup)`, so no `golang.org/x/tools`
  dependency is needed and type information is exact for the selected build
  tags. Type errors are tolerated: mutators needing type info skip such nodes.
- **Affected tests:** for each test variant (`ForTest != ""`) the `Deps` are
  collected; a mutant in package P runs the tests of every package whose
  test binary links P.
- **Constant expressions are never mutated** by the binary-operator
  mutators (avoids overflow, division by zero, invalid array lengths).
  `arith` also skips `x * 0` → `x / 0`.
- **Mutant runs use `-vet=off`** so vet findings caused by a mutation are not
  confused with test failures; the baseline keeps vet enabled.
- **Classification:** a failing test → `KILLED`; only build failures
  (`build-fail` events, `[build failed]`, `[setup failed]`) → `COMPILE_ERROR`;
  a package failure without a failing test (panic in `init`, `TestMain`) →
  `KILLED`.
- **Coverage key:** coverprofile entries are matched as
  `<import path>/<file name>`; a mutant is covered if its first byte lies in
  an executed block.
- **Mutator context (v0.2):** mutators get a `mutator.Context` with source,
  type info, the `*types.Package` and the ancestor stack (`mutator.Walk`),
  so they can render replacements from source text and check parents
  (e.g. `const-num` skips const decls, array lengths, case values).
- **Disable instead of delete (v0.2):** `remove-call` wraps the statement in
  `if false { … }`, `if-err` rewrites the condition to `false && (err != nil)`.
  Deleting code would leave variables/imports unused and fail to compile.
- **`return-zero` skips** results that are already zero, that hold the last
  read of a local variable (receivers, parameters and named results
  excepted) or the last use of an import of the file (named, renamed or dot
  import), and zero values that would need another package's type name.
  Counting follows the compiler: plain assignment targets (`x = …`, names
  redeclared by `:=`, `for k = range`) are not reads, `x++`/`x += 1` and
  `x.f = …` are; the per-clause variables of a type switch count as one;
  variables declared inside the removed expression (a function literal) are
  ignored (B9).
  Every identifier in the inserted zero value text (the type name of `T{}`,
  `new` and the type parameter of `*new(T)`, `nil`, `false`) must resolve,
  from the innermost scope at the result (`Scope.LookupParent`), to the
  intended object (TypeName, type parameter, universe object); otherwise
  the mutant is skipped, e.g. `token := lex(s); return token` with result
  type `token` (B9, round 2).
- **Ignore directives (v0.2):** `//mutatest:ignore [ids]` (same line, or the
  next line when standing alone), `//mutatest:ignore-file`. Ignored mutants
  are generated but reported as `SKIPPED`, so `-dry-run` still shows them.
- **Worker pool (v0.2):** sources are read before workers start; `OnResult`
  is serialized; the first runner error cancels the rest. Results are
  returned in mutant order regardless of completion order.
- **Exit codes:** 0 ok, 1 error, 2 usage, 3 below `-threshold`.
- **Timeouts (v0.3):** two limits per mutant: `Test` is passed to
  `go test -timeout` (Go panics and names the hanging test → `TIMEOUT`),
  `Kill` = `Test` + build allowance is the hard process-group kill.
  Automatic `Test` = factor × sum of the affected packages' baseline test
  time (`Elapsed` of the package pass event), at least 5s. Build allowance =
  baseline wall time − slowest package, at least 10s.
- **Test output (v0.3):** all `go test` runs use `-json`; parsing lives in
  `internal/gotest`. Baseline failures are a `*coverage.BaselineError`
  carrying the events; the CLI prints them only with `-test-output` (opt-in: the console stays
  quiet by default; an earlier draft had an opt-out `-silence`).
- **Test logs (v0.3):** `internal/testlog` writes one file per top-level
  test (`<Test>.log`) plus `_package.log`; mutant directories are named
  `<file>_<line>_<col>_<mutator>_<id>` and contain `_mutant.txt`. A log
  directory is reused only if it holds the `.mutatest-logs` marker.
- **No duplicate mutants (after v0.3, B1):** per file, mutants whose
  mutated file content is identical (SHA-256 of the result) are kept once:
  the first in report order (file, offset, mutator, replacement) wins; the
  kept one is ignored if any duplicate was ignored (same behaviour).
  `negate-cond` skips `==`/`!=` conditions (also `!(a == b)`, `!!(a != b)`),
  because negating them behaves like `equality` but is a different file;
  `const-bool` skips operands of `==`/`!=` (`x == true → x == false` ≡
  `x != true`). Mutations inside a **constant** return result additionally
  get a semantic key: the constant value of the mutated result, computed
  with `types.Eval` (`return 0` vs `return -0`, `int64(0)`, `(0)`,
  `0 * time.Second` are one behaviour). Non-constant results are compared
  by bytes only.
- **Unparsable files (after v0.3):** mutatest analyses source with the
  `go/parser`/`go/types` of its own build, which can be older than the
  module's Go version. A file it cannot parse is never mutated and never
  aborts the run (warning only; its partial AST is still used for
  type-checking). If the module's `go` directive is newer than
  `runtime.Version()`, a warning with the rebuild command is printed.
  Import panics of the gc export data reader (newer export data format)
  are recovered and reported as type-checking errors.
- **Only executed code is mutated (after v0.3):** a mutant is generated
  only where a coverage block of the baseline has `count > 0`. Packages and
  files without executed code are skipped before parsing and type-checking
  (faster, no warnings for code the tests cannot reach). `-uncovered`
  restores the old behaviour (list them as `NOT_COVERED`, never run).
  Ignored mutants in unexecuted code disappear too.
- **`NO_TESTS` instead of `SURVIVED` (after v0.3, B5):** exit code 0 alone
  does not prove that a test saw the mutant: with a `-run`/`-skip` that
  selects nothing, `go test` passes ("no tests to run"), yet code run from
  `init()` is covered in the baseline, so its mutants are run. A passing
  mutant run in which no test ran (`gotest.TestsRan`) gets the dedicated
  status `NO_TESTS`, not `ERROR` or `SKIPPED`: it is neither a mutatest
  failure nor a deliberate exclusion but a hint at the test selection.
  Like `NOT_COVERED` it is left out of the score (it says nothing about
  the tests) and, like `SURVIVED`, it is listed without `-v` so it is not
  missed. The baseline is not made to fail when it runs no test (that
  would turn a so far valid run of a package without tests into an
  error); it prints a warning instead.
  - *What counts as a test that ran (round 2):* a test, example or fuzz
    seed without subtest events (a leaf) that ended in `pass` or `fail`.
    A test that ends in `skip` (typical: integration tests behind an env
    variable) tested nothing. A parent test counts through its subtests;
    if every subtest skips, it does not count. **Decision — subtest filter
    without a match** (`-run 'TestP/none$'`): the parent then has no
    subtest events and counts as a leaf, i.e. a passing mutant is
    `SURVIVED`. Reason: the parent's body did run (setup, assertions
    before `t.Run`) and could have failed; go test itself reports it as a
    passed test; telling an assertion-free parent from one with checks is
    not possible from the events, and calling it `NO_TESTS` would hide
    real gaps in such bodies.
  - *Per test binary (round 2):* a mutated package is linked into several
    test binaries; one running test in any of them does not prove that
    the mutated code ran where a test was running (e.g. it only runs from
    `init()` of a package whose tests `-run` filters out). If the baseline
    has test binaries with and without a running test, mutatest runs the
    baseline a second time with coverage, restricted to the packages whose
    tests ran (`pipeline.testedCoverage`, cost: their test time once more,
    only in this mixed case). A mutant covered by the first but not by
    this profile (`Mutant.Tested == false`) is `NO_TESTS` instead of
    `SURVIVED`; it is still run, so a failing run (e.g. a panic in that
    `init()`) stays `KILLED`. mutatest warns which packages ran no test.
  - The baseline warning when no test ran at all does not promise
    `NO_TESTS`: if no coverage is written (`TestMain` exits without
    `m.Run`), the mutants are `NOT_COVERED`.
- **Per-test coverage (v0.4, TODO.md v0.4 #1):** before the mutants run,
  every test package that a runnable mutant affects (and that ran a test in
  the baseline) is built once with `go test -c -covermode=set
  -coverpkg=<module>/...`; `<bin> -test.list` names its top-level tests,
  examples and fuzz targets (benchmarks dropped), and each runs alone via
  `go tool test2json` (path resolved once with `go tool -n`, output parsed
  by `internal/gotest`) with `-test.count=1 -test.timeout=<baseline
  timeout> -test.coverprofile`, in the package directory, in parallel with
  `-workers`, in its own process group (`runner.SetProcessGroup`).
  `coverage.PerTest.Select` then picks, per mutant, the tests whose profile
  covers the mutant's position.
  - *Selection through `-skip`, not `-run` (decision):* the user's `-run`
    and `-skip` stay unchanged; every listed test that is not selected is
    appended to `-skip` as a top-level alternative `userSkip|^(A|B)$`.
    Rewriting `-run` would require intersecting two regexps per level
    (`TestA/sub`, top-level `|` alternation); go test's matcher already
    treats a top-level `|` as an alternation of whole patterns, so the
    `-skip` extension keeps any user pattern intact. The same rule selects
    the single test of a per-test run. With a `-run` without `/`, the list
    is narrowed with `-test.list <run>` (same top-level semantics).
  - *Fallback to all tests (decision):* a package whose test binary does
    not build, cannot list, or has a test that fails or hangs alone (order
    dependence) gets no per-test data (warning); a mutant affecting it runs
    all tests of all its packages as before. The same holds when no single
    test covers a covered mutant (e.g. code run only from `init` of a binary
    whose tests are all filtered out) — this keeps `NO_TESTS`/`KILLED`
    by an `init` panic exactly as without the selection.
  - *Package set:* affected packages with a covering test are run;
    packages in which no test ran are kept (their `init` can still fail
    the run); packages whose tests all miss the mutant are dropped. A test
    name selected in one package also runs in another package with a test
    of the same name (harmless over-selection).
  - *Default on, opt-out `-per-test=false` (decision):* the item is the main
    speed-up; the baseline cost is one `go test -c` per package plus one
    process per test, but no relink per test. Not run for `-dry-run`
    (`List`). No caching yet (TODO.md v0.4 #3). The automatic timeout still
    uses the whole package's baseline test time (conservative). Known
    limit: a test that passes alone but fails when combined with another
    selected test (shared state) can make the mutant run fail; it is then
    `KILLED`, as a flaky suite would be today.
- **Process groups (Unix):** `go test` runs with `Setpgid`; on timeout the
  whole group is killed. Other OSes only kill the `go` process.
- **`-tests` replaces `-files` (owner request 2026-11-29, TODO v0.4 #10):**
  the owner's model is "which tests?", not "which code?". `-files globs`
  (restrict mutation to matching files) was removed without a deprecation
  period (unreleased, added the same day); its reason — a `*_test.go` in a
  big package mutated every file its tests touch — is not solved by file
  globs in the new model: the user picks narrower tests instead.
  `-tests` takes comma-separated paths (`cli.resolveTests`): a directory
  selects every test package below it (`./rel/...`, recursive so that a
  folder holding all tests works); a `*_test.go` file selects its package
  and only its Test functions (same as the positional form). What gets
  mutated needs no new code: `discover.Load` lists the selected test
  packages with `-deps`, so every main-module package their test binaries
  link is in `Result.Packages`, and the baseline already covers the whole
  module (`-coverpkg=<module>/...`); `mutant.Generate` mutates executed code
  of any of them, and `Result.Affected` runs only the selected test
  packages that link the mutated package (verified with
  `testdata/split`, whose tests live in `tests/...` and call `calc`).
  Decisions: (1) `-tests` and positional arguments are exclusive (usage
  error, exit 2) — mixing would make it unclear whether a directory means
  one package or a tree. (2) Files and directories cannot be mixed (exit 1):
  the `-run` built from a file's Test functions would also filter the
  directory's tests. (3) All path checks run before `go list`: missing
  path, non-`*_test.go` file, file without Test functions, directory
  without a `*_test.go` below it (`cli.hasTestFiles` skips what `./...`
  skips: `testdata`, `vendor`, `.`/`_` names, nested modules), no `go.mod`,
  paths in different modules; they exit 1 like the positional path errors.
  (4) Paths are relative to `-C`. (5) A directory only needs *some* test
  file below it; test packages whose tests are all filtered out by `-run`
  are handled as before (NO_TESTS warning). (6) Positional arguments keep
  their old meaning (a directory is one package), so existing commands do
  not change — except for `*_test.go` files, see the next entry.
- **Positional `*_test.go` = `-tests <file>` (owner decision 2026-11-29,
  replaces the note "without -tests the positional arguments keep working
  as before" for files only):** `cli.resolveTargets` hands every
  `*_test.go` argument to the same code as `-tests` (`resolveTestPaths`):
  its package runs only the Test functions it declares (intersected with
  `-run`), the main-module code these tests execute is mutated in any
  package, and the early checks apply (a missing `x_test.go` is now an
  error before `go list` instead of a package pattern that fails later).
  Positional directories and package patterns are unchanged ("mutate this
  package"); they do not become test selections. Mixing (decided here,
  consistent with `-tests`): `*_test.go` files cannot be combined with
  directories or package patterns in the positional arguments (exit 1) —
  the `-run` built from the files' Test functions would silently filter
  the other packages' tests; before, such a mix was accepted. Error
  messages name the argument without the `-tests` prefix.

## 11. Success criteria

- Original files are never modified under any circumstances (with a test for it!).
- On a small example package with deliberately weak tests, the tool finds the
  expected surviving mutants.
- With parallelism, runtime scales roughly linearly with the number of cores.

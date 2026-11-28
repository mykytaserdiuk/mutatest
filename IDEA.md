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

The result is a report with a **mutation score** = `killed / (killed + survived)`
and a list of surviving mutants (file, line, diff).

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
- cgo files and `//go:embed` targets are only partially supported → do **not
  mutate** such files for now.
- Paths in the overlay must be **absolute**.

## 3. Flow (pipeline)

```
 Input: packages + -run regex + flags
        │
        ▼
 (1) Discovery      go list -deps -test -json <pkgs>
        │           → packages, files (GoFiles), import path ↔ absolute path
        ▼
 (2) Baseline       go test -run <re> -count=1 -coverpkg=<module>/... -coverprofile=c.out <pkgs>
        │           → tests must be GREEN (otherwise abort)
        │           → measure duration (for timeouts)
        │           → coverprofile = which blocks/lines were executed
        ▼
 (3) Mutant         For every executed non-test file: go/parser + go/types,
     generation     walk the AST, only nodes inside covered blocks,
        │           apply mutators → list of mutants (file, position, old→new)
        ▼
 (4) Execution      per mutant (parallel, N workers):
        │             - write mutated file to $TMP/mutatest/<id>/file.go
        │             - write overlay.json
        │             - go test -overlay=overlay.json -run <re> -count=1 -failfast <affected pkgs>
        │             - timeout = -timeout, or factor × test time of the affected pkgs (min 5s)
        ▼
 (5) Evaluation     exit code / output → status
        ▼
 (6) Report         text (console), JSON (machines/CI), optional diff per survivor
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
files outside the main module (dependencies, `vendor/`, stdlib), cgo files,
files with a `//mutatest:ignore` directive.

### 3.2 Which tests/packages run per mutant?

Only test packages that (transitively) import the package of the mutated file
(from the `go list -deps -test` graph). Finer-grained (later): only tests that
hit the mutated line according to per-test coverage.

## 4. Mutators (mutation operators)

Each mutator has a stable ID (for config/filters/report).

| ID | Example | Note |
|---|---|---|
| `arith` | `+`↔`-`, `*`↔`/`, `%`→`*` | `+` on `string` must not become `-` (type check) |
| `relational` | `<`↔`<=`, `>`↔`>=` | boundary errors (off-by-one) |
| `equality` | `==`↔`!=` | |
| `logical` | `&&`↔`\|\|` | |
| `negate-cond` | `if c` → `if !(c)` | not for `==`/`!=` conditions (same as `equality`) |
| `unary` | `!x`→`x`, `-x`→`x` | |
| `incdec` | `i++`↔`i--` | |
| `assign-op` | `+=`↔`-=`, `*=`↔`/=` | |
| `bitwise` | `&`↔`\|`, `<<`↔`>>`, `^` | |
| `const-num` | `0`→`1`, `n`→`n+1`, `n`→`0` | |
| `const-bool` | `true`↔`false` | |
| `const-string` | `"abc"`→`""` | |
| `return-zero` | `return x, err` → `return <zero>, err` | zero value via `go/types` |
| `remove-call` | remove `doSomething()` (statement) | only expression statements whose result is unused |
| `branch` | `break`↔`continue` | |
| `if-err` | remove `if err != nil { return … }` | often important in Go |

Rules:
- **One mutant = exactly one change.**
- Mutations are applied **at byte level using token offsets** (from
  `token.FileSet`), not by re-printing the whole AST → formatting, comments and
  line numbers stay stable (important for the report and error output).
- Before running, check with `go/types` that the mutation type-checks. Avoid
  generating non-compiling mutants in the first place; if one slips through →
  status `COMPILE_ERROR` (not counted in the score).
- Unused variables/imports after `remove-call` etc. → avoid compile errors
  (e.g. insert `_ = x`) or skip the mutator.

## 5. Result status

| Status | Meaning | Score |
|---|---|---|
| `KILLED` | tests red (test failure or panic) | counts as killed |
| `TIMEOUT` | test exceeded the timeout (e.g. infinite loop) | counts as killed |
| `SURVIVED` | tests green → **test gap** | counts as survived |
| `COMPILE_ERROR` | mutant does not build | ignored |
| `NOT_COVERED` | code not executed by the selected tests (only generated with `-uncovered`) | ignored (reported separately) |
| `SKIPPED` | excluded via filter/ignore | ignored |

Distinguishing test failures from compile errors: use `go test -json`
(build errors show up as `[build failed]` / `setup failed` or as
`build-output`/`build-fail` events; test failures as `Action: fail` of a test).

## 6. CLI

Implemented flags (source of truth: `internal/cli/flags.go`; flags must
come before the arguments):

```
mutatest [flags] [packages | directories | *_test.go files]

  ./pkg/...           package pattern, like go test
  path/to/dir         the package in that directory (in whatever module it lives)
  path/to/x_test.go   that package, running only the Test functions of this file
                      (combined with -run: only the matching ones)

  -C dir              directory to resolve arguments against (default .)
  -run regex          like go test -run: which tests to run
  -skip regex         like go test -skip
  -tags list          build tags, passed through to go list/go test
  -mutators list      only these mutators (e.g. arith,relational)
  -workers N          parallel mutants (default: GOMAXPROCS/2)
  -timeout-factor F   automatic per-mutant timeout = F × test time of the
                      affected packages (default 5, minimum 5s)
  -timeout d          fixed per-mutant test timeout (replaces -timeout-factor)
  -baseline-timeout d timeout of the baseline run (default 10m)
  -uncovered          also list mutants in unexecuted code (NOT_COVERED, never run)
  -test-output        print a failing baseline's test output (hidden by default)
  -log-out dir        write every test log to dir, one file per test
  -json file          write a JSON report ("-": JSON to stdout)
  -threshold P        exit code 3 if mutation score < P %
  -dry-run            only list mutants, run nothing
  -keep               keep temporary mutant files (debugging)
  -v                  verbose output
```

Planned, not implemented (see TODO.md): `-diff ref` (only lines changed
relative to a git ref, CI mode), `-files glob` (only mutate matching
files), `-exclude-mutators list`.

Example:

```bash
mutatest -run 'TestCalc' ./internal/calc/...
```

Output (sketch):

```
SURVIVED  internal/calc/calc.go:42:9   relational  a < b  →  a <= b
KILLED    internal/calc/calc.go:17:12  arith       x + y  →  x - y
...
Mutants: 57  killed: 49  survived: 6  timeout: 1  compile: 1  not covered: 0
Mutation score: 89.3 %
```

## 7. Architecture (Go packages)

```
cmd/mutatest/         main only: calls cli.Main
internal/cli/         flag parsing, signal handling, output
internal/pipeline/    orchestration: discover → baseline → generate → run (List / Run)
internal/discover/    run go list -json, build package/file graph, pick the main module
internal/coverage/    baseline run, parse coverprofile (golang.org/x/tools/cover)
internal/mutator/     Mutator interface + one file per mutator family
internal/mutant/      generate mutants (AST + types), apply byte patch, IDs
internal/overlay/     temp directory, write mutated file + overlay.json, cleanup
internal/runner/      worker pool, run go test, timeout, determine status
internal/report/      text and JSON report, score, threshold
internal/gotest/      parse `go test -json` output (text, package times, timeout panics)
internal/testlog/     write per-test log files for -log-out
testdata/             example modules for end-to-end tests
```

Core interfaces (draft):

```go
type Mutator interface {
    ID() string
    // Mutations returns all possible mutations for a node.
    Mutations(n ast.Node, info *types.Info) []Mutation
}

type Mutation struct {
    Start, End  token.Pos // range to replace
    Replacement string
    Description string    // e.g. "a < b → a <= b"
}

type Mutant struct {
    ID        string // stable: hash(file, offset, mutator, replacement)
    File      string // absolute path
    Pkg       string // import path
    Mutator   string
    Line, Col int
    Original  string
    Mutated   string
}

type Result struct {
    Mutant   Mutant
    Status   Status
    Duration time.Duration
    Output   string // truncated test output (for debugging)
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
- Per-test coverage → run only the relevant tests per mutant.
- Incremental mode: cache results (hash of file + tests).
- HTML report, config file (`.mutatest.yaml`).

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
  use of a local variable (receivers, parameters and named results excepted),
  and zero values that would need another package's type name.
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
  `negate-cond` skips `==`/`!=` conditions, because `!(a == b)` behaves like
  `equality`'s `a != b` but is a different file.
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
- **Process groups (Unix):** `go test` runs with `Setpgid`; on timeout the
  whole group is killed. Other OSes only kill the `go` process.

## 11. Success criteria

- Original files are never modified under any circumstances (with a test for it!).
- On a small example package with deliberately weak tests, the tool finds the
  expected surviving mutants.
- With parallelism, runtime scales roughly linearly with the number of cores.

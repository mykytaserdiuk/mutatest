# mutatest — Mutation testing for Go built on `go test -overlay`

> This document is the design reference for all agents and developers
> working on the project; the current flags are in the README. It describes
> the concept, not progress: what is done and what is open is only in
> [TODO.md](TODO.md). Where the implementation differs from sections 1–8,
> [DECISIONS.md](DECISIONS.md) is authoritative.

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
 (2) Baseline       go test -json -count=1 -timeout=<d> -covermode=atomic -coverpkg=<module>/...
        │             -coverprofile=<tmp> [-tags] [-run] [-skip] <pkgs>
        │           → tests must be GREEN (otherwise abort; with -skip-failing
        │             failing top-level tests are dropped instead, see §8)
        │           → measure duration (for timeouts)
        │           → coverprofile = which blocks/lines were executed
        │           → the same test binaries once more with -run '^$': blocks
        │             the tests execute no more often than package init
        │             (init(), package variables, TestMain setup) count as
        │             not executed → no mutants there (B16)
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
        │           with -schemata (§3.3): switchable mutants share one schema
        │             overlay, compiled once; the same go test runs with
        │             MUTATEST_MUTANT=<id> instead of a per-mutant overlay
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
default on, v0.5) only the top-level tests whose own coverage contains the
mutant run, and only in the packages that have such a test; see
"Per-test coverage" in [DECISIONS.md](DECISIONS.md).

### 3.3 Mutant schemata (`-schemata`)

Rebuilding a large package per mutant can cost several times the test run.
With `-schemata` (`internal/schema`) every package with runnable mutants
gets **one schema version** of its mutated files: each mutant becomes a
run-time switch around the smallest node that can carry it, written as
byte-level insertions into the original source:

- **expression form** for a non-constant value expression (binary, unary
  except `&`/`<-`, call, parenthesised expression, typed composite literal)
  whose type can be spelled at that position:
  `func() T { if _mutatestOn("id") { return <mutated> }; return <original> }()`
- **statement form** for an expression, inc/dec, send, return or `=`/`op=`
  statement directly in a block or case clause:
  `if _mutatestOn("id") { <mutated> } else { <original> }`

Every copy of the node text starts with `/*line <file>:<line>:<col>*/`, so
positions (panics, `t.Errorf`, stack traces) still name the original lines
even when the node spans several lines. An extra overlay file
(`zz_mutatest_schema.go`) declares `_mutatestOn`, which compares the mutant
ID with the environment variable `MUTATEST_MUTANT` read once at package
initialisation; unset/empty = original behaviour, exactly one mutant active
per run. The prefix `_mutatest` gets a number if it occurs in a file of the
package directory.

Not switchable → the mutant keeps its own overlay (§3 step 4): constants
that must stay constant (climbing from a constant only reaches a `:=`
statement, a header of `for`/`if`/`switch`, a declaration, …), expressions
containing `recover()`, the call of `defer`/`go`, types that cannot be
written (unnamed structs, non-empty interface literals, unexported types
of other packages, shadowed names). The schema is type-checked in-process
(`go/types`); each error is attributed to the innermost guard (or the one
mutated copy) containing it and that mutant falls back; an error outside
every guard makes the whole package fall back.

Before the mutants, the selected tests run once with the schema build and
no mutant active ("baseline-schemata" in `-log-out`). This compiles the
schema into the go build cache, so every mutant run only links and tests.
If it fails, the failing schema packages fall back to per-mutant overlays
(warning). Its test times raise the automatic timeouts (guards cost a
little). Statuses mean the same as without schemata: the same `go test`
command with the same package/test selection runs per mutant.

### 3.4 Incremental result cache (default on, `-no-cache`)

`internal/cache` stores the status (and run time) of every mutant that
ran, one JSON file per entry under `<user cache dir>/mutatest/v1/<xx>/`
(`$MUTATEST_CACHE` overrides the directory, `off` disables), written via
temp file + rename. The key of an entry hashes, length-prefixed:

- **global** (computed in `pipeline.Run` *before* discovery, so before any
  go command builds): a format version, the SHA-256 of the running
  mutatest executable, `go env -json` of the build-relevant variables
  (`GOVERSION`, `GOOS`, `GOARCH`, `GOFLAGS`, `CGO_*`, `GOEXPERIMENT`,
  `GOMOD`, `GOWORK`, …), the `go.work`/`go.work.sum` content, the module
  root and working directory, patterns, `-run`, `-skip`, `-tags`,
  `-timeout`, effective `-timeout-factor`, `-per-test`, `-schemata`, and
  the **tree hash**;
- **tree hash** (`cache.HashTree`, conservative): every `.go` file of the
  module, every other file in a directory with a `.go` file, everything
  below `testdata/` (nested modules included), root `go.mod`/`go.sum`/
  `go.work*`, `vendor/modules.txt` — path, permission bits, size and
  content each; VCS directories, nested modules outside `testdata/` and
  the run's own outputs (`-log-out`, `-json` file, the cache) are skipped.
  The directories of local `replace` directives (`go mod edit -json`) and
  `go.work` `use` entries (`go work edit -json`) are hashed the same way;
- **per mutant**: the global key plus ID, file, package, mutator, byte
  range, original/replacement text and `Tested`.

After generation, mutants with a hit get their entry (`report.Entry.Cached`)
and are excluded from per-test coverage, schema building and the run; the
baseline always runs (§3 step 2). Only statuses from a test run are stored
(`KILLED`, `SURVIVED`, `TIMEOUT`, `COMPILE_ERROR`, `NO_TESTS`). After the
run — also an interrupted one — the tree hash is computed again: if it
changed, nothing is stored. Entries unused for 30 days are trimmed (at
most once a day). Not in the key: other environment variables, files
outside the hashed set, `-workers`, `-baseline-timeout`; see DECISIONS.md.

## 4. Mutators (mutation operators)

Each mutator has a stable ID (for config/filters/report).

| ID | Example | Note |
|---|---|---|
| `arith` | `+`↔`-`, `*`↔`/`, `%`→`*` | `+` on `string` must not become `-` (type check); not `x * ±1` / `x / ±1` (equivalent) |
| `relational` | `<`↔`<=`, `>`↔`>=` | boundary errors (off-by-one) |
| `equality` | `==`↔`!=` | |
| `logical` | `&&`↔`\|\|` | |
| `negate-cond` | `if c` → `if !(c)` | not for `==`/`!=` conditions (same as `equality`) |
| `incdec` | `i++`↔`i--` | |
| `assign-op` | `+=`↔`-=`, `*=`↔`/=` | |
| `const-num` | `0`→`1`, `n`→`n+1`, `n`→`0` | not a whole result nobody reads |
| `const-bool` | `true`↔`false` | not as operand of `==`/`!=` (same as `equality`), not a whole result nobody reads |
| `return-zero` | `return x, err` → `return <zero>, err` | zero value via `go/types`; not in functions whose results nobody reads |
| `remove-call` | disable a call statement: `f()` → `if false { f() }` | not `panic(…)`, not calls matching `-skip-calls` (default: logging of `log` / `log/slog`) |
| `if-err` | disable `if err != nil { … }` (no `else`): `false && (err != nil)` | often important in Go |

These are exactly the 12 mutators of `mutator.All()`. Planned, not
implemented (TODO.md v0.5 #8): `unary` (`!x`→`x`, `-x`→`x`), `bitwise`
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
  (`if false { … }`, `false && (…)`, see DECISIONS.md), so everything it uses
  stays referenced; `return-zero` skips a result that contains the last read of
  a local variable or the last use of an import of the file, and a zero
  value whose names (`T`, `new`, `nil`, `false`) are shadowed at the return.

## 5. Result status

| Status | Meaning | Score |
|---|---|---|
| `KILLED` | tests red (test failure or panic) | counts as killed |
| `TIMEOUT` | test exceeded the timeout (e.g. infinite loop) | counts as killed |
| `SURVIVED` | tests green → **test gap** | counts as survived |
| `COMPILE_ERROR` | mutant does not build | ignored |
| `NOT_COVERED` | code not executed by the selected tests, or executed only during package initialization (`init()`, package variables, `TestMain` setup) and not more often while the tests ran (only generated with `-uncovered`) | ignored (reported separately) |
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
  -skip-calls regexp  remove-call skips calls whose function full name or
                      callee text matches (default: log/slog logging calls)
  -tests list         pick tests instead of packages (exclusive with arguments):
                      a directory = every test package below it (dir/...),
                      a *_test.go file = its Test functions; files and
                      directories cannot be mixed; checked before the baseline
  -workers N          parallel mutants (default: GOMAXPROCS/2)
  -timeout-factor F   automatic per-mutant timeout = F × baseline time of the
                      tests that run for the mutant (default 5, minimum 5s)
  -timeout d          fixed per-mutant test timeout (replaces -timeout-factor)
  -baseline-timeout d timeout of the baseline run (default 10m)
  -uncovered          also list mutants in unexecuted code (NOT_COVERED, never run)
  -per-test           run each mutant only with the tests that execute it (default true)
  -schemata           mutant schemata (opt-in): compile each package once with all
                      switchable mutants, select one per run via MUTATEST_MUTANT
  -test-output        print a failing baseline's test output (hidden by default)
  -log-out dir        write every test log to dir, one file per test
  -diff ref           only mutate lines changed relative to a git ref (git diff <ref>
                      of the working tree, plus untracked files); others only counted
  -json file          write a JSON report ("-": JSON to stdout)
  -threshold P        exit code 3 if mutation score < P %
  -no-cache           run every mutant, neither read nor write the result cache
  -dry-run            only list mutants, run nothing
  -keep               keep temporary mutant files (debugging)
  -v                  verbose output
```

`-diff ref` (CI mode, `internal/gitdiff`): before discovery, `git diff
--unified=0 <ref>` (working tree against the ref, fixed output options) and
`git ls-files --others --exclude-standard` (untracked files count as
changed completely) give the changed new-side line ranges per file; read
only, via `exec.CommandContext`. After generation, a mutant is kept if any
raw source line of its replaced range is changed; the others are dropped
before anything runs and only counted (`summary.diff.outside` in JSON, a
separate line in the text report), so they are neither listed nor in the
score. Baseline and coverage are unchanged (whole test run).

Planned, not implemented: `-skip-failing` (top-level tests that
already fail in the baseline are ignored for the whole run instead of
aborting it; see §8 and TODO.md v0.5 #11). Further idea, not scheduled in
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
internal/schema/      mutant schemata: guards for many mutants in one overlay (-schemata)
internal/overlay/     temp directory, write mutated file + overlay.json, cleanup
internal/runner/      worker pool, run go test, timeout, determine status
internal/report/      text and JSON report, score, threshold
internal/gotest/      parse `go test -json` output (text, package times, timeout panics)
internal/testlog/     write per-test log files for -log-out
internal/gitdiff/     -diff: changed line ranges from git diff (read-only git)
internal/cache/       incremental result cache: entry store, input hashing (module tree)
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
- **`-skip-failing` (opt-in, planned):** instead of aborting, every
  top-level test that fails in the baseline is ignored for the rest of the
  run, so a project with a few known-red tests can still be mutation-tested.
  Rules:
  - Granularity is the top-level test per package (a failing subtest drops
    its whole top-level test), like `-run`/`-skip` and per-test coverage.
  - Ignored tests never run for any mutant (excluded per package, so a
    same-named test in another package is not affected), and their coverage
    does not count: code executed only by ignored tests gets no mutants
    (or `NOT_COVERED` with `-uncovered`).
  - The invariant "baseline must be green" then applies to the remaining
    tests: the effective baseline is "all non-ignored tests pass".
  - Not ignorable, still abort: build/vet failures of a test package, a
    baseline timeout, and failures that cannot be attributed to a top-level
    test (panic or `os.Exit` that kills the test binary, `TestMain`
    failure) — the tests after it never ran, so their result is unknown.
  - If no test remains, abort with a clear message.
  - Transparency: a warning lists every ignored test (package + name) on
    stderr, and the JSON report contains them, so the score is never
    silently based on fewer tests.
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

What is done and what is planned is tracked only in [TODO.md](TODO.md).

## 10. Decisions

The decision log with rationale lives in [DECISIONS.md](DECISIONS.md).

## 11. Success criteria

- Original files are never modified under any circumstances (with a test for it!).
- On a small example package with deliberately weak tests, the tool finds the
  expected surviving mutants.
- With parallelism, runtime scales roughly linearly with the number of cores.

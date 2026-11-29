# mutatest

Mutation testing for Go, built on `go test -overlay`.

`mutatest` changes your code in small ways — `<` becomes `<=`, `+` becomes
`-`, `true` becomes `false` — and runs your tests against each change. If the
tests still pass, they would not have caught that bug: the mutant
**survived**, and you found a gap in your tests.

Mutated files are injected with `go test -overlay`, so **your source tree is
never modified** — not even temporarily — and dependencies are never touched.

## Example

```
$ mutatest testdata/calc/calc_test.go
selected tests: TestAdd, TestBoth, TestEnabled, TestGreeting, TestIsAdult, TestMax, TestSumTo
discovering packages…
running baseline tests…
testing 6 mutants (timeout 10s each)…
SURVIVED  calc.go:12:7   relational  a > b  →  a >= b
SURVIVED  calc.go:20:13  relational  age >= 18  →  age > 18
SURVIVED  calc.go:25:11  logical     a && b  →  a || b

Mutants: 6  killed: 3  survived: 3  timeout: 0  compile error: 0  not covered: 0  skipped: 0  no tests: 0
Mutation score: 50.0 %
```

`age >= 18 → age > 18` survived: no test checks the boundary `IsAdult(18)`.

## Install

Requires Go 1.26+. The module path is `mutatest`, so build from a checkout:

```bash
go build -o bin/mutatest ./cmd/mutatest
```

## Usage

```
mutatest [flags] [packages | directories | *_test.go files]
mutatest [flags] -tests dir,...  |  -tests x_test.go,...
```

| Argument | Meaning |
|---|---|
| `./...`, `./pkg/...`, import path | package pattern, like `go test` (default `./...`) |
| `path/to/dir` | the package in that directory, in whatever module it lives |
| `path/to/x_test.go` | same as `-tests path/to/x_test.go`: that package, running **only the Test functions of this file**; mutated is the module code these tests execute, in any package |

A directory or package pattern selects **which tests run** (the tests of
that package, or of the matched packages); like with `-tests`, mutated is
all code of the module that these tests execute — also outside that
package (e.g. `testdata/split/tests/add` mutates `calc/calc.go`, which its
test calls). The difference to `-tests dir` is only that a positional
directory is not recursive. `*_test.go` files cannot be mixed with
directories or patterns in one call (the Test functions of the files would
also filter the other packages' tests).

In a `go.work` workspace the go commands run in the root of the module
that contains the given directories or test files, and only **that
module** is mutated — code of other workspace modules that the tests
execute is not (with `-tests app/tests`, `lib.Add` called from the tests
stays unmutated, wherever you start mutatest).

### Choosing tests with `-tests`

`-tests` says "test my code with **these tests**": you pick tests, mutatest
mutates exactly the code of the module that these tests execute — in any
package, also when the tests live in a folder of their own — and runs the
selected tests against every mutant (each mutant only with the tests that
execute it).

| `-tests` entry | Selects |
|---|---|
| `path/to/dir` | every test package **below** the directory (recursive, like `dir/...`; e.g. a folder that holds all tests) |
| `path/to/x_test.go` | that package, running **only the Test functions of this file** (intersected with `-run`) |

```bash
mutatest -tests tests/integration                  # all tests below the folder
mutatest -tests internal/em/energymanagement_1_test.go
```

Rules, all checked **before** the baseline runs: every path must exist; a
directory must contain a `*_test.go` file (like `./...`, `testdata`,
`vendor`, `.`/`_` directories and nested modules are not searched); a file
must be a `*_test.go` file with Test functions; all paths must be in one
module; files and directories cannot be mixed (the Test functions of the
files would also filter the directories' tests); `-tests` and positional
arguments are exclusive. A positional `*_test.go` file goes through the same
checks; positional directories and patterns work as before.
Code is never selected by file name: a test may exercise setup code in any
file, and only executed code gets mutants (`-uncovered` adds the rest of the
packages the tests link).

Flags must come **before** the arguments.

| Flag | Default | Meaning |
|---|---|---|
| `-run regexp` | | only run matching tests (with a test file: only matching tests from it) |
| `-skip regexp` | | skip matching tests |
| `-tags list` | | build tags for `go list` / `go test` |
| `-mutators list` | all | comma-separated mutator IDs, see below |
| `-skip-calls regexp` | standard-library logging | `remove-call` leaves a call alone if the called function's full name (`log.Printf`, `(*log/slog.Logger).Info`, `(*example.com/m/ctx.Ctx).L`) or the callee text (`d.ctx.L`) matches; the value **replaces** the default, so to also skip a project logger append it to the default printed by `mutatest -h`, e.g. `-skip-calls '<default>|\.L$'`; `-skip-calls ''` removes every call |
| `-tests list` | | the tests to run instead of positional arguments: directories (all test packages below) or `*_test.go` files, comma-separated; see [above](#choosing-tests-with--tests) |
| `-timeout-factor F` | `5` | automatic per-mutant timeout = F × baseline time of the tests that run for the mutant (minimum 5s) |
| `-timeout d` | | fixed per-mutant test timeout, e.g. `30s` (replaces `-timeout-factor`) |
| `-baseline-timeout d` | `10m` | timeout for the baseline run |
| `-per-test` | `true` | record the coverage of every single test first and run each mutant only with the tests that execute it; `-per-test=false`: all tests of the affected packages |
| `-schemata` | | mutant schemata (opt-in): compile each package once with all its switchable mutants and select the mutant per run via `MUTATEST_MUTANT` instead of rebuilding per mutant; much faster when building takes longer than the tests; see [below](#mutant-schemata--schemata) |
| `-uncovered` | | also list mutants in code the selected tests never execute (`NOT_COVERED`, never run) |
| `-test-output` | | print test output (of a failing baseline) to the console; hidden by default |
| `-log-out dir` | | write the output of every test run to `dir`, one file per test |
| `-workers N` | half the CPUs | mutants tested in parallel |
| `-json file` | | also write a JSON report; `-json -` prints JSON instead of text |
| `-threshold P` | | exit with code 3 if the mutation score is below P percent |
| `-diff ref` | | only mutate lines changed relative to the git ref (`git diff <ref>` of the working tree, plus untracked files), e.g. `origin/master`; the other mutants are only counted; see [below](#only-changed-lines--diff) |
| `-no-cache` | | run every mutant: neither read nor write the result cache (by default mutants whose inputs did not change reuse their earlier result); see [below](#result-cache--no-cache) |
| `-dry-run` | | list the mutants without running them |
| `-keep` | | keep the temporary mutant files (debugging) |
| `-v` | | show progress and every mutant, not only survivors and compile errors |
| `-C dir` | `.` | directory to resolve arguments against |

Examples:

```bash
mutatest ./...
```

```bash
mutatest -run 'TestParse' ./internal/parser
```

```bash
mutatest -v internal/parser/parser_test.go
```

```bash
mutatest -dry-run -mutators relational,logical ./...
```

### Only changed lines (`-diff`)

In CI or before a review, `-diff <ref>` restricts the mutants to the lines
that changed relative to a git ref:

```bash
mutatest -diff origin/master ./...
```

- The changed lines come from `git diff --unified=0 <ref>` run in the
  module's repository: the working tree (committed, staged and unstaged
  changes) against `<ref>`. Untracked files that are not ignored count as
  changed completely. `<ref>` is any revision git accepts (`HEAD~3`,
  `v1.2.0`, `origin/master...HEAD` for "since the merge base"); it must not
  start with `-`. mutatest only reads git, it never changes the repository.
- A mutant is kept if any line of the code it replaces changed. A hunk that
  only deletes lines changes no remaining line, and a file that was only
  renamed has no changed lines.
- Everything else (baseline, coverage, statuses) works as without `-diff`;
  the tests still run in full for the baseline. Mutants on unchanged lines
  are dropped before any mutant runs: they are not listed (also not by
  `-dry-run`), not in `Mutants:` and not in the score. Their number is
  printed separately — `Outside the diff to origin/master: 57 (not run, not
  in the score)` in the text report, `summary.diff` = `{"ref": …,
  "outside": 57}` in the JSON report, and as a progress line on stderr
  (also with `-dry-run`). The score therefore judges the tests of the
  changed code only.
- An unknown ref or a module outside a git work tree stops mutatest before
  the baseline runs.

```bash
mutatest -workers 8 -json report.json -threshold 80 ./...
```

Exit codes: `0` success, `1` error (e.g. failing baseline), `2` bad usage,
`3` mutation score below `-threshold`.

### Timeouts

A mutant can make a test loop forever, so every mutant run is limited:

- **automatic** (default): `-timeout-factor` × the baseline time (without
  build time) of the tests that run for this mutant, at least 5s. With
  `-per-test` (default) these are only the tests that execute the mutated
  line: their own times plus the package's time outside tests (`TestMain`,
  `init`), never more than the whole package. Without per-test data it is
  the test time of the affected packages. If a mutant may still wait more
  than 5 minutes before it times out, mutatest prints a note suggesting a
  fixed `-timeout`;
- **fixed**: `-timeout 30s` for every mutant.

The value is passed to `go test -timeout`, so Go stops the test binary and
prints which test hung; the mutant is reported as `TIMEOUT` (counts as
detected). As a safety net mutatest kills the whole process group after the
timeout plus an allowance for building. The baseline run has its own limit,
`-baseline-timeout` (default 10m); if it is hit, the error names the tests
that were still running.

### Test logs and a quiet console

By default the console shows only mutatest's own messages: test output is
never printed, not even when the baseline fails (the error then points to
`-test-output` and `-log-out`). `-test-output` prints a failing baseline's
test output. `-log-out dir` keeps everything as files:

```
dir/
  .mutatest-logs                       marker: dir was created by mutatest
  baseline/
    TestAdd.log                        one file per top-level test (subtests included)
    _package.log                       output that belongs to no test
  calc.go_31_23_incdec_4092a72cc0b4/   one directory per tested mutant
    _mutant.txt                        file:line, change, status, duration, limits
    TestSumTo.log                      e.g. "panic: test timed out after 2s"
    _package.log                       build errors, package summary
```

```bash
mutatest -log-out logs -timeout 30s ./...
```

→ the console shows only progress and the report; all test output is in
`logs/`. A directory from a previous run (it contains `.mutatest-logs`) is
emptied and reused; any other non-empty directory is refused, so your files
are never deleted. The JSON report contains `log_dir` for each mutant.

### Result cache (`-no-cache`)

mutatest remembers the result of every mutant that ran. The next run
reuses it instead of running the mutant again, as long as nothing the
result depends on changed:

- the mutatest binary and the Go toolchain/build settings (`go env`:
  version, `GOOS`/`GOARCH`, `GOFLAGS`, `CGO_ENABLED`, …);
- the flags that change how mutants run: packages/paths, `-run`, `-skip`,
  `-tags`, `-timeout`, `-timeout-factor`, `-per-test`, `-schemata`;
- the files of the module (conservative): **every** `.go` file, every
  other file in a directory with Go files, everything below `testdata/`,
  `go.mod`/`go.sum`/`go.work`, `vendor/modules.txt`, and the directories
  of local `replace` directives and `go.work` modules.

So a second run of an unchanged module only runs the baseline (it must be
green, as always) and takes every result from the cache; changing any Go
file of the module runs every mutant again. Interrupted runs (Ctrl-C) keep
the results of the mutants that finished. If a file changes while
mutatest runs, nothing is stored.

```
result cache: 22 of 22 mutants to run have a cached result (~/Library/Caches/mutatest/v1; -no-cache to bypass)
...
From the result cache: 22 (not run again; -no-cache runs every mutant)
```

- `-no-cache` runs every mutant and neither reads nor writes the cache.
- The cache lives in the user cache directory (`~/Library/Caches/mutatest`,
  `~/.cache/mutatest`, `%LocalAppData%\mutatest`); `MUTATEST_CACHE=dir`
  moves it, `MUTATEST_CACHE=off` disables it. Entries unused for 30 days
  are removed.
- Cached results are marked: `(cached)` in the `-v` progress, `"cached":
  true` per mutant and `summary.cached` in JSON; their `duration_ms` is
  that of the run that stored them. With `-log-out` a cached mutant gets
  only its `_mutant.txt` (no test logs).
- Not part of the key: other environment variables, files outside the
  module, network, time. If your tests depend on them, use `-no-cache`.
- `-dry-run` does not use the cache.

### Ignoring mutants

```go
x := a + b //mutatest:ignore                   // every mutator on this line
y := a - b //mutatest:ignore arith,relational  // only these mutators
//mutatest:ignore equivalent mutant            // on its own line: the next line
z := a * b
```

`//mutatest:ignore-file` anywhere in a file skips the whole file. Text after
the directive that is not a list of mutator IDs is a free-form reason.
Ignored mutants are reported as `SKIPPED`.

## How it works

1. **Discover** — `go list -deps -test -export` finds the packages, their
   files, which test binaries link which package, and export data for
   type-checking.
2. **Baseline** — the selected tests run once with coverage. They must pass.
   The coverage profile tells which code these tests actually execute.
3. **Generate** — only code the selected tests actually execute gets
   mutants (one change each). Packages and files they never execute are
   not even analysed, so code that can never run in these tests is never
   touched.
   `go/types` makes sure a mutant still compiles, e.g. `+` on strings is left
   alone.
4. **Per-test coverage** (`-per-test`, on by default) — each affected test
   package is built once as a test binary with coverage, and every
   top-level test runs alone to record which code it executes. Not done for
   `-dry-run`.
5. **Run** — for each mutant, a mutated copy of the file and an
   `overlay.json` are written to a temp directory, then
   `go test -overlay=overlay.json` runs the tests of the affected packages —
   only the tests whose own coverage reaches the mutant (the others are
   added to `-skip`), and only the packages that have such a test. If a
   test fails or hangs when run alone (it depends on another test), its
   package gets no per-test data and its mutants run all tests, as with
   `-per-test=false` (a warning names the package); so does a mutant that
   no single test reaches (e.g. code run only from `init` of a binary
   without tests). With `-log-out`, `_mutant.txt` lists the selected tests.
6. **Report** — every mutant gets a status, and the mutation score is
   computed.

### Mutant schemata (`-schemata`)

Without schemata every mutant needs its own build of the mutated package;
for a large package that build can take much longer than the tests. With
`-schemata` mutatest writes **one** overlay version of each package in
which every switchable mutant is guarded by a run-time switch, e.g.

```go
return func() int { if _mutatestOn("51b6289530f0") { return a - b }; return a + b }()
```

The selected tests run once against it with no mutant active (it must be
green; its test times feed the automatic timeout), which puts the build
into the go build cache. Then each mutant runs the same `go test` as
without schemata, with `MUTATEST_MUTANT=<id>` instead of its own overlay:
only linking and the tests remain. Statuses, per-test selection,
`-log-out` (`_mutant.txt` says `build: schema (…)` or `overlay …`) and the
report are the same; `-dry-run` is not affected.

Mutants that cannot be switched at run time keep their own build:
constants in `:=` statements or declarations, mutants in `for`/`if`/`switch`
headers, expressions with `recover()`, types that cannot be written at the
spot, and every guard that does not type-check.

**Evaluation order.** An expression guard is a function call, and Go
compilers evaluate the calls of an expression before its plain operands. A
guard around `counter*2` in `counter*2 + bump()` would therefore read
`counter` *before* `bump()` changes it, while the original reads it after —
the original code would behave differently even with no mutant active. So
a guard that reads a variable is only placed where the rest of the
expression (up to its statement) has no other call or receive; otherwise
mutatest guards a larger expression that contains the call, or the whole
statement, or falls back to a per-mutant overlay ("guard would change the
evaluation order"). The rule is conservative (every variable and every
non-conversion call counts). As a second safeguard the schema baseline must
pass; if it does not, every mutant of the affected packages falls back to
its own overlay with a warning that names the cause, e.g.
`warning: the baseline fails with the schema build (first failing test:
example.com/m.TestOrder); per-mutant overlays for example.com/m`. The console tells how many
mutants were switched and why the others were not:

```
schemata: 20 of 24 mutants switched at run time in 1 packages; 4 with per-mutant overlays (constant expression: 2, guard does not type-check: 2)
```

Measured on a module whose package takes ~9 s to build and ~0.3 s to test
(9 mutants, `-workers 1`): 106 s without, 57 s with `-schemata` (the
mutant phase drops from ~70 s to ~17 s: one schema build of ~7 s plus
~0.4 s per switched mutant; discovery and the coverage baseline are
unchanged). On `testdata/calc`, `testdata/inventory` and
`testdata/schemata` (which includes the `counter*2 + bump()` case) the
statuses with and without `-schemata` are identical (`TestSchemata`); that
is a test on these examples, not a proof for every program.

## Mutators

### Available

| ID | Change | Example | Not applied to |
|---|---|---|---|
| `arith` | `+`↔`-`, `*`↔`/`, `%`→`*` | `a + b` → `a - b` | non-numeric operands (string `+`), `x * 0` (would become `x / 0`), `x * 1`, `x * -1`, `x / 1`, `x / -1` (always equivalent) |
| `relational` | `<`↔`<=`, `>`↔`>=` | `age >= 18` → `age > 18` | — |
| `equality` | `==`↔`!=` | `x == 0` → `x != 0` | — |
| `logical` | `&&`↔`\|\|` | `a && b` → `a \|\| b` | — |
| `const-bool` | `true`↔`false` | `return true` → `return false` | a local variable that shadows `true`/`false`, operands of `==` / `!=` (that is `equality`), results nobody reads (see below) |
| `const-num` | `0`→`1`, `n`→`0`, `n`→`n+1` (floats: `x`→`0`) | `qty > 10` → `qty > 11` | `const` declarations, array lengths, `case` values, composite-literal keys, `/ 0`, results nobody reads (see below) |
| `negate-cond` | negate `if` / `for` conditions | `if a > 0` → `if !(a > 0)` | constant conditions (`for true`), `==` / `!=` conditions, also negated (that is `equality`) |
| `if-err` | disable `if err != nil { … }` | `err != nil` → `false && (err != nil)` | blocks with `else`, non-error types |
| `incdec` | `++`↔`--` | `i++` → `i--` | — |
| `assign-op` | `+=`↔`-=`, `*=`↔`/=` | `s += n` → `s -= n` | string `+=`, `x *= 0` |
| `return-zero` | each returned value → zero value | `return x, err` → `return 0, err` | values already zero, the last use of a local variable, types from other packages that need a name, zero values whose name is shadowed by a local (`token := …; return token` with result type `token`), results nobody reads (see below) |
| `remove-call` | disable a call statement | `cache.Reset()` → `if false { cache.Reset() }` | `panic(…)`, logging calls of `log` / `log/slog` (`Print*`, `Debug*`, `Info*`, `Warn*`, `Error*`, `Log*`; not `Fatal*` / `Panic*`) and whatever `-skip-calls` matches |

**Results nobody reads:** `const-bool`, `const-num` and `return-zero` do not
change a whole returned value of an unexported function that is only ever
called as a statement (`f()`, `go f()`, `defer f()`) — no test can see
that value. A function used as a value, named in an in-package
`*_test.go` file, or a method whose name an interface of the package
declares is still mutated.

Rules that keep every mutant compilable:

- constant expressions (e.g. `const n = 1 + 2`) are never mutated, because the
  result could overflow, divide by zero or break an array length;
- code is disabled with `if false { … }` / `false && (…)` instead of being
  deleted, so variables and imports it uses stay referenced.

Mutants that would produce the same file (e.g. `const-num` and
`return-zero` both turning `return 5` into `return 0`), or that give a
constant return value the same new value (`return 0` vs `return -0`,
`int64(0)`, `0 * time.Second`), are kept only once, so one behaviour change
never counts twice in the score. If one of them is
ignored with `//mutatest:ignore`, the kept one is ignored too.

A mutant that still fails to build is reported as `COMPILE_ERROR` and does
not count towards the score. Mutators should only propose changes that
compile, so a compile error is a bug in mutatest: such mutants are listed
in the report even without `-v` (please report them).

### Planned

Not implemented yet; see [TODO.md](TODO.md) (v0.5, item 8).

| ID | Change | Example |
|---|---|---|
| `unary` | drop a unary operator | `!x` → `x`, `-x` → `x` |
| `bitwise` | swap bitwise operators | `&` ↔ `\|`, `<<` ↔ `>>` |
| `const-string` | empty a string literal | `"abc"` → `""` |
| `branch` | swap loop control | `break` ↔ `continue` |

## Results

| Status | Meaning | Score |
|---|---|---|
| `KILLED` | a test failed — good | detected |
| `TIMEOUT` | tests did not finish (e.g. infinite loop) | detected |
| `SURVIVED` | all tests passed — **gap in the tests** | not detected |
| `COMPILE_ERROR` | the mutant did not build | ignored |
| `NOT_COVERED` | the selected tests never execute this code — code that only runs at start-up (`init()`, package variables, `TestMain` setup) counts as not executed (only with `-uncovered`) | ignored |
| `SKIPPED` | marked with `//mutatest:ignore`, or no test package links this code | ignored |
| `NO_TESTS` | `go test` passed, but no test ran against the mutated code (e.g. every selected test calls `t.Skip` after running the code — also per package: the code only ran in a package whose tests were all filtered out; code that only runs from `init()` gets no mutant at all, see `NOT_COVERED`) | ignored |

**Mutation score** = (killed + timeout) / (killed + timeout + survived) × 100 %.

Why these choices:

- `TIMEOUT` counts as detected: the mutation changed behavior so much that
  the tests no longer finish (typically an infinite loop) — a real bug the
  test run would expose.
- `COMPILE_ERROR` is ignored because a mutant that does not build says
  nothing about your tests.
- `NOT_COVERED` is ignored because those mutants are never run. By default
  they are not even generated; `-uncovered` lists them to show what the
  selected tests never execute. Code that only runs while the test binary
  starts — `init()` (e.g. a table of jobs registered at start-up), package
  variable initializers, `TestMain` setup — counts as not executed:
  mutatest runs the test binaries once more with `-run '^$'` and keeps a
  block only if the tests execute it more often than that start-up alone.
  Code that `init()` and a test both call is mutated as usual.
- `SKIPPED` is ignored because you excluded it on purpose (e.g. an
  equivalent mutant).
- `NO_TESTS` is ignored because no test ran against the mutant, so it says
  nothing about your tests; counting it as `SURVIVED` would report gaps
  for tests that never ran. It typically means that the selected tests
  skip themselves (`t.Skip`) after running some code. Skipped tests do
  not count as run. With several test packages
  it is decided per package: if the mutated code only ran in packages
  where no test ran, the mutant is `NO_TESTS` (mutatest then runs the
  baseline coverage once more for the packages with tests). `NO_TESTS`
  mutants are always listed, and mutatest warns when the baseline ran no
  test, or which packages ran none.

Worked example from `testdata/inventory`: 18 mutants, 10 killed, 0 timeout,
6 survived, 2 skipped → 10 / (10 + 0 + 6) = **62.5 %**.

### Mutation score and `-threshold`

The mutation score is the share of tested mutants that your tests detected.
100 % means every change mutatest made broke at least one test; 60 % means
four in ten changes went unnoticed. `COMPILE_ERROR`, `NOT_COVERED`,
`SKIPPED` and `NO_TESTS` mutants are left out, so the score only judges
code your selected tests actually run — run with `-uncovered` to see what
they miss entirely.

Use `-threshold` to turn the score into a pass/fail check, e.g. in CI:

```bash
mutatest -threshold 75 ./...
```

If the score is below 75 %, mutatest prints the score and the threshold to
stderr and exits with code `3` (other failures use `1`). If no mutant was
tested at all, the score is `n/a` and the threshold does not fail the run.
In the JSON report the score is `summary.score` (`null` when `n/a`); the
counts per status are `summary.killed`, …, `summary.skipped` and
`summary.no_tests`. With `-diff` the score covers only the changed lines;
`summary.diff.outside` counts the mutants left out.

## What is never mutated

- your files on disk — mutants only exist in a temp directory and reach the
  compiler through `-overlay`;
- dependencies, the standard library, `vendor/` and `replace`d modules;
- in a `go.work` workspace, modules other than the one that contains the
  given directories or test files (without paths: the one containing the
  working directory or `-C`), even if the tests execute their code;
- code the selected tests never execute (unless `-uncovered` lists it, and
  even then it is never run);
- `_test.go` files, generated files (`// Code generated … DO NOT EDIT.`),
  cgo packages and lines or files marked with `//mutatest:ignore`.

## Limitations

- Equivalent mutants (changes that do not alter behavior, such as
  `a > b → a >= b` in `Max`) show up as survivors; mark them with
  `//mutatest:ignore`.
- Test binaries that use fixed ports or files can collide when mutants run in
  parallel; use `-workers 1` then.
- Every mutant rebuilds the mutated package unless `-schemata` switches it
  at run time; with `-schemata` the extra guards make the code a little
  slower, and mutants whose guard could change the evaluation order (see
  [Mutant schemata](#mutant-schemata--schemata)) keep their own build.
- mutatest reads your code with the Go version it was built with. If your
  module needs a newer Go (e.g. `go 1.27`), files using newer syntax are
  skipped with a warning; rebuild mutatest with your version:
  `GOTOOLCHAIN=go1.27.4 go build -o bin/mutatest ./cmd/mutatest`.
- Tested on macOS; on non-Unix systems a timeout kills only the `go`
  process, not the test binaries it started.

See [IDEA.md](IDEA.md) for the design, [DECISIONS.md](DECISIONS.md) for the
decisions behind it and [TODO.md](TODO.md) for the roadmap.

## Development

```bash
go vet ./...
```

```bash
go test ./...
```

`go test -short ./...` skips the end-to-end tests, which run the whole
pipeline on [testdata/calc](testdata/calc),
[testdata/inventory](testdata/inventory) and
[testdata/split](testdata/split) (tests in their own packages, for `-tests`) — separate modules with
deliberately weak tests. Contributor and agent guidelines are in
[CLAUDE.md](CLAUDE.md).

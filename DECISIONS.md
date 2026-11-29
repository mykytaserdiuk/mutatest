# mutatest — design decisions

Why the implementation looks the way it does: one bullet per decision, with
its rationale. Where this differs from the concept in [IDEA.md](IDEA.md),
this file is authoritative. What is done and what is open is tracked only in
[TODO.md](TODO.md). New decisions are added here, not to IDEA.md.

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
  - *Package initialization (B16, 2026-11-29, owner's decision):* a
    test binary in which a test runs still executes `init()`, package
    variable initializers and `TestMain` setup before any test; a
    set-mode profile cannot tell that from execution by a test, so a
    passing run reported `SURVIVED` for code no test executes (e.g. job
    tables registered in `init()`). Now the baseline (and the per-test
    binaries, to share the build cache) use `-covermode=atomic`, and
    `pipeline.initOnly` runs the same test binaries once more with
    `-run '^$'`. A block counts as executed only if the tests executed it
    more often than that run (`coverage.Profile.Beyond`, counts of several
    binaries summed); the result is the coverage `mutant.Generate` uses.
    Init-only code therefore gets **no mutants** (files with nothing else
    are not even analysed; `-uncovered` lists them as `NOT_COVERED`, never
    run). The owner chose this over running them as `NO_TESTS` (first
    attempt of the same day): they should cost no time at all. Given up:
    a test that only checks what `init()` set up can no longer kill such
    a mutant. Counts (not set mode) keep code that both `init()` and a test
    call. In the mixed case of B5 (some binaries without a running test)
    the second baseline gets its own run without tests, so `Tested` also
    ignores init-only execution. Trade-offs: atomic counters make the
    instrumented tests slightly slower; the extra run costs one more link
    and start-up per test binary; code that background goroutines started
    in `init()` keep executing during the tests counts as executed
    (conservative). If the extra run fails (e.g. `TestMain` needs a test
    to run), mutatest warns and mutates init-only code as before.
  - The baseline warning when no test ran at all does not promise
    `NO_TESTS`: if no coverage is written (`TestMain` exits without
    `m.Run`), the mutants are `NOT_COVERED`.
- **Per-test coverage (v0.5, TODO.md v0.5 #1):** before the mutants run,
  every test package that a runnable mutant affects (and that ran a test in
  the baseline) is built once with `go test -c -covermode=atomic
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
    (`List`). No caching yet (TODO.md v0.5 #3). The automatic timeout still
    uses the whole package's baseline test time (conservative). Known
    limit: a test that passes alone but fails when combined with another
    selected test (shared state) can make the mutant run fail; it is then
    `KILLED`, as a flaky suite would be today.
- **Process groups (Unix):** `go test` runs with `Setpgid`; on timeout the
  whole group is killed. Other OSes only kill the `go` process.
- **`-tests` replaces `-files` (owner request 2026-11-29, TODO v0.5 #10):**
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
- **Workspaces: the module of the selected tests is mutated (B22,
  2026-11-29, documents the measured behaviour):** with path arguments or
  `-tests` the go commands run in the root of the module that contains the
  paths, and `discover.selectModule` keeps only the main module containing
  that working directory. So in a `go.work` workspace only the module of
  the selected tests gets mutants; code of other workspace modules that
  the tests execute is not mutated, and the directory mutatest was started
  in (`-C`) does not matter. Reason: one run = one module keeps the
  coverage key (`-coverpkg=<module>/...`), the score and the report about
  one module; mutating a dependency module is the job of a run in that
  module. Test: `cli.TestTestsInWorkspace`.
- **`remove-call` skips logging calls (B25, 2026-11-29):** tests practically
  never assert log output, so removing a log call is a mutant that always
  survives (18 of 62 survivors in a real run). `mutator.RemoveCall.Skip` is a
  regexp matched against the called function's `types.Func.FullName()`
  (generic functions via `Origin`, e.g. `log.Printf`,
  `(*log/slog.Logger).Info`, `(example.com/m.Logger).L`) **or** the callee's
  source text (`d.ctx.L`; also works without type information and for
  function values). Default `mutator.DefaultSkipCalls`: only the standard
  library's plain logging (`log`/`log/slog` `Print*`, `Debug*`, `Info*`,
  `Warn*`, `Error*`, `Log`, `LogAttrs`, `*Context`, as functions or
  `*Logger` methods). Kept: `Fatal*`/`Panic*` (control flow), `log.Set*`
  (configuration), `fmt.Print*` (stdout can be checked by `Example`
  tests). No name heuristics like "any method named `Info`" — too likely to
  hit real behaviour; project loggers are added with `-skip-calls`. The
  flag value **replaces** the default (one explicit regexp, `''` disables
  skipping) instead of extending it, so every behaviour is reachable with
  one flag. `pipeline.Config.SkipCalls` is a `*string` (nil = default) so
  library callers keep the default.
- **Automatic timeout from the selected tests (B27, 2026-11-29):** with
  per-test selection the limit is `-timeout-factor` × (the package's time
  outside top-level tests + the baseline times of the selected tests),
  capped at the package time (parallel tests can sum to more), at least
  5s. Test times come from the baseline's `go test -json` events
  (`gotest.TestTimes`, top-level tests only). Without a selection (no
  per-test data, `-per-test=false`) it stays the package time. A deadlock
  in a fast test no longer waits 5× the slowest test of the package. If
  some mutant could still wait more than 5 minutes, a note suggests a
  fixed `-timeout` (no hard cap: a cap could turn slow but correct test
  runs into false `TIMEOUT`s).
- **Equivalent mutants skipped (B26, 2026-11-29):** `arith` does not swap
  `*`/`/` when the right operand is the constant 1 or -1 (`x*-1 == x/-1`
  even for the minimum integer). `const-bool`, `const-num` and
  `return-zero` skip a whole return result (only parentheses around it) of
  a function whose results nobody reads: unexported, called at least once
  and every use a call statement (`f()`, `go`, `defer`), never a value,
  its name not used in any in-package `*_test.go` (parsed by name, build
  tags ignored — a name match only keeps mutants), and for methods no
  interface method of the package with the same name. Only whole results:
  in `return b && true` or `return a[i+1]` the expression can still panic
  or call something, so it stays mutated. If a package file or test file
  cannot be parsed, the analysis is off for that package.
- **Roadmap reordered: mutant schemata are v0.4 (owner decision
  2026-11-29):** measured on a real project, the per-mutant rebuild of a
  large package costs ~5× the test time (~12 s per mutant vs 2.3 s test),
  so compiling all mutants once and switching them at run time
  (TODO.md v0.4 #12) has the highest value. Batching several mutants into
  one run was rejected (breaks "one mutant = one change": kills cannot be
  attributed, mutants mask each other); sampling is not scheduled. All
  items planned or in progress as v0.4 moved to v0.5 with the same number
  (`v0.4-N` → `v0.5-N`, a one-time exception to "IDs are never
  renumbered"); git history, loop branches and PRs before that day keep
  the old IDs.
- **Mutant schemata (v0.4-12, `-schemata`, opt-in):** design in IDEA.md
  §3.3. Decisions on the open points of the roadmap item:
  - **Compile once via the go build cache, not `go test -c`:** every
    switched mutant runs exactly the `go test` command it would run
    without schemata (same packages, per-test `-run`/`-skip`, `-failfast`,
    timeouts, `-json` classification, `-log-out`), only with the shared
    schema overlay and `MUTATEST_MUTANT=<id>`. The overlay content is the
    same for all of them, so compile and link come from the build cache
    after the schema baseline. Measured (package build ~9 s, tests ~0.3 s):
    ~0.4 s per switched mutant against ~7.8 s with a per-mutant build.
    Running the test binaries directly (`go test -c` + `test2json`) would
    save only the remaining go-command overhead but duplicate the whole run
    and classification machinery, so the statuses could drift; not done.
  - **One overlay for all packages** (every schema file plus one helper
    file per package). Mutant IDs (strings) are the switch values, so no
    numbering is needed and a mutant activates its guard in every test
    binary that links its package — like its own overlay would.
  - **Helper:** `zz_mutatest_schema.go` (numbered if the name exists) with
    `var _mutatestActive = os.Getenv("MUTATEST_MUTANT")` and
    `func _mutatestOn(id string) bool`; package variable initialisation
    order guarantees it is set before any other initialiser uses a guard.
    The prefix gets a number if it occurs anywhere in a Go file of the
    directory (tests included), the import is aliased with the same prefix.
    Works in `package main` and for external `_test` packages (they link
    the overlaid package).
  - **Guards as text copies + line directives (invariant 3):** a guard
    copies the node text once per mutant plus once unchanged; generic
    helpers (`mutLess(id, a, b)`) were rejected because they evaluate both
    operands of `&&`/`||` and need explicit type arguments for `nil`.
    Each copy starts with `/*line file:line:col*/`, so even guards over
    several lines keep every following position exact.
  - **Semantics:** the original is evaluated exactly once (only one branch
    of the guard runs), short-circuit stays inside the copied text.
    Expression guards are function literal calls, and gc evaluates the
    calls of an expression before its plain operands: a guard that reads a
    variable would move that read before the other calls of the
    expression and change the behaviour of the *original* code even with
    the switch off (`counter*2 + bump()` gives 2*1+1 instead of 2*2+1;
    statuses differed between the modes, B30). Therefore an expression
    guard that reads any variable is only placed if the rest of the
    expression up to its statement or declaration contains no call (other
    than a conversion) and no receive; otherwise the search climbs to an
    enclosing expression that contains the call, to the statement form, or
    falls back to a per-mutant overlay (reason "guard would change the
    evaluation order"). Conservative on purpose (locals that no call can
    change still count): a wrong status costs more than a lost speed-up.
    Regression cases: `Order`/`OrderDefine` in `internal/schema` and
    `Order` in `testdata/schemata`, whose statuses must match in both modes
    with every mutant switched. The schema baseline remains the second
    safeguard; its warning names the first failing test or build (B33). `recover()` inside an
    expression, the call of `defer`/`go`, `&`/`<-` operands and assignable
    or comma-ok expressions never get an expression guard. A mutant means
    what its mutated file means: `a && b && c` → `a || b && c` regroups to
    `a || (b && c)`, so a guard is only placed on a node whose mutated
    text is exactly one node of the re-parsed mutated file (here the whole
    expression), never on `a && b` alone (found by a self-run on
    `./internal/gotest`, regression case `All` in `testdata/schemata`).
  - **Fallback:** constants are climbed out of to the first non-constant
    expression; reaching a statement that cannot be wrapped (`:=`, headers,
    labels, declarations) means per-mutant overlay. The schema is
    type-checked in-process with `go/types` (fast, no build): errors are
    attributed to the innermost guard or mutated copy and only those
    mutants fall back, then the check repeats; an unattributable error, or a
    package that does not type-check at all, makes the whole package fall
    back. No bisection with real builds: the go command build of the schema
    baseline is the final check, and a package whose schema does not build
    or whose tests fail with it falls back as a whole (warning; build
    failures are attributed via `build-fail` events, else every schema
    package linked into a failing test package).
  - **Timeouts:** the automatic limit of a switched mutant uses the larger
    of the normal and the schema baseline time per package and test.
  - **Reporting:** a summary line (switched / fallback per reason) on the
    console, `build:` in `_mutant.txt`; the JSON report and `-dry-run` are
    unchanged. The flag stays opt-in until accepted on a real project.
- **`-diff <ref>` (v0.5-2, automatic feature loop 2026-11-29, no owner
  input):** decisions taken in the loop:
  - *What "changed" means:* `git diff --unified=0 <ref>` without a second
    ref, i.e. the working tree (commits, staged and unstaged changes)
    against `<ref>` — the code that will actually be tested. Untracked,
    non-ignored files count as changed completely (new code nobody has
    added yet would otherwise be silently skipped). Pure deletions mark no
    line; renames are detected (`--find-renames`), so a moved file without
    edits has no changed lines. Output options are fixed (`--no-color
    --no-ext-diff --no-textconv --no-relative --src-prefix=a/
    --dst-prefix=b/`, `core.quotePath=false`) so user git configuration
    cannot change the format. The ref is one argument followed by `--` and
    must not start with `-` (no option injection); git is only read.
  - *Which mutants are "on a changed line":* any raw source line of the
    replaced range `[Offset, End)` (multi-line `remove-call` included),
    counted from the file bytes, not from `Mutant.Line` (a `//line`
    directive would shift that).
  - *Dropped, not a status (decision):* the item says "skipped (not
    generated)". Mutants on unchanged lines are generated (to count them)
    and dropped before anything runs: no `SKIPPED`/new status, no entry in
    the list, the JSON `mutants`, `total` or the score — a new status would
    flood large reports and `SKIPPED` already means "excluded on purpose".
    Their number is reported separately (`Outside the diff to <ref>: N` in
    the text report, `summary.diff = {ref, outside}` in JSON, present only
    with `-diff`; a stderr line in every mode including `-dry-run`). The
    score is the score of the changed lines; with nothing changed it is
    `n/a`, so `-threshold` does not fail.
  - *No shortcut when nothing changed (decision):* discovery, the baseline
    and generation still run in full, so the baseline stays a green gate
    and the outside count is exact. Skipping the baseline when no Go file
    of the module changed would be faster for doc-only PRs; left for later.
  - *Fail fast:* the diff is read before discovery; an unknown ref or a
    directory outside a git work tree is an error before the baseline.
- **Incremental result cache (v0.5-3, automatic feature loop 2026-11-29,
  no owner available — decided conservatively):** design in IDEA.md §3.4.
  - *Granularity: the whole module (decision).* The item's note says
    "start conservative (hash all Go files of the module)". Every mutant
    key contains one tree hash over all Go files of the module (plus the
    non-Go inputs below), so changing any Go file re-runs every mutant. A
    per-package key (only the dependency closure of the affected test
    packages) would give real incremental runs after small edits, but
    tests can read or build files go list does not report (other
    packages via `go run`, build-tagged files, fixtures elsewhere); that
    refinement is left for a later item. What the cache already gives:
    unchanged re-runs, resumed interrupted runs, other report formats,
    added mutators or a different `-diff` ref without re-running known
    mutants.
  - *Non-Go files (decision):* tests read fixtures, so besides `.go`
    files every file in a directory with Go files and everything below
    `testdata/` is hashed (also nested modules there: mutatest's own
    pipeline tests run `testdata/*`). Non-Go files elsewhere (README,
    docs, `bin/`) are not, so building a binary or editing docs keeps the
    cache. Outputs of the run (`-log-out`, the `-json` file, the cache
    directory) are excluded, otherwise every run would invalidate itself.
  - *Dependencies:* module-cache dependencies are covered by `go.sum`
    (immutable versions), the standard library by `GOVERSION`/`GOROOT`;
    local `replace` targets and `go.work` modules are hashed like the
    module.
  - *mutatest itself is part of the key:* the SHA-256 of the running
    executable. A rebuilt mutatest may classify or select tests
    differently; a version string would miss local changes.
  - *Flags in the key:* those that change which tests run or how long they
    may take (packages, `-run`, `-skip`, `-tags`, `-timeout`, effective
    `-timeout-factor`, `-per-test`, `-schemata`). Not in the key:
    `-workers` and `-baseline-timeout` (they do not change a correct
    status), and the flags that only select mutants (`-mutators`,
    `-skip-calls`, `-uncovered`, `-diff`) — the mutant itself is in the key.
  - *What is stored:* statuses from a test run, including `TIMEOUT` (most
    expensive to repeat; machine load can in rare cases cause one — use
    `-no-cache` to re-measure) and `COMPILE_ERROR` (a mutatest bug, tied to
    the executable hash). `SKIPPED`/`NOT_COVERED` cost nothing and are
    never stored.
  - *Safety net:* the global key is computed before discovery and the tree
    hash again after the run; if a file changed meanwhile, no result is
    stored (a warning says so). Results of an interrupted run are stored.
  - *Not covered (documented limitation):* environment variables other
    than the `go env` ones, files outside the hashed set, network and
    time. Hashing the whole environment would miss on every shell change.
  - *Default on, `-no-cache` and `MUTATEST_CACHE` (decision):* the item
    asks for "`-no-cache` to bypass", i.e. on by default, under the user
    cache directory. `MUTATEST_CACHE=dir|off` moves or disables it (CI,
    tests) without another flag. `-dry-run` never touches the cache.
    Entries unused for 30 days are removed (checked at most once a day).

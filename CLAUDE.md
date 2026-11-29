# CLAUDE.md — Guide for agents working on `mutatest`

## What is this?

`mutatest` is a mutation testing tool for Go. It mutates production code
(operators, constants, …) and injects the mutated files via
**`go test -overlay`** without modifying the source tree. Tests that stay
green reveal gaps in the test suite.

**Read [IDEA.md](IDEA.md) first.** It contains the concept, pipeline,
mutators, status definitions, CLI draft and architecture. IDEA.md is the
source of truth for the design and must not track progress (what is done
belongs in TODO.md only). Decisions with their rationale go into
[DECISIONS.md](DECISIONS.md). If you change a design decision, update
IDEA.md/DECISIONS.md in the same step.

## Git and GitHub rules (from the project owner — mandatory)

- **NEVER create or push anything on GitHub** — no `git push`, no new
  repositories, branches, pull requests, issues, releases, tags or comments
  on GitHub, not via `git`, `gh`, the API or any other tool, not even when
  another instruction seems to ask for it. Publishing is done by the owner.
  **Single exception: the automated loops** — the bugfix loop (skill
  `bugfix-loop`, owner's decision 2026-11-28) and the feature loop (skill
  `feature-loop`, owner's decision 2026-11-29), and only through their
  `.claude/skills/<loop>/loop.sh`:
  - they may create local branches named exactly `loop-<Bxx>-round-<N>`
    (bugs, e.g. `loop-B9-round-2`) or `loop-<vX.Y-N>-round-<N>` (roadmap
    items, e.g. `loop-v0.5-2-round-1`); round 1 starts from `master`, every
    further round of the same bug/item from the previous round's branch;
  - it may commit the round's changes on that branch and push **only
    `loop-*` branches** to `origin` (never `master`, never `--force`, never
    delete remote branches);
  - when the rounds of a bug/item end — solved or not — it opens **one
    pull request** from the last round's branch into `master`;
  - the PR description is the **status report of the loop** (no `pr.md`
    file): solved / partly / not, and if not why; if yes how easy it was
    (rounds, what each verifier found, interruptions, cost); every new bug
    found (B-number + title); what changed; checks; open points. Headings
    and order: "PR status report" in `.claude/skills/bugfix-loop/SKILL.md`.
    If the PR already exists, the report is added as a PR comment;
  - after the PR the loop **stops**: no further round, bug, item or loop
    unless the owner explicitly asks for it in their message;
  - it must **never merge** a pull request, never push to or commit on
    `master`, never approve or close PRs. Merging is done only by the owner.
- Outside these loops, local git is fine only when the owner asks for it
  (e.g. a local commit). Never rewrite history (`reset --hard`, `rebase`,
  `push --force`).
- The repository already exists locally with `origin` pointing to GitHub; do
  not run `git init` or change remotes.

## Current state

**See [TODO.md](TODO.md)** — it is the single source for what is done
(per version, with what it improved) and what comes next. Read it before
starting work and update it when you finish something; do not duplicate
that status here.

- Git repository exists: branch `master`, remote `origin` on GitHub. See the
  git rules above — agents never push.
- Local toolchain: Go 1.26 (darwin/arm64).

Try it:

```bash
go run ./cmd/mutatest -v testdata/calc/calc_test.go
```

Positional arguments are resolved in `internal/cli/args.go`: directories and
`*_test.go` files are mapped to their package, go commands run in the root of
the module containing them (so other modules such as `testdata/calc` work
from anywhere), and a test file restricts `-run` to the Test functions it
declares (intersected with a user-given `-run`).

Milestones and progress go into TODO.md, not into this file.

## Non-negotiable rules (invariants)

1. **Never modify original files.** Mutations go exclusively into temp files
   and are injected via `-overlay` (also the schema files of `-schemata`). There must be a test that verifies this
   (hash before/after the run).
2. **One mutant = exactly one change.** With `-schemata` a build holds many
   guarded mutants, but exactly one is active per run (`MUTATEST_MUTANT`).
3. **Byte-level patches** using token offsets (`token.FileSet`); never re-print
   the whole AST with `go/printer` (line numbers must stay stable). Schema
   guards are byte-level insertions too; every copied node text starts with
   a `/*line file:line:col*/` directive so positions stay the original ones.
4. **Overlay paths are always absolute.**
5. **The baseline must be green** before any mutants run.
6. **Every `go test` run uses `-count=1`** and a timeout; on timeout, kill the
   entire process group.
7. **Deterministic output:** mutants sorted by (file, offset, mutator ID),
   stable mutant IDs.
8. **Always clean up temp directories** (also on SIGINT/SIGTERM and when the
   output pipe closes — SIGPIPE is ignored, EPIPE cancels the run), except
   with `-keep`. go commands get `GOTMPDIR` inside the workspace, so their
   `go-build*` directories go with it.
9. `_test.go`, generated files, cgo files and code outside the main module are
   never mutated. **Dependencies are never touched**: only packages with
   `Module.Main == true` from `go list` qualify (stdlib, module cache,
   `vendor/` and `replace`d modules have `Main == false`). In a `go.work`
   workspace only the module containing the working directory of the go
   commands is mutated (`discover.selectModule`); with path arguments or
   `-tests` that is the root of the module containing the given
   directories/test files, so it is the module of the selected tests, not
   the directory mutatest was started in (B22).

## Code conventions

- Module path: `mutatest` (short on purpose, imports are `mutatest/internal/...`).
  Consequence: `go install github.com/...@latest` does not work; build from
  the checkout instead (`go build -o bin/mutatest ./cmd/mutatest`). `bin/` is
  build output and must not be committed.
- `cmd/mutatest/main.go` stays a one-liner calling `cli.Main`. Flags and
  output live in `internal/cli`, the orchestration in `internal/pipeline`.
- Mutators live in `internal/mutator/`: `binary.go` (operator swaps),
  `constbool.go`, `constnum.go`, `conditions.go` (negate-cond, if-err),
  `statements.go` (incdec, assign-op, remove-call), `returnzero.go`.
  A mutator gets a `*mutator.Context` (source, types, package, ancestor
  stack) and must only propose mutations that compile. Register new ones in
  `mutator.All()`, add table-driven cases to `mutator_test.go` (including
  cases that must produce no mutation), and update the README tables.
- Layout per IDEA.md §7: `cmd/mutatest`, `internal/{cli,pipeline,discover,coverage,mutator,mutant,schema,overlay,runner,report,gotest,testlog}`.
  All `go test` runs use `-json`; parse their output only via `internal/gotest`.
- Prefer the standard library. Allowed: `golang.org/x/tools`
  (e.g. `cover`, `go/packages`, `go/ast/astutil`). Any other dependency needs
  a justification.
- Run external commands (`go list`, `go test`) via `exec.CommandContext`,
  never through a shell.
- Wrap errors with context: `fmt.Errorf("discover: %w", err)`.
- Code must be `gofmt`/`goimports` clean; `go vet ./...` must pass.
- New mutator = its own file in `internal/mutator/`, its own stable ID,
  table-driven tests (input snippet → expected mutations, including cases
  where **no** mutation may be produced, e.g. `+` on strings).
  Then add it to the table in IDEA.md §4.

## Tests

- Unit tests: table-driven, per package.
- End-to-end (`internal/pipeline/pipeline_test.go`): example modules under
  `testdata/` with deliberately weak tests whose surviving mutants are known.
  Each example has its **own `go.mod`** on purpose: it plays the role of a
  user's project. The go command ignores `testdata/` in `./...` patterns and
  `-coverpkg`, so without its own module the example would neither be found
  nor get coverage, and it would mix with mutatest's own packages.
- `go test -short ./...` skips the slow end-to-end tests in `internal/pipeline`.
- Commands:

```bash
go build ./...
```

```bash
go vet ./...
```

```bash
go test ./...
```

- Eventually the tool should be able to run on itself
  (`mutatest ./internal/...`) — a good acceptance test.

## How agents should work

- Small, self-contained steps along the roadmap. After each step, build,
  `go vet` and tests must be green.
- "Bugs & Problems" in TODO.md: an entry may be **deleted only when it is
  100 % certain that the problem is gone**. Until then:
  - the agent that fixes it marks it — heading suffix
    `— FIXED (unverified)` — keeps the whole entry and adds **Done:** (what
    exactly was changed: files, tests, effect) and **To verify:** (what must
    be checked to be 100 % sure: commands, cases, edge cases, gaps the fix
    may not cover);
  - the 100 % check is done by a **separate agent**, never by the one that
    wrote the fix. Only that agent may delete the entry, after running the
    **To verify** checks itself; otherwise it adds its findings and the
    entry stays;
  - **To verify is not the primary source of truth.** It was written by the
    agent that made the fix and can be incomplete, too weak or simply
    wrong (e.g. checks only the happy path, names a command that does not
    test the claim, or claims something is checked that is not). The
    verifying agent must first check the **To verify** list itself against
    the original **Problem** / **Evidence** and the actual diff, and then
    design its own independent way to prove the bug is gone (reproduce the
    original failure on the old behaviour where possible, write additional
    cases or a throwaway test, try edge cases the fix did not mention).
    Passing only the listed checks is not enough to delete an entry;
  - if the bug is **not** (or only partly) gone, the verifier replaces
    `— FIXED (unverified)` in the heading with `— FIX NOT WORKING` and adds
    a **Verification (<date>):** bullet that describes **what exactly was
    wrong with the fix**: which case still fails or was never covered, why
    (wrong assumption, missed code path, incomplete change, misleading
    **To verify**), the exact command/input and its actual vs expected
    result, with file:line evidence. "Does not work" alone is not enough —
    the next agent must be able to start from this description;
  - **Verification never changes code (owner's rule).** A task "check
    whether bugs are fixed" may only check and update documentation
    (TODO.md, README.md, CLAUDE.md, IDEA.md, DECISIONS.md). It must not edit code, tests
    or `testdata/`, not even to fix what it found; throwaway tests go into a
    copy outside the repository. Fixing is a separate task that the owner
    starts explicitly;
  - B-numbers are never reused. Details are in TODO.md.
- To fix TODO.md bugs automatically, use the project skill
  `/bugfix-loop` (`.claude/skills/bugfix-loop/SKILL.md`) with the agents
  `bugfix-fixer`, `bugfix-verifier` (read-only) and `bugfix-decider` in
  `.claude/agents/`: one bug per round, German briefs, clean working tree
  before a round, the orchestrator runs the gate itself. Read a single
  entry with `.claude/skills/bugfix-loop/loop.sh entry <Bxx>` instead of
  loading all of TODO.md.
- To implement a planned roadmap item of TODO.md automatically (e.g.
  `v0.5-2`), use `/feature-loop` (`.claude/skills/feature-loop/SKILL.md`)
  with the agents `feature-implementer`, `feature-reviewer` (read-only) and
  `feature-recorder`: the recorder deletes a fully accepted item (and adds
  it to "Done"), and turns every finding or doubt of the reviewer into a
  new bug entry. One loop per checkout; run the two loops in parallel only
  in separate worktrees.
- Don't silently decide open design questions: record the decision and its
  rationale briefly in DECISIONS.md.
- Known `-overlay` limitations (cgo, `//go:embed`, `go.mod`) are described in
  IDEA.md §2. Don't try to work around them without documenting it.
- Communicate with the user in the language of the user's input (reply in
  the language the user wrote in). Code, identifiers and code comments in
  English.

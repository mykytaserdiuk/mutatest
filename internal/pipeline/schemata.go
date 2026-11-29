package pipeline

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"mutatest/internal/coverage"
	"mutatest/internal/gotest"
	"mutatest/internal/mutant"
	"mutatest/internal/runner"
	"mutatest/internal/schema"
	"mutatest/internal/testlog"
)

// schemata is the state of a run with mutant schemata (Config.Schemata):
// one overlay with the schema of every package, compiled once (the go
// build cache keeps it), and the mutants that run against it.
type schemata struct {
	overlay  string          // overlay JSON of all schema files
	switched map[string]bool // mutant IDs switched at run time
	timeouts timeoutPolicy   // based on the baseline with the schema build
}

// prepareSchemata builds the schema of every package with runnable mutants
// and runs the selected tests once against it with no mutant active. That
// run compiles the schema build into the go build cache, must be green and
// provides the test times for the automatic timeout. Packages whose schema
// does not build or whose tests fail with it fall back to per-mutant
// overlays. s.schema stays nil if no mutant can be switched.
func (s *session) prepareSchemata(ctx context.Context, rc runner.Config) error {
	byPkg := make(map[string][]mutant.Mutant)
	total := 0
	for _, m := range s.mutants {
		if _, hit := s.cached(m); m.Covered && !m.Ignored && !hit && len(s.res.Affected(m.Pkg)) > 0 {
			byPkg[m.Pkg] = append(byPkg[m.Pkg], m)
			total++
		}
	}
	if total == 0 {
		return nil
	}
	s.cfg.logf("building mutant schemata…")
	plans := make(map[string]*schema.Plan)
	reasons := make(map[string]int)
	for _, pkg := range slices.Sorted(maps.Keys(byPkg)) {
		p, err := schema.Build(s.res, s.res.Packages[pkg], byPkg[pkg], s.sources)
		if err != nil {
			return fmt.Errorf("pipeline: %w", err)
		}
		for _, r := range p.Fallback {
			reasons[r]++
		}
		if len(p.Switched) > 0 {
			plans[pkg] = p
		}
	}

	for len(plans) > 0 {
		files := make(map[string][]byte)
		var pkgs []string
		seen := make(map[string]bool)
		for pkg, p := range plans {
			maps.Copy(files, p.Files)
			files[p.Helper] = p.HelperSrc
			for _, t := range s.res.Affected(pkg) {
				if !seen[t] {
					seen[t] = true
					pkgs = append(pkgs, t)
				}
			}
		}
		sort.Strings(pkgs)
		path, err := s.ws.PrepareFiles("schema", files)
		if err != nil {
			return err
		}
		s.cfg.logf("running baseline tests with the schema build (%d packages)…", len(plans))
		test := s.cfg.BaseTimeout
		if test <= 0 {
			test = coverage.DefaultBaselineTimeout
		}
		brc := rc
		brc.Env = append(slices.Clone(rc.Env), schema.EnvVar+"=")
		out, err := runner.Run(ctx, brc, path, pkgs, runner.Limit{Test: test, Kill: 2 * test})
		if err != nil {
			return err
		}
		if s.logDir != "" {
			if err := testlog.Write(filepath.Join(s.logDir, "baseline-schemata"), out.Events); err != nil {
				return err
			}
		}
		if out.Status == runner.Survived || out.Status == runner.NoTests {
			s.schema = &schemata{overlay: path, switched: make(map[string]bool), timeouts: s.timeouts}
			for _, p := range plans {
				maps.Copy(s.schema.switched, p.Switched)
			}
			s.schema.timeouts.pkgTime = maxTimes(s.timeouts.pkgTime, gotest.PackageTimes(out.Events))
			s.schema.timeouts.testTime = maxTestTimes(s.timeouts.testTime, gotest.TestTimes(out.Events))
			break
		}
		drop := failedSchemaPackages(out.Events, plans, s.res.Affected)
		s.cfg.logf("warning: the baseline fails with the schema build (%s); per-mutant overlays for %s", schemaFailure(out.Events), strings.Join(drop, ", "))
		for _, pkg := range drop {
			reasons["schema build or its baseline fails"] += len(plans[pkg].Switched)
			delete(plans, pkg)
		}
	}

	switched := 0
	if s.schema != nil {
		switched = len(s.schema.switched)
	}
	var why []string
	for _, r := range slices.Sorted(maps.Keys(reasons)) {
		why = append(why, fmt.Sprintf("%s: %d", r, reasons[r]))
	}
	msg := fmt.Sprintf("schemata: %d of %d mutants switched at run time in %d packages", switched, total, len(plans))
	if len(why) > 0 {
		msg += fmt.Sprintf("; %d with per-mutant overlays (%s)", total-switched, strings.Join(why, ", "))
	}
	s.cfg.logf("%s", msg)
	return nil
}

// schemaFailure describes why the baseline with the schema build failed:
// the first package that does not build, else the first failing test, else
// the first failing package (B33).
func schemaFailure(evs []gotest.Event) string {
	var test, pkg string
	for _, ev := range evs {
		switch {
		case ev.Action == "build-fail":
			p := ev.ImportPath
			if i := strings.Index(p, " ["); i >= 0 {
				p = p[:i]
			}
			return "build of " + p + " fails"
		case ev.Action == "fail" && ev.Test != "" && test == "":
			test = ev.Package + "." + ev.Test
		case ev.Action == "fail" && ev.Test == "" && pkg == "":
			pkg = ev.Package
		}
	}
	switch {
	case test != "":
		return "first failing test: " + test
	case pkg != "":
		return "failing package: " + pkg
	}
	return "cause unknown, see the baseline-schemata log with -log-out"
}

// failedSchemaPackages returns the schema packages to drop after a failed
// baseline with the schema build: those that failed to build, else those
// linked into a failing test package, else all.
func failedSchemaPackages(evs []gotest.Event, plans map[string]*schema.Plan, affected func(string) []string) []string {
	built := make(map[string]bool)
	failed := make(map[string]bool)
	for _, ev := range evs {
		switch {
		case ev.Action == "build-fail" || ev.Action == "build-output":
			p := ev.ImportPath
			if i := strings.Index(p, " ["); i >= 0 {
				p = p[:i]
			}
			if ev.Action == "build-fail" || strings.Contains(ev.Output, "error") {
				built[p] = true
			}
		case ev.Action == "fail" && ev.Test == "" && ev.Package != "":
			failed[ev.Package] = true
		}
	}
	var drop []string
	for pkg := range plans {
		if built[pkg] {
			drop = append(drop, pkg)
		}
	}
	if len(drop) == 0 {
		for pkg := range plans {
			if slices.ContainsFunc(affected(pkg), func(t string) bool { return failed[t] }) {
				drop = append(drop, pkg)
			}
		}
	}
	if len(drop) == 0 {
		drop = slices.Collect(maps.Keys(plans))
	}
	sort.Strings(drop)
	return drop
}

func maxTimes(a, b map[string]time.Duration) map[string]time.Duration {
	out := maps.Clone(a)
	if out == nil {
		out = make(map[string]time.Duration)
	}
	for k, v := range b {
		out[k] = max(out[k], v)
	}
	return out
}

func maxTestTimes(a, b map[string]map[string]time.Duration) map[string]map[string]time.Duration {
	out := make(map[string]map[string]time.Duration, len(a))
	for k, v := range a {
		out[k] = maps.Clone(v)
	}
	for k, v := range b {
		out[k] = maxTimes(out[k], v)
	}
	return out
}

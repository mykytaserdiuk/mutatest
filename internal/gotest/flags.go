package gotest

import (
	"fmt"
	"slices"
	"strings"
)

// Flags are the go test flags a user passes through after a standalone
// "--" on the mutatest command line, sorted by where they must go:
//
//   - Build: go build flags (-tags, -race, -ldflags, …). They go to every go
//     test call, also to `go test -c` of the per-test coverage.
//   - List: the build flags that change which files a package has or how it
//     is compiled; they also go to go list, so discovery and type checking
//     see the same files as the tests (listFlags).
//   - Test: flags go test forwards to the test binary (-short, -cpu,
//     -shuffle, …), in "-name=value" form.
//   - Binary: flags go test does not know (the test binary's own flags) and
//     everything after -args; they go after the package list.
//
// All flags are stored as single "-name=value" tokens (bool flags given
// without a value as "-name"), so their order relative to the package list
// cannot change their meaning.
type Flags struct {
	Raw    []string // as given after "--"
	Build  []string
	List   []string
	Test   []string
	Binary []string
}

// flagKind describes a flag known to go test.
type flagKind int

const (
	kindBuild flagKind = iota + 1
	kindTest           // forwarded to the test binary as -test.name
)

type flagInfo struct {
	kind   flagKind
	isBool bool
}

// knownFlags are the flags of `go test` (go 1.26: cmd/go/internal/test
// testflag.go and work.AddBuildFlags), except the ones mutatest rejects.
var knownFlags = map[string]flagInfo{
	// build flags
	"a":             {kindBuild, true},
	"asan":          {kindBuild, true},
	"asmflags":      {kindBuild, false},
	"buildmode":     {kindBuild, false},
	"buildvcs":      {kindBuild, true},
	"compiler":      {kindBuild, false},
	"gccgoflags":    {kindBuild, false},
	"gcflags":       {kindBuild, false},
	"installsuffix": {kindBuild, false},
	"ldflags":       {kindBuild, false},
	"linkshared":    {kindBuild, true},
	"mod":           {kindBuild, false},
	"modcacherw":    {kindBuild, true},
	"modfile":       {kindBuild, false},
	"msan":          {kindBuild, true},
	"p":             {kindBuild, false},
	"pgo":           {kindBuild, false},
	"pkgdir":        {kindBuild, false},
	"race":          {kindBuild, true},
	"tags":          {kindBuild, false},
	"toolexec":      {kindBuild, false},
	"trimpath":      {kindBuild, true},
	"work":          {kindBuild, true},
	"x":             {kindBuild, true},
	// test flags forwarded to the test binary
	"benchmem":             {kindTest, true},
	"benchtime":            {kindTest, false},
	"blockprofilerate":     {kindTest, false},
	"cpu":                  {kindTest, false},
	"failfast":             {kindTest, true},
	"fullpath":             {kindTest, true},
	"fuzzminimizetime":     {kindTest, false},
	"fuzztime":             {kindTest, false},
	"memprofilerate":       {kindTest, false},
	"mutexprofilefraction": {kindTest, false},
	"parallel":             {kindTest, false},
	"short":                {kindTest, true},
	"shuffle":              {kindTest, false},
}

// listFlags are the build flags that also go to go list: they select files
// (build constraints: -tags, -race/-msan/-asan add the race/msan/asan tags),
// change the module graph (-mod, -modfile) or the compiled export data that
// type checking reads (-gcflags, -ldflags, -asmflags, -trimpath, -pgo,
// -buildvcs). See DECISIONS.md.
var listFlags = map[string]bool{
	"tags": true, "gcflags": true, "ldflags": true, "asmflags": true,
	"mod": true, "modfile": true, "race": true, "msan": true, "asan": true,
	"trimpath": true, "pgo": true, "buildvcs": true,
}

// rejectedFlags are controlled by mutatest itself; the value says why or
// what to use instead.
var rejectedFlags = map[string]string{
	"count":        "mutatest always runs with -count=1",
	"json":         "mutatest parses go test -json itself",
	"overlay":      "mutatest injects the mutants with its own -overlay",
	"timeout":      "use mutatest's -timeout, -timeout-factor or -baseline-timeout",
	"cover":        "mutatest records coverage itself",
	"covermode":    "mutatest records coverage itself",
	"coverpkg":     "mutatest records coverage itself",
	"coverprofile": "mutatest records coverage itself",
	"c":            "mutatest builds test binaries itself",
	"o":            "mutatest builds test binaries itself",
	"exec":         "mutatest runs the test binaries itself",
	"run":          "use mutatest's -run",
	"skip":         "use mutatest's -skip",
	"v":            "use mutatest's -v; test output is kept with -log-out",
	"list":         "mutatest lists the tests itself",
	"fuzz":         "fuzzing is not supported",
	"bench":        "benchmarks are not supported",
	"vet":          "mutatest controls go vet (off for mutants)",
	"n":            "go test -n runs no tests",
	"C":            "use mutatest's -C",
	"cpuprofile":   "profiles are written per package and would be overwritten by parallel runs",
	"memprofile":   "profiles are written per package and would be overwritten by parallel runs",
	"blockprofile": "profiles are written per package and would be overwritten by parallel runs",
	"mutexprofile": "profiles are written per package and would be overwritten by parallel runs",
	"trace":        "traces are written per package and would be overwritten by parallel runs",
	"outputdir":    "profiles are not supported (see -cpuprofile)",
	"artifacts":    "test artifacts are written per package and would be overwritten by parallel runs",
}

// RejectedFlags returns the sorted names of the go test flags that may not
// be passed through.
func RejectedFlags() []string {
	var names []string
	for n := range rejectedFlags {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// ParseFlags sorts the pass-through arguments into Flags. It rejects flags
// mutatest controls itself (also in their -test.name form, before and after
// -args), bare arguments before -args (packages belong before "--"),
// a second "--" and flags missing their value.
func ParseFlags(args []string) (Flags, error) {
	f := Flags{Raw: slices.Clone(args)}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return f, fmt.Errorf("a second -- after the go test flags; use -args to pass arguments to the test binary")
		}
		name, value, hasValue, ok := splitFlag(arg)
		if !ok {
			return f, fmt.Errorf("unexpected argument %q after --: packages go before --, test binary arguments after -args", arg)
		}
		if name == "args" {
			for _, a := range args[i+1:] {
				if err := checkBinaryArg(a); err != nil {
					return f, err
				}
			}
			f.Binary = append(f.Binary, args[i+1:]...)
			return f, nil
		}
		short := strings.TrimPrefix(name, "test.")
		if why, bad := rejectedFlags[short]; bad {
			return f, fmt.Errorf("go test flag %s cannot be passed through: %s", arg, why)
		}
		if why, bad := rejectedFlags[name]; bad {
			return f, fmt.Errorf("go test flag %s cannot be passed through: %s", arg, why)
		}
		info, known := knownFlags[name]
		if !known && short != name {
			// go test accepts -test.name for the flags it forwards.
			if ti, ok := knownFlags[short]; ok && ti.kind == kindTest {
				info, known, name = ti, true, short
			}
		}
		if !known {
			// An unknown flag belongs to the test binary. Like go test,
			// take a following non-flag argument as its value.
			f.Binary = append(f.Binary, arg)
			if !hasValue && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				f.Binary = append(f.Binary, args[i])
			}
			continue
		}
		if !hasValue && !info.isBool {
			if i+1 >= len(args) {
				return f, fmt.Errorf("go test flag %s needs a value", arg)
			}
			i++
			value, hasValue = args[i], true
		}
		tok := "-" + name
		if hasValue {
			tok += "=" + value
		}
		switch info.kind {
		case kindBuild:
			f.Build = append(f.Build, tok)
			if listFlags[name] {
				f.List = append(f.List, tok)
			}
		case kindTest:
			f.Test = append(f.Test, tok)
		}
	}
	return f, nil
}

// checkBinaryArg rejects -test.name flags mutatest controls after -args;
// other arguments belong to the test binary and are passed unchecked.
func checkBinaryArg(arg string) error {
	name, _, _, ok := splitFlag(arg)
	if !ok || !strings.HasPrefix(name, "test.") {
		return nil
	}
	if why, bad := rejectedFlags[strings.TrimPrefix(name, "test.")]; bad {
		return fmt.Errorf("test binary flag %s after -args cannot be passed through: %s", arg, why)
	}
	return nil
}

// splitFlag splits "-name", "--name", "-name=value" or "--name=value". ok is
// false for arguments that are not flags ("x", "-", "---x", "-=x").
func splitFlag(arg string) (name, value string, hasValue, ok bool) {
	s, found := strings.CutPrefix(arg, "-")
	if !found {
		return "", "", false, false
	}
	s = strings.TrimPrefix(s, "-")
	if s == "" || s[0] == '-' || s[0] == '=' {
		return "", "", false, false
	}
	name, value, hasValue = strings.Cut(s, "=")
	return name, value, hasValue, true
}

// HasBuildFlag reports whether a build flag with this name was passed.
func (f Flags) HasBuildFlag(name string) bool {
	for _, tok := range f.Build {
		n, _, _, _ := splitFlag(tok)
		if n == name {
			return true
		}
	}
	return false
}

// GoTestArgs returns the pass-through arguments of a go test run: before
// goes after mutatest's own flags and before the package list, after
// follows the package list.
func (f Flags) GoTestArgs() (before, after []string) {
	before = append(slices.Clone(f.Build), f.Test...)
	if len(f.Binary) > 0 {
		after = append([]string{"-args"}, f.Binary...)
	}
	return before, after
}

// BinaryArgs returns the arguments for running a test binary directly (the
// per-test coverage runs): the test flags in their -test.name form, then
// the test binary's own arguments.
func (f Flags) BinaryArgs() []string {
	var out []string
	for _, tok := range f.Test {
		out = append(out, "-test."+strings.TrimPrefix(tok, "-"))
	}
	return append(out, f.Binary...)
}

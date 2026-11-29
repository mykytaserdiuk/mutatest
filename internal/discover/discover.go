// Package discover inspects the packages under test using `go list`.
package discover

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Package is a package of the main module whose files may be mutated.
type Package struct {
	ImportPath string
	Name       string
	Dir        string
	GoFiles    []string // absolute paths of the non-test Go files
	CgoFiles   []string // absolute paths of the files that import "C"
	ImportMap  map[string]string
}

// Result is the outcome of package discovery.
type Result struct {
	ModulePath string
	ModuleDir  string
	GoVersion  string              // the module's go directive, e.g. "1.27.4"
	Packages   map[string]*Package // main-module packages by import path

	exports map[string]string          // import path -> export data file
	tests   map[string]map[string]bool // package with tests -> packages linked into its test binary
}

type listPackage struct {
	ImportPath string
	Name       string
	Dir        string
	ForTest    string
	Standard   bool
	GoFiles    []string
	CgoFiles   []string
	Export     string
	ImportMap  map[string]string
	Deps       []string
	Module     *struct {
		Path      string
		Main      bool
		Dir       string
		GoVersion string
	}
	Error *struct {
		Err string
	}
}

// Load runs `go list` in dir for the given package patterns. It also builds
// export data for every package, which is used later for type-checking.
func Load(ctx context.Context, dir, tags string, patterns []string) (*Result, error) {
	return LoadEnv(ctx, dir, tags, patterns, nil)
}

// LoadEnv is Load with extra environment variables (KEY=value) for go list.
func LoadEnv(ctx context.Context, dir, tags string, patterns, env []string) (*Result, error) {
	return LoadFlags(ctx, dir, tags, nil, patterns, env)
}

// LoadFlags is LoadEnv with extra build flags for go list (the pass-through
// build flags that change the files or the build, gotest.Flags.List), put
// before the patterns.
func LoadFlags(ctx context.Context, dir, tags string, flags, patterns, env []string) (*Result, error) {
	args := []string{"list", "-e", "-json", "-deps", "-test", "-export"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	args = append(args, flags...)
	args = append(args, patterns...)

	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("discover: go list: %w\n%s", err, stderr.String())
	}
	return parse(&stdout, dir)
}

type mainModule struct {
	path, dir, goVersion string
	pkgs                 []*Package
}

// selectModule returns the main module whose directory contains dir (the
// innermost one if modules are nested), or nil.
func selectModule(mains map[string]*mainModule, dir string) *mainModule {
	target := resolve(dir)
	var best *mainModule
	for modDir, mod := range mains {
		rel, err := filepath.Rel(resolve(modDir), target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if best == nil || len(modDir) > len(best.dir) {
			best = mod
		}
	}
	return best
}

// resolve returns path with symlinks resolved (e.g. /var -> /private/var on
// macOS), or path itself if that fails.
func resolve(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return filepath.Clean(path)
}

func parse(r io.Reader, dir string) (*Result, error) {
	res := &Result{
		Packages: make(map[string]*Package),
		exports:  make(map[string]string),
		tests:    make(map[string]map[string]bool),
	}
	mains := make(map[string]*mainModule) // module dir -> module
	dec := json.NewDecoder(r)
	for {
		var lp listPackage
		if err := dec.Decode(&lp); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("discover: decode go list output: %w", err)
		}
		if lp.Error != nil {
			return nil, fmt.Errorf("discover: package %s: %s", lp.ImportPath, lp.Error.Err)
		}

		// Test variants ("p [p.test]", "p_test [p.test]") describe what is
		// linked into the test binary of lp.ForTest.
		if lp.ForTest != "" {
			deps := res.tests[lp.ForTest]
			if deps == nil {
				deps = make(map[string]bool)
				res.tests[lp.ForTest] = deps
			}
			deps[lp.ForTest] = true
			for _, d := range lp.Deps {
				deps[stripVariant(d)] = true
			}
			continue
		}
		// The generated test main package ("p.test").
		if lp.Name == "main" && strings.HasSuffix(lp.ImportPath, ".test") {
			continue
		}

		if lp.Export != "" {
			res.exports[lp.ImportPath] = lp.Export
		}
		// Standard library, dependencies, vendored code and `replace`d
		// modules all have Main == false and are never mutated.
		if lp.Standard || lp.Module == nil || !lp.Module.Main {
			continue
		}
		mod := mains[lp.Module.Dir]
		if mod == nil {
			mod = &mainModule{path: lp.Module.Path, dir: lp.Module.Dir, goVersion: lp.Module.GoVersion}
			mains[lp.Module.Dir] = mod
		}
		mod.pkgs = append(mod.pkgs, &Package{
			ImportPath: lp.ImportPath,
			Name:       lp.Name,
			Dir:        lp.Dir,
			GoFiles:    absAll(lp.Dir, lp.GoFiles),
			CgoFiles:   absAll(lp.Dir, lp.CgoFiles),
			ImportMap:  lp.ImportMap,
		})
	}

	// In a go.work workspace several modules are "main". Only the one that
	// contains dir is mutated; the others are treated like dependencies.
	mod := selectModule(mains, dir)
	if mod == nil {
		return nil, fmt.Errorf("discover: no package of the module containing %s matched", dir)
	}
	res.ModulePath, res.ModuleDir, res.GoVersion = mod.path, mod.dir, mod.goVersion
	for _, p := range mod.pkgs {
		res.Packages[p.ImportPath] = p
	}
	return res, nil
}

// SortedPackages returns the main-module packages ordered by import path.
func (r *Result) SortedPackages() []*Package {
	paths := make([]string, 0, len(r.Packages))
	for p := range r.Packages {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := make([]*Package, len(paths))
	for i, p := range paths {
		out[i] = r.Packages[p]
	}
	return out
}

// Affected returns the packages whose test binaries link pkg, i.e. the
// packages whose tests have to run when pkg is mutated. The result is sorted.
func (r *Result) Affected(pkg string) []string {
	var out []string
	for root, deps := range r.tests {
		if deps[pkg] {
			out = append(out, root)
		}
	}
	sort.Strings(out)
	return out
}

// TestPackages returns the packages that have a test binary (test files),
// sorted.
func (r *Result) TestPackages() []string {
	out := make([]string, 0, len(r.tests))
	for root := range r.tests {
		out = append(out, root)
	}
	sort.Strings(out)
	return out
}

// Lookup returns an export-data lookup function for type-checking pkg,
// suitable for importer.ForCompiler(fset, "gc", lookup).
func (r *Result) Lookup(pkg *Package) func(path string) (io.ReadCloser, error) {
	return func(path string) (io.ReadCloser, error) {
		if mapped, ok := pkg.ImportMap[path]; ok {
			path = mapped
		}
		file, ok := r.exports[path]
		if !ok {
			return nil, fmt.Errorf("discover: no export data for %q", path)
		}
		return os.Open(file)
	}
}

func stripVariant(importPath string) string {
	if i := strings.Index(importPath, " ["); i >= 0 {
		return importPath[:i]
	}
	return importPath
}

func absAll(dir string, files []string) []string {
	if len(files) == 0 {
		return nil
	}
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = filepath.Join(dir, f)
	}
	return out
}

// Package mutant turns mutator proposals into concrete, deterministic mutants.
package mutant

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"mutatest/internal/coverage"
	"mutatest/internal/discover"
	"mutatest/internal/mutator"
)

// Mutant is one change to one file.
type Mutant struct {
	ID          string // stable hash of file, range, mutator and replacement
	File        string // absolute path
	RelFile     string // slash-separated path relative to the module root
	Pkg         string // import path
	Mutator     string
	Line, Col   int // 1-based position of the change
	Offset, End int // byte range replaced in the original file
	Original    string
	Replacement string
	Before      string // shortened context before the change, e.g. "a < b"
	After       string // shortened context after the change, e.g. "a <= b"
	Covered     bool   // executed by the selected tests
	Ignored     bool   // suppressed by a //mutatest:ignore directive
}

// Apply returns a copy of src with the mutation applied.
func (m Mutant) Apply(src []byte) ([]byte, error) {
	if m.Offset < 0 || m.Offset > m.End || m.End > len(src) {
		return nil, fmt.Errorf("mutant %s: range [%d,%d) outside of %d-byte file", m.ID, m.Offset, m.End, len(src))
	}
	if got := string(src[m.Offset:m.End]); got != m.Original {
		return nil, fmt.Errorf("mutant %s: expected %q at offset %d, found %q (file changed?)", m.ID, m.Original, m.Offset, got)
	}
	out := make([]byte, 0, len(src)-(m.End-m.Offset)+len(m.Replacement))
	out = append(out, src[:m.Offset]...)
	out = append(out, m.Replacement...)
	return append(out, src[m.End:]...), nil
}

// Options configures Generate.
type Options struct {
	Mutators []mutator.Mutator
	Coverage *coverage.Profile // nil: every mutant counts as covered
	// Uncovered also generates mutants in code the selected tests never
	// execute (Covered == false). By default only executed code is mutated:
	// packages and files without executed code are not even analysed.
	Uncovered bool
	Warnf     func(format string, args ...any)
}

// executed reports whether the selected tests execute any code of file
// (a path of pkg). Without a coverage profile everything counts as executed.
func (o Options) executed(pkg *discover.Package, file string) bool {
	return o.Coverage == nil || o.Coverage.FileCovered(pkg.ImportPath+"/"+filepath.Base(file))
}

// skipFile reports whether file gets no mutants because no selected test
// executes it.
func (o Options) skipFile(pkg *discover.Package, file string) bool {
	return !o.Uncovered && !o.executed(pkg, file)
}

func (o Options) warnf(format string, args ...any) {
	if o.Warnf != nil {
		o.Warnf(format, args...)
	}
}

// Generate creates all mutants for the main-module packages in res, sorted
// by file, offset, mutator and replacement.
func Generate(res *discover.Result, opts Options) ([]Mutant, error) {
	var all []Mutant
	for _, pkg := range res.SortedPackages() {
		ms, err := generatePackage(res, pkg, opts)
		if err != nil {
			return nil, err
		}
		all = append(all, ms...)
	}
	sort.SliceStable(all, func(i, j int) bool { return less(all[i], all[j]) })
	return all, nil
}

// less orders mutants by file, offset, mutator and replacement.
func less(a, b Mutant) bool {
	if a.RelFile != b.RelFile {
		return a.RelFile < b.RelFile
	}
	if a.Offset != b.Offset {
		return a.Offset < b.Offset
	}
	if a.Mutator != b.Mutator {
		return a.Mutator < b.Mutator
	}
	return a.Replacement < b.Replacement
}

// dedup keeps one mutant per distinct mutated file content. Different
// mutators can produce the same file (const-num `return 5 → return 0` and
// return-zero, const-bool and return-zero on `return true`); identical
// files behave identically, so they must count only once in the score.
type dedup struct {
	src  []byte
	seen map[[sha256.Size]byte]int // hash of the mutated file -> index in out
}

func (d *dedup) add(out []Mutant, m Mutant) []Mutant {
	h := sha256.New()
	h.Write(d.src[:m.Offset])
	h.Write([]byte(m.Replacement))
	h.Write(d.src[m.End:])
	var key [sha256.Size]byte
	h.Sum(key[:0])

	i, ok := d.seen[key]
	if !ok {
		d.seen[key] = len(out)
		return append(out, m)
	}
	// Keep the first in report order. The behaviour counts as ignored if
	// any of the duplicates was ignored: it is the same behaviour.
	ignored := out[i].Ignored || m.Ignored
	if less(m, out[i]) {
		out[i] = m
	}
	out[i].Ignored = ignored
	return out
}

type fileCtx struct {
	fset     *token.FileSet
	src      []byte
	path     string
	rel      string
	pkg      string
	coverKey string
	cov      *coverage.Profile
}

func generatePackage(res *discover.Result, pkg *discover.Package, opts Options) ([]Mutant, error) {
	if len(pkg.GoFiles) == 0 {
		return nil, nil
	}
	if len(pkg.CgoFiles) > 0 {
		opts.warnf("skipping %s: cgo packages are not supported", pkg.ImportPath)
		return nil, nil
	}
	// A package whose code no selected test executes (e.g. one that is only
	// linked into the test binary) is not parsed or type-checked at all.
	if !slices.ContainsFunc(pkg.GoFiles, func(f string) bool { return !opts.skipFile(pkg, f) }) {
		return nil, nil
	}

	fset := token.NewFileSet()
	files := make([]*ast.File, 0, len(pkg.GoFiles))
	srcs := make([][]byte, 0, len(pkg.GoFiles))
	paths := make([]string, 0, len(pkg.GoFiles))
	unparsed := make(map[*ast.File]bool)
	for _, path := range pkg.GoFiles {
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("mutant: %w", err)
		}
		f, err := parser.ParseFile(fset, path, src, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			// The go command built and ran this file in the baseline, so a
			// parse error means mutatest's own go/parser is older than the
			// module's Go version. Such a file is never mutated; its partial
			// AST still helps type-checking the rest of the package.
			// Files the tests never execute would not be mutated anyway.
			if !opts.skipFile(pkg, path) {
				opts.warnf("cannot parse %s, its code is not mutated: %v", path, err)
			}
			if f == nil {
				continue
			}
			unparsed[f] = true
		}
		files = append(files, f)
		srcs = append(srcs, src)
		paths = append(paths, path)
	}

	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs:  make(map[*ast.Ident]types.Object),
		Uses:  make(map[*ast.Ident]types.Object),
	}
	var typeErr error
	conf := types.Config{
		Importer: safeImporter{importer.ForCompiler(fset, "gc", res.Lookup(pkg)).(types.ImporterFrom)},
		Error: func(err error) {
			if typeErr == nil {
				typeErr = err
			}
		},
	}
	tpkg, _ := conf.Check(pkg.ImportPath, fset, files, info) // errors are collected above
	if typeErr != nil {
		opts.warnf("type-checking %s: %v (mutations needing type information are skipped)", pkg.ImportPath, typeErr)
	}

	var out []Mutant
	for i, f := range files {
		if unparsed[f] || opts.skipFile(pkg, paths[i]) || ast.IsGenerated(f) {
			continue
		}
		ig := parseIgnores(fset, f, srcs[i])
		if ig.file {
			continue
		}
		path := paths[i]
		rel, err := filepath.Rel(res.ModuleDir, path)
		if err != nil {
			rel = path
		}
		fc := fileCtx{
			fset:     fset,
			src:      srcs[i],
			path:     path,
			rel:      filepath.ToSlash(rel),
			pkg:      pkg.ImportPath,
			coverKey: pkg.ImportPath + "/" + filepath.Base(path),
			cov:      opts.Coverage,
		}
		mc := &mutator.Context{Fset: fset, Src: srcs[i], Info: info, Pkg: tpkg}
		dd := &dedup{src: srcs[i], seen: make(map[[sha256.Size]byte]int)}
		mutator.Walk(f, mc, opts.Mutators, func(mu mutator.Mutator, mt mutator.Mutation) {
			m := fc.newMutant(mu.ID(), mt)
			if !m.Covered && !opts.Uncovered {
				return
			}
			m.Ignored = ig.match(m.Line, m.Mutator)
			out = dd.add(out, m)
		})
	}
	return out, nil
}

// safeImporter turns a panic of the export data reader into an error. The
// reader built into mutatest panics on export data written by a newer Go
// compiler ("export data version N is greater than maximum supported");
// that must only degrade type information, not crash the run.
type safeImporter struct{ imp types.ImporterFrom }

func (s safeImporter) Import(path string) (*types.Package, error) {
	return s.ImportFrom(path, "", 0)
}

func (s safeImporter) ImportFrom(path, dir string, mode types.ImportMode) (pkg *types.Package, err error) {
	defer func() {
		if r := recover(); r != nil {
			pkg, err = nil, fmt.Errorf("import %q: %v", path, r)
		}
	}()
	return s.imp.ImportFrom(path, dir, mode)
}

func (fc fileCtx) newMutant(mutatorID string, mt mutator.Mutation) Mutant {
	start := fc.fset.Position(mt.Start)
	end := fc.fset.Position(mt.End)
	cs, ce := start.Offset, end.Offset
	if mt.Context != nil {
		cs = fc.fset.Position(mt.Context.Pos()).Offset
		ce = fc.fset.Position(mt.Context.End()).Offset
	}
	src := fc.src
	before := string(src[cs:ce])
	after := string(src[cs:start.Offset]) + mt.Replacement + string(src[end.Offset:ce])

	m := Mutant{
		File:        fc.path,
		RelFile:     fc.rel,
		Pkg:         fc.pkg,
		Mutator:     mutatorID,
		Line:        start.Line,
		Col:         start.Column,
		Offset:      start.Offset,
		End:         end.Offset,
		Original:    string(src[start.Offset:end.Offset]),
		Replacement: mt.Replacement,
		Before:      Shorten(before),
		After:       Shorten(after),
		Covered:     fc.cov == nil || fc.cov.Covered(fc.coverKey, start.Line, start.Column),
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d\x00%s\x00%s", m.RelFile, m.Offset, m.End, m.Mutator, m.Replacement))
	m.ID = hex.EncodeToString(sum[:6])
	return m
}

const maxSnippet = 60

// Shorten collapses whitespace and truncates s for single-line reports.
func Shorten(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= maxSnippet {
		return s
	}
	r := []rune(s)
	return string(r[:maxSnippet-1]) + "…"
}

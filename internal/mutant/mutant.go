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
	"io"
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
	// Tested: executed in a test binary in which a test actually ran (see
	// Options.Tested). A passing run proves nothing for an untested mutant.
	Tested  bool
	Ignored bool // suppressed by a //mutatest:ignore directive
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
	// Tested is the coverage of only those test binaries in which a test
	// actually ran; nil: Coverage is used (every binary ran a test).
	Tested *coverage.Profile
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
//
// Identical bytes are not the only case: a constant return value can be
// zeroed by different texts (return-zero `return 0` vs const-num
// `return -0`, `int64(0)`, `(0)`, `0 * time.Second`). For mutations inside a
// constant return result the key therefore also includes the constant
// value of the mutated result (see semanticKey).
type dedup struct {
	src  []byte
	seen map[string]int // key -> index in out
}

func (d *dedup) add(out []Mutant, m Mutant, semKey string) []Mutant {
	h := sha256.New()
	h.Write(d.src[:m.Offset])
	h.Write([]byte(m.Replacement))
	h.Write(d.src[m.End:])
	keys := []string{"file:" + hex.EncodeToString(h.Sum(nil))}
	if semKey != "" {
		keys = append(keys, semKey)
	}

	i, ok := -1, false
	for _, k := range keys {
		if i, ok = d.seen[k]; ok {
			break
		}
	}
	if !ok {
		for _, k := range keys {
			d.seen[k] = len(out)
		}
		return append(out, m)
	}
	for _, k := range keys {
		if _, known := d.seen[k]; !known {
			d.seen[k] = i
		}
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

// generatedFiles reports which of paths carry a "Code generated … DO NOT
// EDIT." header. Only the comments up to the package clause are parsed; a
// file that cannot be read that far counts as not generated.
func generatedFiles(paths []string) map[string]bool {
	gen := make(map[string]bool)
	fset := token.NewFileSet()
	for _, path := range paths {
		f, err := parser.ParseFile(fset, path, nil, parser.PackageClauseOnly|parser.ParseComments)
		if err == nil && ast.IsGenerated(f) {
			gen[path] = true
		}
	}
	return gen
}

type fileCtx struct {
	fset     *token.FileSet
	src      []byte
	path     string
	rel      string
	pkg      string
	coverKey string
	tested   *coverage.Profile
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
	// Files that can get mutants: executed by a selected test (or
	// -uncovered) and not generated. A package without such a file (e.g. one
	// that is only linked into the test binary, or one of only generated
	// files whose init() runs in every test binary, B29) is not parsed or
	// type-checked at all.
	generated := generatedFiles(pkg.GoFiles)
	candidate := func(f string) bool { return !generated[f] && !opts.skipFile(pkg, f) }
	if !slices.ContainsFunc(pkg.GoFiles, candidate) {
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
			// Files the tests never execute and generated files would not
			// be mutated anyway.
			if candidate(path) {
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
		// Implicits lets return-zero treat the per-clause variables of a
		// type switch as one (mutator.Context.dropsLastUse).
		Implicits: make(map[ast.Node]types.Object),
	}
	// Only type errors in files that get mutants matter: errors inside a
	// skipped file (not executed, generated, or not parsable) do not take type
	// information away from the mutated files, so they are not reported.
	mutated := make(map[string]bool)
	for i, f := range files {
		if !unparsed[f] && candidate(paths[i]) {
			mutated[paths[i]] = true
		}
	}
	var typeErr error
	conf := types.Config{
		Importer: Importer(fset, res.Lookup(pkg)),
		Error: func(err error) {
			if te, ok := err.(types.Error); ok && !mutated[te.Fset.Position(te.Pos).Filename] {
				return
			}
			if typeErr == nil {
				typeErr = err
			}
		},
	}
	tpkg, _ := conf.Check(pkg.ImportPath, fset, files, info) // errors are collected above
	if typeErr != nil {
		opts.warnf("type-checking %s: %v (mutations that need the missing type information are skipped)", pkg.ImportPath, typeErr)
	}

	// Results no caller reads (B26) need every file of the package and the
	// names used by its in-package tests; if those cannot be read, the
	// analysis is off and such results are mutated as before.
	pkgFiles, testNames := files, inPackageTestNames(pkg)
	if testNames == nil || len(unparsed) > 0 {
		pkgFiles = nil
	}

	var out []Mutant
	for i, f := range files {
		if unparsed[f] || !candidate(paths[i]) || ast.IsGenerated(f) {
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
			tested:   opts.Tested,
		}
		mc := &mutator.Context{Fset: fset, Src: srcs[i], Info: info, Pkg: tpkg, Files: pkgFiles, TestNames: testNames}
		dd := &dedup{src: srcs[i], seen: make(map[string]int)}
		mutator.Walk(f, mc, opts.Mutators, func(mu mutator.Mutator, mt mutator.Mutation) {
			m := fc.newMutant(mu.ID(), mt)
			if !m.Covered && !opts.Uncovered {
				return
			}
			m.Ignored = ig.match(m.Line, m.Mutator)
			out = dd.add(out, m, semanticKey(fset, srcs[i], info, tpkg, mc.Stack, mt))
		})
	}
	return out, nil
}

// semanticKey identifies the behaviour of a mutation inside a constant
// return result: "ret@<start>:<end>=<value>" with the constant value the
// result has after the mutation. Two mutations of the same result with the
// same value are equivalent, whatever their text. It returns "" for every
// other mutation. stack holds the ancestors of the node that proposed mt.
func semanticKey(fset *token.FileSet, src []byte, info *types.Info, pkg *types.Package, stack []ast.Node, mt mutator.Mutation) string {
	if pkg == nil {
		return ""
	}
	ret, _ := mt.Context.(*ast.ReturnStmt) // return-zero passes the statement
	for i := len(stack) - 1; ret == nil && i >= 0; i-- {
		ret, _ = stack[i].(*ast.ReturnStmt)
	}
	if ret == nil {
		return ""
	}
	for _, res := range ret.Results {
		if mt.Start < res.Pos() || mt.End > res.End() {
			continue
		}
		if tv, ok := info.Types[res]; !ok || tv.Value == nil {
			return "" // not a constant result
		}
		rs, re := fset.Position(res.Pos()).Offset, fset.Position(res.End()).Offset
		ms, me := fset.Position(mt.Start).Offset, fset.Position(mt.End).Offset
		text := string(src[rs:ms]) + mt.Replacement + string(src[me:re])
		tv, err := types.Eval(fset, pkg, res.Pos(), text)
		if err != nil || tv.Value == nil {
			return ""
		}
		return fmt.Sprintf("ret@%d:%d=%s", rs, re, tv.Value.ExactString())
	}
	return ""
}

// Importer returns the importer used to type-check a main-module package:
// export data from lookup (discover.Result.Lookup), read by the gc export
// data reader, with its panics turned into errors (see safeImporter).
func Importer(fset *token.FileSet, lookup func(path string) (io.ReadCloser, error)) types.Importer {
	return safeImporter{importer.ForCompiler(fset, "gc", lookup).(types.ImporterFrom)}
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
	m.Tested = m.Covered
	if fc.tested != nil {
		m.Tested = fc.tested.Covered(fc.coverKey, start.Line, start.Column)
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

// inPackageTestNames returns the identifiers used in the *_test.go files of
// pkg's directory that belong to package pkg itself (not pkg_test), which
// may call unexported functions and check their results. Build constraints
// are ignored (more names only means fewer skipped mutants). It returns nil
// if a test file cannot be read or parsed.
func inPackageTestNames(pkg *discover.Package) map[string]bool {
	paths, err := filepath.Glob(filepath.Join(pkg.Dir, "*_test.go"))
	if err != nil {
		return nil
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, p := range paths {
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil
		}
		if f.Name.Name == pkg.Name {
			files = append(files, f)
		}
	}
	return mutator.TestNames(files)
}

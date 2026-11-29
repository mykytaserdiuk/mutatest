package pipeline

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mutatest/internal/cache"
	"mutatest/internal/mutant"
	"mutatest/internal/report"
	"mutatest/internal/runner"
)

// cacheFormat changes whenever the meaning of a cached result changes in a
// way the other key fields do not capture.
const cacheFormat = "mutatest-result-cache-1"

const (
	cacheMaxAge       = 30 * 24 * time.Hour // entries unused this long are removed
	cacheTrimInterval = 24 * time.Hour      // how often the cache is trimmed
)

// goEnvVars are the go env variables that are part of the cache key: the
// toolchain and everything that changes how code is built.
var goEnvVars = []string{
	"GOVERSION", "GOROOT", "GOOS", "GOARCH", "GOFLAGS", "GOEXPERIMENT", "GODEBUG",
	"GOAMD64", "GOARM", "GOARM64", "GO386", "GOMIPS", "GOMIPS64", "GOPPC64", "GORISCV64", "GOWASM",
	"CGO_ENABLED", "CC", "CXX", "CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS",
	"GOMOD", "GOWORK", "GOTOOLCHAIN",
}

// resultCache is the incremental result cache of one run (Config.CacheDir).
type resultCache struct {
	store   *cache.Cache
	global  cache.Key // everything but the mutant itself
	tree    cache.Key // the hashed files, again checked after the run
	root    string    // module root whose files are hashed
	locals  []string  // local replace/workspace directories, hashed too
	exclude []string  // the run's own output files and directories
	keys    map[string]cache.Key
	hits    map[string]report.Entry // by mutant ID
}

// openCache computes the inputs every mutant result depends on, before any
// go command builds or tests anything. Any problem disables the cache
// with a warning; the run itself goes on. nil means no cache.
func openCache(ctx context.Context, cfg Config, dir string) *resultCache {
	if cfg.CacheDir == "" {
		return nil
	}
	c, err := newResultCache(ctx, cfg, dir)
	if err != nil {
		if ctx.Err() == nil {
			cfg.logf("warning: result cache disabled: %v", err)
		}
		return nil
	}
	return c
}

func newResultCache(ctx context.Context, cfg Config, dir string) (*resultCache, error) {
	store, err := cache.Open(cfg.CacheDir)
	if err != nil {
		return nil, err
	}
	exe, err := executableKey()
	if err != nil {
		return nil, err
	}
	envJSON, err := goOutput(ctx, dir, append([]string{"env", "-json"}, goEnvVars...)...)
	if err != nil {
		return nil, err
	}
	gomod, err := goOutput(ctx, dir, "env", "GOMOD")
	if err != nil {
		return nil, err
	}
	mod := strings.TrimSpace(string(gomod))
	if mod == "" || mod == os.DevNull {
		return nil, fmt.Errorf("%s is not inside a module", dir)
	}
	c := &resultCache{store: store, root: filepath.Dir(mod), keys: make(map[string]cache.Key), hits: make(map[string]report.Entry)}
	c.exclude = append(c.exclude, cfg.Outputs...)
	if cfg.LogDir != "" {
		c.exclude = append(c.exclude, cfg.LogDir)
	}
	c.exclude = append(c.exclude, cfg.CacheDir)

	h := cache.NewHasher()
	h.AddString("format", cacheFormat)
	h.AddKey("executable", exe)
	h.Add("go env", envJSON)

	editJSON, err := goOutput(ctx, c.root, "mod", "edit", "-json")
	if err != nil {
		return nil, err
	}
	if c.locals, err = cache.LocalDirs(editJSON, c.root); err != nil {
		return nil, err
	}
	gowork, err := goOutput(ctx, dir, "env", "GOWORK")
	if err != nil {
		return nil, err
	}
	if work := strings.TrimSpace(string(gowork)); work != "" && work != "off" {
		workJSON, err := goOutput(ctx, dir, "work", "edit", "-json")
		if err != nil {
			return nil, err
		}
		dirs, err := cache.LocalDirs(workJSON, filepath.Dir(work))
		if err != nil {
			return nil, err
		}
		c.locals = append(c.locals, dirs...)
		for _, f := range []string{work, work + ".sum"} {
			data, err := os.ReadFile(f)
			if err != nil && !os.IsNotExist(err) {
				return nil, err
			}
			h.Add("workspace file "+f, data)
		}
	}

	if c.tree, err = c.hashTrees(); err != nil {
		return nil, err
	}
	h.AddKey("tree", c.tree)
	h.AddString("module root", c.root)
	h.AddString("dir", dir)
	h.AddString("patterns", strings.Join(cfg.Patterns, "\x00"))
	h.AddString("tags", cfg.Tags)
	h.AddString("run", cfg.Run)
	h.AddString("skip", cfg.Skip)
	h.AddString("timeout", cfg.Timeout.String())
	h.AddString("timeout-factor", strconv.FormatFloat(effectiveFactor(cfg), 'g', -1, 64))
	h.AddString("per-test", strconv.FormatBool(cfg.PerTest))
	h.AddString("schemata", strconv.FormatBool(cfg.Schemata))
	c.global = h.Key()
	return c, nil
}

// hashTrees hashes the module tree and every local directory it uses.
func (c *resultCache) hashTrees() (cache.Key, error) {
	h := cache.NewHasher()
	for _, root := range append([]string{c.root}, c.locals...) {
		if _, err := os.Stat(root); err != nil {
			h.AddString("missing "+root, err.Error())
			continue
		}
		k, _, err := cache.HashTree(root, c.exclude)
		if err != nil {
			return cache.Key{}, err
		}
		h.AddKey(root, k)
	}
	return h.Key(), nil
}

// key is the cache key of one mutant: the run's inputs plus the change.
func (c *resultCache) key(m mutant.Mutant) cache.Key {
	h := cache.NewHasher()
	h.AddKey("global", c.global)
	h.AddString("id", m.ID)
	h.AddString("file", m.RelFile)
	h.AddString("pkg", m.Pkg)
	h.AddString("mutator", m.Mutator)
	h.AddString("range", fmt.Sprintf("%d %d", m.Offset, m.End))
	h.AddString("original", m.Original)
	h.AddString("replacement", m.Replacement)
	h.AddString("tested", strconv.FormatBool(m.Tested))
	return h.Key()
}

// cacheable reports whether a status comes from a test run and is stored.
func cacheable(s runner.Status) bool {
	switch s {
	case runner.Killed, runner.Survived, runner.Timeout, runner.CompileError, runner.NoTests:
		return true
	}
	return false
}

// lookupCache finds the cached results of the mutants that would run.
// Their results are reused; the other mutants run as usual.
func (s *session) lookupCache() {
	c := s.cache
	if s.res.ModuleDir != "" && !samePath(s.res.ModuleDir, c.root) {
		s.cfg.logf("warning: result cache disabled: tested module %s is not the module %s whose files were hashed", s.res.ModuleDir, c.root)
		s.cache = nil
		return
	}
	runnable := 0
	for _, m := range s.mutants {
		if !m.Covered || m.Ignored || len(s.res.Affected(m.Pkg)) == 0 {
			continue
		}
		runnable++
		k := c.key(m)
		c.keys[m.ID] = k
		r, ok := c.store.Get(k)
		if !ok {
			continue
		}
		st, ok := runner.ParseStatus(r.Status)
		if !ok || !cacheable(st) {
			continue
		}
		c.hits[m.ID] = report.Entry{Mutant: m, Status: st, Duration: time.Duration(r.DurationMS) * time.Millisecond, Cached: true}
	}
	s.cfg.logf("result cache: %d of %d mutants to run have a cached result (%s; -no-cache to bypass)", len(c.hits), runnable, c.store.Dir())
}

// samePath reports whether a and b name the same directory (symbolic links
// such as macOS's /var -> /private/var resolved).
func samePath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// cached returns the cached entry of m, if any.
func (s *session) cached(m mutant.Mutant) (report.Entry, bool) {
	if s.cache == nil {
		return report.Entry{}, false
	}
	e, ok := s.cache.hits[m.ID]
	return e, ok
}

// storeCache stores the results of the mutants that ran (also after an
// interrupted run), unless a hashed file changed while they ran: then the
// results may belong to neither version of the code.
func (s *session) storeCache(entries []report.Entry) {
	c := s.cache
	if c == nil {
		return
	}
	var todo []report.Entry
	for _, e := range entries {
		if _, ok := c.keys[e.Mutant.ID]; ok && !e.Cached && cacheable(e.Status) {
			todo = append(todo, e)
		}
	}
	if len(todo) > 0 {
		now, err := c.hashTrees()
		switch {
		case err != nil:
			s.cfg.logf("warning: result cache: %v; results not stored", err)
			return
		case now != c.tree:
			s.cfg.logf("warning: result cache: files of the module changed during the run; results not stored")
			return
		}
		for _, e := range todo {
			r := cache.Result{Status: e.Status.String(), DurationMS: e.Duration.Milliseconds()}
			if err := c.store.Put(c.keys[e.Mutant.ID], r); err != nil {
				s.cfg.logf("warning: result cache: %v", err)
				return
			}
		}
		s.cfg.logf("result cache: stored %d results", len(todo))
	}
	if _, err := c.store.Trim(time.Now(), cacheMaxAge, cacheTrimInterval); err != nil {
		s.cfg.logf("warning: result cache: %v", err)
	}
}

// executableKey hashes the running mutatest binary: a new build may
// classify or select differently, so its results start a new cache.
func executableKey() (cache.Key, error) {
	exe, err := os.Executable()
	if err != nil {
		return cache.Key{}, err
	}
	f, err := os.Open(exe)
	if err != nil {
		return cache.Key{}, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return cache.Key{}, err
	}
	var k cache.Key
	copy(k[:], h.Sum(nil))
	return k, nil
}

// goOutput runs a go command in dir and returns its standard output.
func goOutput(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// effectiveFactor is the automatic timeout factor the run uses.
func effectiveFactor(cfg Config) float64 {
	if cfg.TimeoutFactor <= 0 {
		return defaultTimeoutFactor
	}
	return cfg.TimeoutFactor
}

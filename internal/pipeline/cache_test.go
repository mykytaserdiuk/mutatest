package pipeline

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mutatest/internal/cache"
	"mutatest/internal/mutant"
	"mutatest/internal/report"
	"mutatest/internal/runner"
)

// TestResultCache runs a copy of testdata/calc repeatedly with one cache:
// an unchanged module reuses every result, a changed test file or a
// changed flag runs everything again, a file outside the hashed inputs
// does not, and the original files stay untouched.
func TestResultCache(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test runs go test once per mutant")
	}
	orig := calcDir(t)
	before := hashTree(t, orig)
	dir := filepath.Join(t.TempDir(), "calc")
	if err := os.CopyFS(dir, os.DirFS(orig)); err != nil {
		t.Fatal(err)
	}
	cacheRoot := t.TempDir()
	var logs []string
	cfg := Config{
		Dir:      dir,
		Mutators: []string{"relational", "logical"},
		Workers:  2,
		PerTest:  true,
		CacheDir: cacheRoot,
		Logf:     func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
	}
	run := func(t *testing.T, cfg Config) (map[string]runner.Status, int, int) {
		t.Helper()
		logs = nil
		entries, err := Run(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		got := make(map[string]runner.Status)
		cached := 0
		for _, e := range entries {
			got[e.Mutant.Mutator+" "+e.Mutant.Before] = e.Status
			if e.Cached {
				cached++
			}
		}
		return got, cached, len(entries)
	}

	first, cached, n := run(t, cfg)
	if n == 0 || cached != 0 {
		t.Fatalf("first run: %d entries, %d cached; want >0 entries, none cached", n, cached)
	}
	want := map[string]runner.Status{
		"relational a > b":     runner.Survived,
		"relational age >= 18": runner.Survived,
		"logical a && b":       runner.Survived,
		"relational i <= n":    runner.Killed,
	}
	if !maps.Equal(first, want) {
		t.Errorf("first run:\n got  %v\n want %v", first, want)
	}

	t.Run("unchanged", func(t *testing.T) {
		c := cfg
		c.LogDir = t.TempDir() // not part of the key
		got, cached, n := run(t, c)
		if cached != n || !maps.Equal(got, first) {
			t.Errorf("%d of %d cached, statuses %v; want all cached, %v", cached, n, got, first)
		}
		if !hasLine(logs, "result cache: 4 of 4 mutants") {
			t.Errorf("no cache summary in the log: %q", logs)
		}
		infos, _ := filepath.Glob(filepath.Join(c.LogDir, "*", "_mutant.txt"))
		if len(infos) != n {
			t.Fatalf("%d _mutant.txt files, want %d", len(infos), n)
		}
		data, err := os.ReadFile(infos[0])
		if err != nil || !strings.Contains(string(data), "cached result") {
			t.Errorf("_mutant.txt of a cached mutant: %q (%v)", data, err)
		}
	})

	t.Run("other flag", func(t *testing.T) {
		c := cfg
		c.TimeoutFactor = 7
		if _, cached, _ := run(t, c); cached != 0 {
			t.Errorf("%d cached after changing -timeout-factor, want 0", cached)
		}
	})

	t.Run("schemata", func(t *testing.T) {
		c := cfg
		c.Schemata = true
		if got, cached, _ := run(t, c); cached != 0 || !maps.Equal(got, first) {
			t.Errorf("first schemata run: %d cached, %v; want none cached, %v", cached, got, first)
		}
		got, cached, n := run(t, c)
		if cached != n || !maps.Equal(got, first) {
			t.Errorf("second schemata run: %d of %d cached, %v; want all cached, %v", cached, n, got, first)
		}
		if hasLine(logs, "building mutant schemata") {
			t.Error("schemata built although every result was cached")
		}
	})

	t.Run("changed test file", func(t *testing.T) {
		appendFile(t, filepath.Join(dir, "calc_test.go"), "\n// edited\n")
		got, cached, _ := run(t, cfg)
		if cached != 0 || !maps.Equal(got, first) {
			t.Errorf("%d cached, statuses %v; want none cached, %v", cached, got, first)
		}
	})

	t.Run("file outside the inputs", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
			t.Fatal(err)
		}
		appendFile(t, filepath.Join(dir, "docs", "notes.txt"), "notes\n")
		if _, cached, n := run(t, cfg); cached != n {
			t.Errorf("%d of %d cached after adding docs/notes.txt, want all", cached, n)
		}
	})

	t.Run("no cache", func(t *testing.T) {
		c := cfg
		c.CacheDir = ""
		if _, cached, _ := run(t, c); cached != 0 {
			t.Errorf("%d cached without CacheDir", cached)
		}
	})

	if after := hashTree(t, orig); !maps.Equal(before, after) {
		t.Error("testdata/calc was modified")
	}
}

func appendFile(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func hasLine(lines []string, prefix string) bool {
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			return true
		}
	}
	return false
}

// TestStoreCache checks which results are stored: only results of mutants
// that ran, with a status from a test run, and nothing if a hashed file
// changed during the run.
func TestStoreCache(t *testing.T) {
	newCache := func(t *testing.T) (*resultCache, string) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "go.mod"), "module m\n")
		writeFile(t, filepath.Join(root, "a.go"), "package m\n")
		store, err := cache.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		c := &resultCache{store: store, root: root, keys: make(map[string]cache.Key), hits: make(map[string]report.Entry)}
		if c.tree, err = c.hashTrees(); err != nil {
			t.Fatal(err)
		}
		return c, root
	}
	key := func(id string) cache.Key {
		h := cache.NewHasher()
		h.AddString("id", id)
		return h.Key()
	}
	entries := []report.Entry{
		{Mutant: mutant.Mutant{ID: "killed"}, Status: runner.Killed},
		{Mutant: mutant.Mutant{ID: "timeout"}, Status: runner.Timeout},
		{Mutant: mutant.Mutant{ID: "skipped"}, Status: runner.Skipped},
		{Mutant: mutant.Mutant{ID: "hit"}, Status: runner.Survived, Cached: true},
		{Mutant: mutant.Mutant{ID: "nokey"}, Status: runner.Killed},
	}
	tests := []struct {
		name   string
		change bool
		stored map[string]bool
	}{
		{"unchanged", false, map[string]bool{"killed": true, "timeout": true}},
		{"changed during the run", true, map[string]bool{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, root := newCache(t)
			for _, id := range []string{"killed", "timeout", "skipped", "hit"} {
				c.keys[id] = key(id)
			}
			var logs []string
			s := &session{cfg: Config{Logf: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }}, cache: c}
			if tt.change {
				writeFile(t, filepath.Join(root, "a.go"), "package m // edited\n")
			}
			s.storeCache(entries)
			for _, id := range []string{"killed", "timeout", "skipped", "hit", "nokey"} {
				if _, ok := c.store.Get(key(id)); ok != tt.stored[id] {
					t.Errorf("%s stored = %v, want %v", id, ok, tt.stored[id])
				}
			}
			if tt.change && !hasLine(logs, "warning: result cache: files of the module changed") {
				t.Errorf("no warning: %q", logs)
			}
		})
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

package cache

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestHasherFields(t *testing.T) {
	key := func(fields ...string) Key {
		h := NewHasher()
		for i := 0; i+1 < len(fields); i += 2 {
			h.AddString(fields[i], fields[i+1])
		}
		return h.Key()
	}
	tests := []struct {
		name string
		a, b []string
		same bool
	}{
		{"equal", []string{"run", "x"}, []string{"run", "x"}, true},
		{"value", []string{"run", "x"}, []string{"run", "y"}, false},
		{"name", []string{"run", "x"}, []string{"skip", "x"}, false},
		{"split", []string{"ab", "c"}, []string{"a", "bc"}, false},
		{"empty vs missing", []string{"run", ""}, []string{}, false},
		{"order", []string{"a", "1", "b", "2"}, []string{"b", "2", "a", "1"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := key(tt.a...) == key(tt.b...); got != tt.same {
				t.Errorf("same = %v, want %v", got, tt.same)
			}
		})
	}
}

func TestStore(t *testing.T) {
	c, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	k := NewHasher().Key()
	if _, ok := c.Get(k); ok {
		t.Fatal("hit in an empty cache")
	}
	want := Result{Status: "SURVIVED", DurationMS: 1234}
	if err := c.Put(k, want); err != nil {
		t.Fatal(err)
	}
	if got, ok := c.Get(k); !ok || got != want {
		t.Errorf("Get = %v, %v; want %v, true", got, ok, want)
	}
	if err := c.Put(k, Result{Status: "KILLED"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Get(k); got.Status != "KILLED" {
		t.Errorf("overwritten entry: %v", got)
	}

	// Malformed and empty entries are misses.
	for _, data := range []string{"{", `{"duration_ms":5}`, ""} {
		if err := os.WriteFile(c.path(k), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, ok := c.Get(k); ok {
			t.Errorf("entry %q: hit %v", data, got)
		}
	}
	if _, err := Open(""); err == nil {
		t.Error("Open(\"\") succeeded")
	}
}

func TestTrim(t *testing.T) {
	c, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := NewHasher()
	h.AddString("x", "old")
	old := h.Key()
	h.AddString("x", "new")
	fresh := h.Key()
	for _, k := range []Key{old, fresh} {
		if err := c.Put(k, Result{Status: "KILLED"}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	long := now.Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(c.path(old), long, long); err != nil {
		t.Fatal(err)
	}
	n, err := c.Trim(now, 30*24*time.Hour, 24*time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("Trim = %d, %v; want 1 removed", n, err)
	}
	if _, ok := c.Get(old); ok {
		t.Error("old entry survived Trim")
	}
	if _, ok := c.Get(fresh); !ok {
		t.Error("fresh entry removed")
	}

	// Within the interval Trim does nothing, afterwards it runs again.
	if err := c.Put(old, Result{Status: "KILLED"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(c.path(old), long, long); err != nil {
		t.Fatal(err)
	}
	if n, _ := c.Trim(now.Add(time.Hour), 30*24*time.Hour, 24*time.Hour); n != 0 {
		t.Errorf("Trim within the interval removed %d", n)
	}
	if n, _ := c.Trim(now.Add(25*time.Hour), 30*24*time.Hour, 24*time.Hour); n != 1 {
		t.Errorf("Trim after the interval removed %d, want 1", n)
	}
}

// writeTree creates files (slash paths relative to root).
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHashTree(t *testing.T) {
	base := map[string]string{
		"go.mod":                    "module example.com/m\n",
		"go.sum":                    "",
		"README.md":                 "readme\n",
		"calc.go":                   "package m\n",
		"calc_test.go":              "package m\n",
		"fixture.json":              "{}\n",
		"docs/notes.txt":            "notes\n",
		"pkg/a/a.go":                "package a\n",
		"pkg/a/data.bin":            "data",
		"pkg/a/testdata/in.txt":     "input\n",
		"pkg/a/testdata/deep/x.txt": "x\n",
		"testdata/mod/go.mod":       "module example.com/td\n",
		"testdata/mod/td.go":        "package td\n",
		"testdata/plain.txt":        "plain\n",
		"nested/go.mod":             "module example.com/nested\n",
		"nested/n.go":               "package nested\n",
		"_tools/tool.go":            "package tools\n",
		"vendor/modules.txt":        "# none\n",
		".git/HEAD":                 "ref: refs/heads/master\n",
		"out/report.json":           "{}\n",
		"logs/a.log":                "log\n",
	}
	exclude := []string{"out/report.json", "logs"}
	tests := []struct {
		name    string
		edit    map[string]string
		changed bool
	}{
		{"go file", map[string]string{"calc.go": "package m // edited\n"}, true},
		{"test file", map[string]string{"calc_test.go": "package m // edited\n"}, true},
		{"new go file", map[string]string{"extra.go": "package m\n"}, true},
		{"go file in a non-package dir", map[string]string{"_tools/tool.go": "package tools // x\n"}, true},
		{"file next to go files", map[string]string{"fixture.json": "{\"a\":1}\n"}, true},
		{"file in a package dir", map[string]string{"pkg/a/data.bin": "other"}, true},
		{"testdata file", map[string]string{"pkg/a/testdata/in.txt": "changed\n"}, true},
		{"deep testdata file", map[string]string{"pkg/a/testdata/deep/x.txt": "y\n"}, true},
		{"module inside testdata", map[string]string{"testdata/mod/td.go": "package td // x\n"}, true},
		{"top-level testdata", map[string]string{"testdata/plain.txt": "other\n"}, true},
		{"go.mod", map[string]string{"go.mod": "module example.com/m\n\ngo 1.26\n"}, true},
		{"go.sum", map[string]string{"go.sum": "x v1 h1:abc\n"}, true},
		{"go.work", map[string]string{"go.work": "go 1.26\n"}, true},
		{"vendor/modules.txt", map[string]string{"vendor/modules.txt": "# x\n"}, true},
		{"non-go file outside package dirs", map[string]string{"docs/notes.txt": "other\n"}, false},
		{"nested module", map[string]string{"nested/n.go": "package nested // x\n"}, false},
		{"git dir", map[string]string{".git/HEAD": "ref: refs/heads/other\n"}, false},
		{"excluded report", map[string]string{"out/report.json": "{\"x\":1}\n"}, false},
		{"excluded log dir", map[string]string{"logs/b.log": "new\n"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeTree(t, root, base)
			abs := func(ps []string) []string {
				var out []string
				for _, p := range ps {
					out = append(out, filepath.Join(root, p))
				}
				return out
			}
			before, n, err := HashTree(root, abs(exclude))
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				t.Fatal("no file hashed")
			}
			writeTree(t, root, tt.edit)
			after, _, err := HashTree(root, abs(exclude))
			if err != nil {
				t.Fatal(err)
			}
			if got := before != after; got != tt.changed {
				t.Errorf("key changed = %v, want %v", got, tt.changed)
			}
		})
	}
}

func TestHashTreeModeAndLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits and symbolic links")
	}
	root := t.TempDir()
	writeTree(t, root, map[string]string{"go.mod": "module m\n", "a.go": "package m\n", "run.sh": "echo\n"})
	k1, _, err := HashTree(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	k2, _, err := HashTree(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if k1 == k2 {
		t.Error("permission change not detected")
	}
	if err := os.Symlink("../elsewhere", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	k3, _, err := HashTree(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if k3 == k2 {
		t.Error("broken link next to Go files not hashed")
	}
	other := t.TempDir()
	writeTree(t, other, map[string]string{"x.txt": "x\n"})
	if err := os.Symlink(other, filepath.Join(root, "dirlink")); err != nil {
		t.Fatal(err)
	}
	k4, _, err := HashTree(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if k4 == k3 {
		t.Error("link to a directory not hashed")
	}
}

func TestLocalDirs(t *testing.T) {
	base := filepath.FromSlash("/work/mod")
	tests := []struct {
		name string
		json string
		want []string
	}{
		{"none", `{"Module":{"Path":"m"}}`, nil},
		{"local replace", `{"Replace":[{"Old":{"Path":"x"},"New":{"Path":"../x"}}]}`, []string{filepath.FromSlash("/work/x")}},
		{"dot replace", `{"Replace":[{"Old":{"Path":"y"},"New":{"Path":"./y"}}]}`, []string{filepath.FromSlash("/work/mod/y")}},
		{"module replace", `{"Replace":[{"Old":{"Path":"x"},"New":{"Path":"example.com/fork","Version":"v1.0.0"}}]}`, nil},
		{"workspace use", `{"Use":[{"DiskPath":"./a"},{"DiskPath":"./b"},{"DiskPath":"./a"}]}`, []string{filepath.FromSlash("/work/mod/a"), filepath.FromSlash("/work/mod/b")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := LocalDirs([]byte(tt.json), base)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("LocalDirs = %q, want %q", got, tt.want)
			}
		})
	}
	if _, err := LocalDirs([]byte("{"), base); err == nil {
		t.Error("malformed JSON accepted")
	}
}

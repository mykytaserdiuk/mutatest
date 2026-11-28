package testlog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mutatest/internal/gotest"
)

func TestWrite(t *testing.T) {
	raw := `{"Action":"output","Package":"example.com/a","Test":"TestA","Output":"=== RUN   TestA\n"}
{"Action":"output","Package":"example.com/a","Test":"TestA/sub","Output":"=== RUN   TestA/sub\n"}
{"Action":"output","Package":"example.com/b","Test":"TestA","Output":"=== RUN   TestA\n"}
{"Action":"output","Package":"example.com/a","Test":"TestB","Output":"hello from B\n"}
{"ImportPath":"example.com/c","Action":"build-output","Output":"c.go:1: syntax error\n"}
{"Action":"pass","Package":"example.com/a","Elapsed":0.1}
go: some plain error
`
	dir := filepath.Join(t.TempDir(), "run")
	if err := Write(dir, gotest.Parse([]byte(raw))); err != nil {
		t.Fatal(err)
	}

	want := map[string]string{
		"TestA.log": "# package example.com/a\n=== RUN   TestA\n=== RUN   TestA/sub\n# package example.com/b\n=== RUN   TestA\n",
		"TestB.log": "# package example.com/a\nhello from B\n",
		PackageLog:  "# package example.com/c\nc.go:1: syntax error\ngo: some plain error\n",
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != len(want) {
		t.Errorf("got %d files, want %d", len(entries), len(want))
	}
	for name, content := range want {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if string(got) != content {
			t.Errorf("%s = %q, want %q", name, got, content)
		}
	}
}

func TestPrepare(t *testing.T) {
	// New directory: created and marked.
	dir := filepath.Join(t.TempDir(), "logs")
	if err := Prepare(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, Marker)); err != nil {
		t.Fatalf("marker missing: %v", err)
	}

	// Our own directory from a previous run: emptied.
	old := filepath.Join(dir, "baseline", "TestA.log")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("previous logs were not removed")
	}

	// Someone else's non-empty directory: refused, nothing deleted.
	foreign := t.TempDir()
	keep := filepath.Join(foreign, "important.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(foreign); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Errorf("err = %v, want refusal", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("user file was touched: %v", err)
	}
}

func TestFileName(t *testing.T) {
	if got := fileName(`a/b\c:d`); got != "a_b_c_d" {
		t.Errorf("fileName = %q", got)
	}
}

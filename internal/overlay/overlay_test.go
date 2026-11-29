package overlay

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepare(t *testing.T) {
	ws, err := NewWorkspace(false)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	original := filepath.Join(t.TempDir(), "calc.go")
	path, err := ws.Prepare("abc123", original, []byte("package calc\n"))
	if err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var ov overlayFile
	if err := json.Unmarshal(data, &ov); err != nil {
		t.Fatal(err)
	}
	replacement, ok := ov.Replace[original]
	if !ok || len(ov.Replace) != 1 {
		t.Fatalf("overlay = %s, want a single entry for %s", data, original)
	}
	if !filepath.IsAbs(replacement) {
		t.Errorf("replacement path %q is not absolute", replacement)
	}
	if got, _ := os.ReadFile(replacement); string(got) != "package calc\n" {
		t.Errorf("replacement content = %q", got)
	}
	if _, err := os.Stat(original); !os.IsNotExist(err) {
		t.Errorf("original file was created or touched: %v", err)
	}

	if err := ws.Remove("abc123"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Errorf("mutant directory still exists after Remove")
	}
}

func TestPrepareRejectsBadInput(t *testing.T) {
	ws, err := NewWorkspace(false)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	if _, err := ws.Prepare("id", "relative/calc.go", nil); err == nil {
		t.Error("relative original path accepted")
	}
	for _, id := range []string{"", ".", "..", "a/b", `a\b`} {
		if _, err := ws.Prepare(id, filepath.Join(t.TempDir(), "x.go"), nil); err == nil {
			t.Errorf("invalid id %q accepted", id)
		}
	}
}

func TestCloseAndKeep(t *testing.T) {
	ws, err := NewWorkspace(false)
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ws.Dir()); !os.IsNotExist(err) {
		t.Error("workspace still exists after Close")
	}

	kept, err := NewWorkspace(true)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(kept.Dir())
	if err := kept.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(kept.Dir()); err != nil {
		t.Errorf("kept workspace was removed: %v", err)
	}
}

// TestEnv: go commands get a GOTMPDIR inside the workspace, so their
// go-build* directories go away with it, also after SIGINT (B34).
func TestEnv(t *testing.T) {
	ws, err := NewWorkspace(false)
	if err != nil {
		t.Fatal(err)
	}
	env := ws.Env()
	if len(env) != 1 || !strings.HasPrefix(env[0], "GOTMPDIR="+ws.Dir()+string(filepath.Separator)) {
		t.Fatalf("Env = %v, want GOTMPDIR inside %s", env, ws.Dir())
	}
	dir := strings.TrimPrefix(env[0], "GOTMPDIR=")
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Fatalf("GOTMPDIR %s does not exist: %v", dir, err)
	}
	cmd := exec.Command("go", "env", "GOTMPDIR")
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != dir {
		t.Errorf("go env GOTMPDIR = %q, want %q", got, dir)
	}
	if err := ws.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("GOTMPDIR still exists after Close")
	}
}

func TestPrepareFiles(t *testing.T) {
	ws, err := NewWorkspace(false)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	dir := t.TempDir()
	files := map[string][]byte{
		filepath.Join(dir, "a", "x.go"):      []byte("package a\n"),
		filepath.Join(dir, "b", "x.go"):      []byte("package b\n"), // same base name
		filepath.Join(dir, "a", "zz_new.go"): []byte("package a // new\n"),
	}
	path, err := ws.PrepareFiles("schema", files)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var ov overlayFile
	if err := json.Unmarshal(data, &ov); err != nil {
		t.Fatal(err)
	}
	if len(ov.Replace) != len(files) {
		t.Fatalf("overlay = %s, want %d entries", data, len(files))
	}
	for orig, want := range files {
		repl := ov.Replace[orig]
		if !filepath.IsAbs(repl) {
			t.Errorf("replacement %q of %s is not absolute", repl, orig)
		}
		if got, _ := os.ReadFile(repl); string(got) != string(want) {
			t.Errorf("%s: content %q, want %q", orig, got, want)
		}
	}
	// Preparing again replaces the old files.
	if _, err := ws.PrepareFiles("schema", map[string][]byte{filepath.Join(dir, "a", "x.go"): []byte("package a\n")}); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(filepath.Join(ws.Dir(), "schema")); len(entries) != 2 { // 0/ and overlay.json
		t.Errorf("schema dir has %d entries after the second prepare, want 2", len(entries))
	}

	for _, bad := range []struct {
		name  string
		files map[string][]byte
	}{
		{"relative path", map[string][]byte{"x.go": nil}},
		{"..", map[string][]byte{filepath.Join(dir, "x.go"): nil}},
	} {
		name := "ok"
		if bad.name == ".." {
			name = ".."
		}
		if _, err := ws.PrepareFiles(name, bad.files); err == nil {
			t.Errorf("%s: no error", bad.name)
		}
	}
}

package overlay

import (
	"encoding/json"
	"os"
	"path/filepath"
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

package gitdiff

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want map[string][]Range
	}{
		{"empty", "", map[string][]Range{}},
		{
			name: "modified lines, count omitted and given",
			in: `diff --git a/calc.go b/calc.go
index 1111111..2222222 100644
--- a/calc.go
+++ b/calc.go
@@ -7 +7 @@ func Add(a, b int) int {
-	return a + b
+	return b + a
@@ -20,0 +21,3 @@ func IsAdult(age int) bool {
+// x
+// y
+// z
`,
			want: map[string][]Range{"calc.go": {{7, 7}, {21, 23}}},
		},
		{
			name: "pure deletion changes no new line",
			in: `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -3,2 +2,0 @@ package a
-x
-y
`,
			want: map[string][]Range{},
		},
		{
			name: "deleted file is omitted, new file is complete",
			in: `diff --git a/old.go b/old.go
deleted file mode 100644
--- a/old.go
+++ /dev/null
@@ -1,3 +0,0 @@
-package a
-
-func F() {}
diff --git a/pkg/new.go b/pkg/new.go
new file mode 100644
--- /dev/null
+++ b/pkg/new.go
@@ -0,0 +1,2 @@
+package pkg
+var X = 1
`,
			want: map[string][]Range{"pkg/new.go": {{1, 2}}},
		},
		{
			name: "content lines that look like headers",
			in: `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1,0 +2,2 @@
+++ b/evil.go
+@@ -1 +100,5 @@
diff --git a/b.go b/b.go
--- a/b.go
+++ b/b.go
@@ -4 +4 @@
---- a/x
+++++ b/y
\ No newline at end of file
`,
			want: map[string][]Range{"a.go": {{2, 3}}, "b.go": {{4, 4}}},
		},
		{
			name: "rename with change, quoted name, overlapping ranges merged",
			in: `diff --git a/x.go b/y.go
similarity index 90%
rename from x.go
rename to y.go
--- a/x.go
+++ b/y.go
@@ -10,2 +10,2 @@
-a
-b
+a
+c
diff --git "a/sp\"ace.go" "b/sp\"ace.go"
--- "a/sp\"ace.go"
+++ "b/sp\"ace.go"
@@ -1 +1,2 @@
+x
+y
@@ -2 +3 @@
+z
@@ -9 +10,0 @@
-gone
`,
			want: map[string][]Range{"y.go": {{10, 11}}, `sp"ace.go`: {{1, 3}}},
		},
		{
			name: "pure rename has no hunk",
			in: `diff --git a/x.go b/y.go
similarity index 100%
rename from x.go
rename to y.go
`,
			want: map[string][]Range{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(strings.NewReader(tt.in))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Parse = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	for _, in := range []string{
		"diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +x @@\n",
		"diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1,-2 @@\n",
		"diff --git a/a b/a\n--- a/a\n+++ b/a\n@@\n",
		"diff --git a/a b/a\n--- a/a\n+++ a\n",
		"diff --git a/a b/a\n--- a/a\n+++ \"b/unterminated\n",
	} {
		if got, err := Parse(strings.NewReader(in)); err == nil {
			t.Errorf("Parse(%q) = %v, want error", in, got)
		}
	}
}

func TestContains(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.go")
	c := &Changes{
		lines: map[string][]Range{canonical(f): {{3, 4}, {10, 10}}},
		whole: map[string]bool{canonical(filepath.Join(dir, "new.go")): true},
	}
	tests := []struct {
		file     string
		from, to int
		want     bool
	}{
		{f, 3, 3, true},
		{f, 4, 4, true},
		{f, 2, 2, false},
		{f, 5, 9, false},
		{f, 1, 3, true},  // multi-line mutant reaching into a changed line
		{f, 9, 11, true}, // spanning a changed line
		{f, 11, 11, false},
		{filepath.Join(dir, "b.go"), 3, 3, false},
		{filepath.Join(dir, "new.go"), 1000, 1000, true},
		{filepath.Join(dir, ".", "a.go"), 10, 10, true}, // unclean path
	}
	for _, tt := range tests {
		if got := c.Contains(tt.file, tt.from, tt.to); got != tt.want {
			t.Errorf("Contains(%s, %d, %d) = %v, want %v", tt.file, tt.from, tt.to, got, tt.want)
		}
	}
	if c.Files() != 2 {
		t.Errorf("Files = %d, want 2", c.Files())
	}
}

// gitRepo creates a repository with one commit in a temporary directory.
func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	write(t, dir, files)
	run(t, dir, "init", "-q")
	run(t, dir, "add", "-A")
	run(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "init")
	return dir
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestLoad(t *testing.T) {
	dir := gitRepo(t, map[string]string{
		"go.mod":       "module m\n",
		"a.go":         "package m\n\nfunc A() int {\n\treturn 1\n}\n",
		"sub/b.go":     "package sub\n\nvar B = 2\n",
		".gitignore":   "ignored.go\n",
		"sub/keep.go":  "package sub\n",
		"sub/moved.go": "package sub\n\nvar M = 3\n",
	})
	ctx := context.Background()

	// Clean tree: nothing changed.
	c, err := Load(ctx, dir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if c.Files() != 0 || c.Ref != "HEAD" {
		t.Errorf("clean tree: %d files, ref %q", c.Files(), c.Ref)
	}

	// Unstaged change, staged change, untracked and ignored files, a pure rename.
	write(t, dir, map[string]string{
		"a.go":        "package m\n\nfunc A() int {\n\treturn 2\n}\n",
		"sub/b.go":    "package sub\n\nvar B = 2\n\nvar C = 3\n",
		"new.go":      "package m\n\nvar N = 1\n",
		"ignored.go":  "package m\n",
		"sub/keep.go": "package sub\n",
	})
	run(t, dir, "add", "sub/b.go")
	run(t, dir, "mv", "sub/moved.go", "sub/renamed.go")

	// Load from a subdirectory: paths are relative to the repository root.
	c, err = Load(ctx, filepath.Join(dir, "sub"), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	p := func(name string) string { return filepath.Join(dir, name) }
	checks := []struct {
		file     string
		from, to int
		want     bool
	}{
		{p("a.go"), 4, 4, true},
		{p("a.go"), 3, 3, false},
		{p("sub/b.go"), 5, 5, true},
		{p("sub/b.go"), 3, 3, false},
		{p("new.go"), 1, 3, true},
		{p("ignored.go"), 1, 1, false},
		{p("sub/keep.go"), 1, 1, false},
		{p("sub/renamed.go"), 3, 3, false},
	}
	for _, tt := range checks {
		if got := c.Contains(tt.file, tt.from, tt.to); got != tt.want {
			t.Errorf("Contains(%s, %d, %d) = %v, want %v", tt.file, tt.from, tt.to, got, tt.want)
		}
	}
	if c.Files() != 3 {
		t.Errorf("Files = %d, want 3 (a.go, sub/b.go, new.go)", c.Files())
	}
}

func TestLoadErrors(t *testing.T) {
	dir := gitRepo(t, map[string]string{"a.go": "package a\n"})
	ctx := context.Background()
	tests := []struct {
		dir, ref string
		want     string
	}{
		{dir, "", "empty ref"},
		{dir, "--output=x", "must not start with '-'"},
		{dir, "no-such-ref", "git diff no-such-ref"},
		{t.TempDir(), "HEAD", "not inside a git work tree"},
	}
	for _, tt := range tests {
		if _, err := Load(ctx, tt.dir, tt.ref); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("Load(%s, %q) = %v, want error containing %q", tt.dir, tt.ref, err, tt.want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "x")); err == nil {
		t.Error("a ref starting with '-' reached git")
	}
}

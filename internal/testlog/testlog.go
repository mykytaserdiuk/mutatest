// Package testlog writes `go test -json` output as one log file per test.
package testlog

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mutatest/internal/gotest"
)

const (
	// Marker identifies a directory created by mutatest -log-out.
	Marker = ".mutatest-logs"
	// PackageLog holds output that belongs to no test (build errors,
	// package summary lines, panics during init, go command errors).
	PackageLog = "_package.log"
)

// Prepare makes dir ready for a new run. A missing or empty directory is
// used as is; a directory from a previous mutatest run (it contains Marker)
// is emptied. Any other non-empty directory is refused, so user files are
// never deleted.
func Prepare(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("testlog: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("testlog: %w", err)
	}
	ours := false
	for _, e := range entries {
		if e.Name() == Marker {
			ours = true
		}
	}
	if len(entries) > 0 && !ours {
		return fmt.Errorf("testlog: %s is not empty and was not created by mutatest; use an empty or new directory", dir)
	}
	for _, e := range entries {
		if e.Name() == Marker {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return fmt.Errorf("testlog: %w", err)
		}
	}
	note := "Created by mutatest -log-out. The contents are replaced on the next run.\n"
	if err := os.WriteFile(filepath.Join(dir, Marker), []byte(note), 0o644); err != nil {
		return fmt.Errorf("testlog: %w", err)
	}
	return nil
}

// Write stores the output of one go test run in dir: <TestName>.log per
// top-level test (subtest output goes into its parent's file) and
// PackageLog for everything else. Each file starts with the package name.
func Write(dir string, evs []gotest.Event) error {
	files := make(map[string]*bytes.Buffer)
	lastPkg := make(map[string]string)
	var order []string
	for _, ev := range evs {
		if !ev.HasOutput() {
			continue
		}
		name := PackageLog
		if ev.Test != "" {
			top, _, _ := strings.Cut(ev.Test, "/")
			name = fileName(top) + ".log"
		}
		b, ok := files[name]
		if !ok {
			b = new(bytes.Buffer)
			files[name] = b
			order = append(order, name)
		}
		pkg := ev.Package
		if pkg == "" {
			pkg = ev.ImportPath
		}
		if pkg != "" && lastPkg[name] != pkg {
			fmt.Fprintf(b, "# package %s\n", pkg)
			lastPkg[name] = pkg
		}
		b.WriteString(ev.Output)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("testlog: %w", err)
	}
	for _, name := range order {
		if err := os.WriteFile(filepath.Join(dir, name), files[name].Bytes(), 0o644); err != nil {
			return fmt.Errorf("testlog: %w", err)
		}
	}
	return nil
}

// fileName makes s safe as a file name.
func fileName(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', 0:
			return '_'
		}
		return r
	}, s)
}

// Package overlay prepares the files read by `go test -overlay`. Original
// sources are never written; mutated copies live in a temporary workspace.
package overlay

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Workspace is a temporary directory holding one subdirectory per mutant.
type Workspace struct {
	dir  string
	keep bool
}

// NewWorkspace creates a temporary workspace. With keep set, Remove and
// Close leave the files in place for debugging.
func NewWorkspace(keep bool) (*Workspace, error) {
	dir, err := os.MkdirTemp("", "mutatest-")
	if err != nil {
		return nil, fmt.Errorf("overlay: %w", err)
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("overlay: %w", err)
	}
	if err := os.Mkdir(filepath.Join(dir, goTmpDir), 0o700); err != nil {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("overlay: %w", err)
	}
	return &Workspace{dir: dir, keep: keep}, nil
}

// goTmpDir is the subdirectory used as GOTMPDIR (see Env).
const goTmpDir = "gotmp"

// Dir returns the absolute path of the workspace.
func (w *Workspace) Dir() string { return w.dir }

// Env returns the environment for go commands of the run: GOTMPDIR inside
// the workspace, so the go-build* work directories of a go command killed
// by SIGINT are removed together with the workspace (B34).
func (w *Workspace) Env() []string {
	return []string{"GOTMPDIR=" + filepath.Join(w.dir, goTmpDir)}
}

type overlayFile struct {
	Replace map[string]string
}

// Prepare writes content as the replacement for the absolute path original
// and returns the path of the overlay JSON file describing it.
func (w *Workspace) Prepare(id, original string, content []byte) (string, error) {
	if !filepath.IsAbs(original) {
		return "", fmt.Errorf("overlay: path %q is not absolute", original)
	}
	dir, err := w.mutantDir(id)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("overlay: %w", err)
	}
	replacement := filepath.Join(dir, filepath.Base(original))
	if err := os.WriteFile(replacement, content, 0o644); err != nil {
		return "", fmt.Errorf("overlay: %w", err)
	}
	data, err := json.Marshal(overlayFile{Replace: map[string]string{original: replacement}})
	if err != nil {
		return "", fmt.Errorf("overlay: %w", err)
	}
	path := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("overlay: %w", err)
	}
	return path, nil
}

// PrepareFiles writes several replacements (absolute original path ->
// content) into the subdirectory name and returns the path of the overlay
// JSON file describing all of them. An original path that does not exist
// on disk adds a file to its directory.
func (w *Workspace) PrepareFiles(name string, files map[string][]byte) (string, error) {
	dir, err := w.mutantDir(name)
	if err != nil {
		return "", err
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("overlay: %w", err)
	}
	originals := make([]string, 0, len(files))
	for original := range files {
		if !filepath.IsAbs(original) {
			return "", fmt.Errorf("overlay: path %q is not absolute", original)
		}
		originals = append(originals, original)
	}
	sort.Strings(originals)
	replace := make(map[string]string, len(files))
	for i, original := range originals {
		sub := filepath.Join(dir, strconv.Itoa(i))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return "", fmt.Errorf("overlay: %w", err)
		}
		replacement := filepath.Join(sub, filepath.Base(original))
		if err := os.WriteFile(replacement, files[original], 0o644); err != nil {
			return "", fmt.Errorf("overlay: %w", err)
		}
		replace[original] = replacement
	}
	data, err := json.Marshal(overlayFile{Replace: replace})
	if err != nil {
		return "", fmt.Errorf("overlay: %w", err)
	}
	path := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("overlay: %w", err)
	}
	return path, nil
}

// Remove deletes the files of one mutant (unless the workspace keeps files).
func (w *Workspace) Remove(id string) error {
	if w.keep {
		return nil
	}
	dir, err := w.mutantDir(id)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// Close deletes the workspace (unless it keeps files).
func (w *Workspace) Close() error {
	if w.keep {
		return nil
	}
	return os.RemoveAll(w.dir)
}

func (w *Workspace) mutantDir(id string) (string, error) {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
		return "", fmt.Errorf("overlay: invalid mutant id %q", id)
	}
	return filepath.Join(w.dir, id), nil
}

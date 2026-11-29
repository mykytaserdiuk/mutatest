package cache

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Hasher builds a Key from named fields. Every field is written with its
// length, so no two different field lists produce the same byte stream.
type Hasher struct {
	h hash.Hash
}

// NewHasher returns an empty Hasher.
func NewHasher() *Hasher { return &Hasher{h: sha256.New()} }

// Add appends one field.
func (h *Hasher) Add(name string, value []byte) {
	var n [8]byte
	for _, b := range [][]byte{[]byte(name), value} {
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.h.Write(n[:])
		h.h.Write(b)
	}
}

// AddString appends one string field.
func (h *Hasher) AddString(name, value string) { h.Add(name, []byte(value)) }

// AddKey appends another key as a field.
func (h *Hasher) AddKey(name string, k Key) { h.Add(name, k[:]) }

// Key returns the hash of all fields added so far.
func (h *Hasher) Key() Key {
	var k Key
	copy(k[:], h.h.Sum(nil))
	return k
}

// vcsDirs are never hashed.
var vcsDirs = map[string]bool{".git": true, ".hg": true, ".svn": true, ".bzr": true, ".jj": true}

// rootFiles are hashed in the root directory even if it has no Go file.
var rootFiles = map[string]bool{"go.mod": true, "go.sum": true, "go.work": true, "go.work.sum": true}

// HashTree hashes the inputs of the module rooted at root that tests may
// depend on, conservatively (see DECISIONS.md, "Incremental result cache"):
//
//   - every *.go file of the module (packages the tests do not import,
//     build-constrained and ignored files included);
//   - every other file in a directory that contains a Go file (embedded
//     files, assembly, fixtures next to the code);
//   - every file below a directory named testdata, nested modules included;
//   - go.mod, go.sum, go.work and go.work.sum in root, vendor/modules.txt.
//
// Version control directories (.git, ...), subdirectories with their own
// go.mod outside testdata (other modules) and the paths in exclude (the
// run's own output: logs, reports) are skipped. Each file contributes its
// slash-separated path, permission bits, size and content; a symbolic link
// to a directory contributes its target and is not followed. HashTree
// returns the key and the number of files hashed.
func HashTree(root string, exclude []string) (Key, int, error) {
	t := &tree{h: NewHasher(), exclude: make(map[string]bool)}
	for _, p := range exclude {
		if p == "" {
			continue
		}
		if abs, err := filepath.Abs(p); err == nil {
			t.exclude[filepath.Clean(abs)] = true
		}
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return Key{}, 0, fmt.Errorf("cache: %w", err)
	}
	if err := t.walk(root, "", false); err != nil {
		return Key{}, 0, fmt.Errorf("cache: hash %s: %w", root, err)
	}
	return t.h.Key(), t.files, nil
}

type tree struct {
	h       *Hasher
	exclude map[string]bool
	files   int
}

func (t *tree) walk(dir, rel string, inTestdata bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	hasGo := slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		return !e.IsDir() && strings.HasSuffix(e.Name(), ".go")
	})
	for _, e := range entries {
		name := e.Name()
		p := filepath.Join(dir, name)
		r := path.Join(rel, name)
		if t.exclude[p] {
			continue
		}
		if e.IsDir() {
			if vcsDirs[name] {
				continue
			}
			sub := inTestdata || name == "testdata"
			if !sub {
				if _, err := os.Lstat(filepath.Join(p, "go.mod")); err == nil {
					continue // another module
				}
			}
			if err := t.walk(p, r, sub); err != nil {
				return err
			}
			continue
		}
		want := inTestdata || hasGo || strings.HasSuffix(name, ".go") ||
			(rel == "" && rootFiles[name]) || r == "vendor/modules.txt"
		if !want {
			continue
		}
		if err := t.file(p, r, e); err != nil {
			return err
		}
	}
	return nil
}

func (t *tree) file(p, rel string, e fs.DirEntry) error {
	t.files++
	if e.Type()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(p)
		if err != nil {
			return err
		}
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() {
			// A broken link or a link to a directory: its target is the
			// input (the directory itself is not walked).
			t.h.AddString("link:"+rel, target)
			return nil
		}
	}
	f, err := os.Open(p) // follows a link to a file
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		t.h.AddString("special:"+rel, fi.Mode().String())
		return nil
	}
	sum := sha256.New()
	n, err := io.Copy(sum, f)
	if err != nil {
		return err
	}
	t.h.AddString("file:"+rel, fmt.Sprintf("%s %d %x", fi.Mode().Perm(), n, sum.Sum(nil)))
	return nil
}

// LocalDirs returns the local directories referenced by the JSON output of
// `go mod edit -json` or `go work edit -json` (data), resolved against
// base, the directory of that go.mod or go.work: the targets of replace
// directives without a version (local paths) and the use directives of a
// workspace. Their code is part of the build but lies outside the module
// tree, so it must be hashed as well. The result is sorted and unique.
func LocalDirs(data []byte, base string) ([]string, error) {
	var f struct {
		Replace []struct {
			New struct {
				Path    string
				Version string
			}
		}
		Use []struct {
			DiskPath string
		}
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("cache: %w", err)
	}
	var dirs []string
	add := func(p string) {
		if p == "" {
			return
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(base, filepath.FromSlash(p))
		}
		dirs = append(dirs, filepath.Clean(p))
	}
	for _, r := range f.Replace {
		if r.New.Version == "" && isLocalPath(r.New.Path) {
			add(r.New.Path)
		}
	}
	for _, u := range f.Use {
		add(u.DiskPath)
	}
	slices.Sort(dirs)
	return slices.Compact(dirs), nil
}

// isLocalPath reports whether a replacement path is a directory (go.mod
// syntax: it starts with ./ or ../ or is absolute) rather than a module path.
func isLocalPath(p string) bool {
	return filepath.IsAbs(p) || p == "." || p == ".." ||
		strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") ||
		strings.HasPrefix(p, `.\`) || strings.HasPrefix(p, `..\`)
}

// Package cache stores the results of mutant runs across mutatest runs
// (incremental result cache). An entry is addressed by a key that hashes
// everything the result depends on (see Hasher and HashTree); the store
// itself knows nothing about mutants. Entries live in one small JSON file
// each, written atomically, so concurrent mutatest runs can share a cache
// directory.
package cache

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// layout is the name of the subdirectory holding the entries. A new layout
// or entry format gets a new name; old directories are simply ignored.
const layout = "v1"

// Key addresses one cache entry.
type Key [32]byte

func (k Key) String() string { return hex.EncodeToString(k[:]) }

// Result is what the cache stores for one mutant.
type Result struct {
	Status     string `json:"status"` // runner.Status.String()
	DurationMS int64  `json:"duration_ms"`
}

// Cache is a directory of entries.
type Cache struct {
	dir string // <root>/v1
}

// Open creates (if needed) and opens the cache below root.
func Open(root string) (*Cache, error) {
	if root == "" {
		return nil, errors.New("cache: no directory")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("cache: %w", err)
	}
	dir := filepath.Join(abs, layout)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("cache: %w", err)
	}
	return &Cache{dir: dir}, nil
}

// Dir returns the directory holding the entries.
func (c *Cache) Dir() string { return c.dir }

func (c *Cache) path(k Key) string {
	s := k.String()
	return filepath.Join(c.dir, s[:2], s+".json")
}

// Get returns the entry for k. A missing, unreadable or malformed entry is
// a miss. A hit refreshes the entry's modification time, so Trim keeps
// entries that are still used.
func (c *Cache) Get(k Key) (Result, bool) {
	p := c.path(k)
	data, err := os.ReadFile(p)
	if err != nil {
		return Result{}, false
	}
	var r Result
	if err := json.Unmarshal(data, &r); err != nil || r.Status == "" {
		return Result{}, false
	}
	now := time.Now()
	_ = os.Chtimes(p, now, now)
	return r, true
}

// Put stores r under k. The entry is written to a temporary file and
// renamed, so readers never see a partial entry.
func (c *Cache) Put(k Key, r Result) error {
	p := c.path(k)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return fmt.Errorf("cache: %w", err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("cache: %w", err)
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return fmt.Errorf("cache: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(f.Name())
		return fmt.Errorf("cache: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return fmt.Errorf("cache: %w", err)
	}
	if err := os.Rename(f.Name(), p); err != nil {
		os.Remove(f.Name())
		return fmt.Errorf("cache: %w", err)
	}
	return nil
}

// trimMarker records when Trim last ran.
const trimMarker = "trim.txt"

// Trim removes entries (and stale temporary files) not used for maxAge.
// It does the walk at most once per interval (tracked by the modification
// time of a marker file) and reports how many files it removed.
func (c *Cache) Trim(now time.Time, maxAge, interval time.Duration) (int, error) {
	marker := filepath.Join(c.dir, trimMarker)
	if fi, err := os.Stat(marker); err == nil && now.Sub(fi.ModTime()) < interval {
		return 0, nil
	}
	removed := 0
	err := filepath.WalkDir(c.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || path == marker {
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".json") && !strings.HasPrefix(name, ".tmp-") {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil // removed concurrently
		}
		if now.Sub(fi.ModTime()) > maxAge {
			if err := os.Remove(path); err == nil {
				removed++
			}
		}
		return nil
	})
	if err != nil {
		return removed, fmt.Errorf("cache: trim: %w", err)
	}
	if err := os.WriteFile(marker, []byte(now.UTC().Format(time.RFC3339)+"\n"), 0o644); err != nil {
		return removed, fmt.Errorf("cache: trim: %w", err)
	}
	if err := os.Chtimes(marker, now, now); err != nil {
		return removed, fmt.Errorf("cache: trim: %w", err)
	}
	return removed, nil
}

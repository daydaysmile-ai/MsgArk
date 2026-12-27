package storage

import (
	"encoding/gob"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	hashCacheVersion   = 2
	maxHashCacheItems  = 200000
	hashCacheRetention = 30 * 24 * time.Hour
)

type cachedHashEntry struct {
	Size       int64
	ModUnix    int64
	PartialSHA string
	FullSHA    string
	LastSeen   int64
}

type hashCacheDisk struct {
	Version int
	Entries map[string]cachedHashEntry
}

// HashCache persists partial and full SHA-256 digests keyed by normalized path,
// validated against file size and modification timestamp (UnixNano).
type HashCache struct {
	mu      sync.RWMutex
	path    string
	entries map[string]cachedHashEntry
	dirty   bool
}

// DefaultHashCachePath returns %AppData%\MsgArk\hashcache.gob (or temp fallback).
func DefaultHashCachePath() string {
	base := os.Getenv("APPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "MsgArk", "hashcache.gob")
}

// LoadHashCache loads the persistent gob cache from path, falling back to an
// empty cache if the file does not exist, is corrupt, or has an older version.
func LoadHashCache(path string) *HashCache {
	c := &HashCache{
		path:    path,
		entries: make(map[string]cachedHashEntry),
	}
	if path == "" {
		return c
	}
	f, err := os.Open(path)
	if err != nil {
		return c
	}
	defer f.Close()
	var disk hashCacheDisk
	if err := gob.NewDecoder(f).Decode(&disk); err != nil {
		return c
	}
	if disk.Version != hashCacheVersion || disk.Entries == nil {
		return c
	}
	c.entries = disk.Entries
	return c
}

func normCacheKey(path string) string {
	return strings.ToLower(filepath.Clean(path))
}

func (c *HashCache) GetPartial(path string, size, modUnix int64) (string, bool) {
	if c == nil {
		return "", false
	}
	key := normCacheKey(path)
	c.mu.RLock()
	e, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || e.Size != size || e.ModUnix != modUnix || e.PartialSHA == "" {
		return "", false
	}
	now := time.Now().Unix()
	if now-e.LastSeen > 86400 {
		c.mu.Lock()
		if cur, still := c.entries[key]; still && cur.Size == size && cur.ModUnix == modUnix {
			cur.LastSeen = now
			c.entries[key] = cur
			c.dirty = true
		}
		c.mu.Unlock()
	}
	return e.PartialSHA, true
}

func (c *HashCache) GetFull(path string, size, modUnix int64) (string, bool) {
	if c == nil {
		return "", false
	}
	key := normCacheKey(path)
	c.mu.RLock()
	e, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || e.Size != size || e.ModUnix != modUnix || e.FullSHA == "" {
		return "", false
	}
	now := time.Now().Unix()
	if now-e.LastSeen > 86400 {
		c.mu.Lock()
		if cur, still := c.entries[key]; still && cur.Size == size && cur.ModUnix == modUnix {
			cur.LastSeen = now
			c.entries[key] = cur
			c.dirty = true
		}
		c.mu.Unlock()
	}
	return e.FullSHA, true
}

func (c *HashCache) SetPartial(path string, size, modUnix int64, digest string) {
	if c == nil || digest == "" {
		return
	}
	key := normCacheKey(path)
	now := time.Now().Unix()
	c.mu.Lock()
	e := c.entries[key]
	if e.Size != size || e.ModUnix != modUnix {
		e = cachedHashEntry{Size: size, ModUnix: modUnix}
	}
	e.PartialSHA = digest
	e.LastSeen = now
	c.entries[key] = e
	c.dirty = true
	c.mu.Unlock()
}

func (c *HashCache) SetFull(path string, size, modUnix int64, digest string) {
	if c == nil || digest == "" {
		return
	}
	key := normCacheKey(path)
	now := time.Now().Unix()
	c.mu.Lock()
	e := c.entries[key]
	if e.Size != size || e.ModUnix != modUnix {
		e = cachedHashEntry{Size: size, ModUnix: modUnix}
	}
	e.FullSHA = digest
	e.LastSeen = now
	c.entries[key] = e
	c.dirty = true
	c.mu.Unlock()
}

// Save atomically persists the cache when dirty, pruning stale entries beyond
// 30 days and capping total entries at 200,000.
func (c *HashCache) Save() error {
	if c == nil || c.path == "" {
		return nil
	}
	c.mu.Lock()
	if !c.dirty {
		c.mu.Unlock()
		return nil
	}
	cutoff := time.Now().Add(-hashCacheRetention).Unix()
	for k, e := range c.entries {
		if e.LastSeen > 0 && e.LastSeen < cutoff {
			delete(c.entries, k)
		}
	}
	if len(c.entries) > maxHashCacheItems {
		type kv struct {
			key  string
			seen int64
		}
		all := make([]kv, 0, len(c.entries))
		for k, e := range c.entries {
			all = append(all, kv{key: k, seen: e.LastSeen})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].seen > all[j].seen })
		for _, item := range all[maxHashCacheItems:] {
			delete(c.entries, item.key)
		}
	}
	snapshot := make(map[string]cachedHashEntry, len(c.entries))
	for k, v := range c.entries {
		snapshot[k] = v
	}
	c.dirty = false
	path := c.path
	c.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	encErr := gob.NewEncoder(f).Encode(hashCacheDisk{
		Version: hashCacheVersion,
		Entries: snapshot,
	})
	closeErr := f.Close()
	if encErr != nil {
		_ = os.Remove(tmp)
		return encErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	return os.Rename(tmp, path)
}

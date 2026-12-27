package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Category string

const (
	CatFiles     Category = "接收文件"
	CatImages    Category = "图片"
	CatVideos    Category = "视频"
	CatDatabases Category = "聊天数据库"
	CatCache     Category = "可清理缓存"
	CatOther     Category = "其他"
)

var AllCategories = []Category{CatFiles, CatImages, CatVideos, CatDatabases, CatCache, CatOther}

type FileEntry struct {
	Path     string
	RelPath  string
	Name     string
	Size     int64
	ModTime  time.Time
	Category Category
}

type CategoryStat struct {
	Category Category
	Count    int
	Bytes    int64
}

type DuplicateGroup struct {
	Hash             string
	FileSize         int64
	ReclaimableBytes int64
	KeepIndex        int
	LatestModTime    time.Time
	Explanation      FileExplanation
	Files            []FileEntry
	Selected         bool
}

type LargeFileItem struct {
	Entry       FileEntry
	Explanation FileExplanation
}

type MonthStat struct {
	Month string
	Count int
	Bytes int64
	Files []FileEntry
}

type ScanOptions struct {
	MinDupSize   int64 // default 1024 bytes
	MinLargeSize int64 // default 5 MiB
	KeepOldest   bool  // default false (keep newest)
	Whitelist    []string
	CachePath    string // optional persistent hash cache path
}

type ScanProgress struct {
	Phase        string
	ScannedFiles int64
	ScannedBytes int64
	TotalFiles   int64
}

type ScanReport struct {
	Root               string
	ScannedAt          time.Time
	TotalFiles         int
	TotalBytes         int64
	CacheBytes         int64
	DuplicateBytes     int64
	WhitelistedSkipped int
	CacheHits          int
	CategoryStats      []CategoryStat
	CacheFiles         []FileEntry
	DuplicateGroups    []DuplicateGroup
	LargeFiles         []LargeFileItem
	MonthlyStats       []MonthStat
	Duration           time.Duration
}

func compileWhitelist(whitelist []string) []string {
	if len(whitelist) == 0 {
		return nil
	}
	rules := make([]string, 0, len(whitelist))
	for _, raw := range whitelist {
		rule := strings.ToLower(filepath.ToSlash(filepath.Clean(strings.TrimSpace(raw))))
		if rule == "" || rule == "." {
			continue
		}
		rules = append(rules, rule)
	}
	return rules
}

func isWhitelistedCompiled(fullPath, relPath string, rules []string) bool {
	if len(rules) == 0 {
		return false
	}
	normFull := strings.ToLower(filepath.ToSlash(filepath.Clean(fullPath)))
	normRel := strings.ToLower(filepath.ToSlash(filepath.Clean(relPath)))
	for _, rule := range rules {
		if normFull == rule || strings.HasPrefix(normFull, rule+"/") ||
			normRel == rule || strings.HasPrefix(normRel, rule+"/") {
			return true
		}
	}
	return false
}

// IsWhitelisted reports whether fullPath or relPath matches any user whitelist rule.
func IsWhitelisted(fullPath, relPath string, whitelist []string) bool {
	return isWhitelistedCompiled(fullPath, relPath, compileWhitelist(whitelist))
}

// ClassifyPath determines the storage category of a file relative to the account root.
// Databases are strictly marked CatDatabases and excluded from dedup and cache cleanup.
func ClassifyPath(rel string) Category {
	norm := strings.ToLower(filepath.ToSlash(rel))
	base := filepath.Base(norm)
	ext := filepath.Ext(base)

	// Protect databases unconditionally.
	if ext == ".db" || ext == ".db-wal" || ext == ".db-shm" || ext == ".db-journal" ||
		strings.Contains(norm, "/db_storage/") || strings.HasPrefix(norm, "db_storage/") ||
		strings.Contains(norm, "/msg/multi/") || strings.HasPrefix(norm, "msg/multi/") {
		return CatDatabases
	}
	if strings.HasPrefix(norm, "msg/") && (ext == ".db" || strings.HasPrefix(base, "msg")) {
		return CatDatabases
	}

	// Cache / Temp / Thumb / Log / Diagnostic
	if ext == ".tmp" || ext == ".temp" || ext == ".bak" || ext == ".log" ||
		containsAnySeg(norm, "cache", "temp", "thumb", "thumbnail", "log", "logs", "sns/cache", "apm_record") {
		return CatCache
	}

	// Files / Attachments
	if containsAnySeg(norm, "filestorage/file", "msg/file", "file") {
		return CatFiles
	}

	// Videos
	if containsAnySeg(norm, "filestorage/video", "msg/video", "video") ||
		ext == ".mp4" || ext == ".mov" || ext == ".avi" || ext == ".mkv" || ext == ".webm" {
		return CatVideos
	}

	// Images
	if containsAnySeg(norm, "filestorage/image", "filestorage/msgattach", "msg/attach", "image", "img") ||
		ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".gif" || ext == ".webp" || ext == ".bmp" || ext == ".dat" {
		return CatImages
	}

	return CatOther
}

func containsAnySeg(norm string, targets ...string) bool {
	padded := "/" + norm + "/"
	for _, t := range targets {
		if strings.Contains(padded, "/"+t+"/") {
			return true
		}
	}
	return false
}

const (
	partialChunkSize = 8 * 1024
	fullHashBufSize  = 1024 * 1024
)

var (
	partialBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, partialChunkSize)
			return &b
		},
	}
	fullBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, fullHashBufSize)
			return &b
		},
	}
)

func hashPartial(path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if size <= partialChunkSize*3 {
		bp := partialBufPool.Get().(*[]byte)
		defer partialBufPool.Put(bp)
		if _, err := io.CopyBuffer(h, f, *bp); err != nil {
			return "", err
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	}
	bp := partialBufPool.Get().(*[]byte)
	defer partialBufPool.Put(bp)
	buf := *bp

	// Head 8 KB
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF {
		return "", err
	}
	h.Write(buf[:n])

	// Middle 8 KB
	midOff := size/2 - partialChunkSize/2
	if _, err := f.Seek(midOff, io.SeekStart); err != nil {
		return "", err
	}
	n, err = io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF {
		return "", err
	}
	h.Write(buf[:n])

	// Tail 8 KB
	if _, err := f.Seek(size-partialChunkSize, io.SeekStart); err != nil {
		return "", err
	}
	n, err = io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF {
		return "", err
	}
	h.Write(buf[:n])
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashFull(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	bp := fullBufPool.Get().(*[]byte)
	defer fullBufPool.Put(bp)
	buf := *bp
	h := sha256.New()
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		n, err := f.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
		}
		if err == io.EOF {
			return hex.EncodeToString(h.Sum(nil)), nil
		}
		if err != nil {
			return "", err
		}
	}
}

func parallelHash(ctx context.Context, files []FileEntry, hashFn func(FileEntry) (string, error), onTick func(int64)) map[string][]FileEntry {
	workers := runtime.NumCPU()
	if workers < 2 {
		workers = 2
	}
	if workers > 8 {
		workers = 8
	}
	jobs := make(chan FileEntry, workers*4)
	var mu sync.Mutex
	buckets := make(map[string][]FileEntry)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for fe := range jobs {
				if ctx.Err() != nil {
					continue
				}
				digest, err := hashFn(fe)
				if err == nil && digest != "" {
					mu.Lock()
					buckets[digest] = append(buckets[digest], fe)
					mu.Unlock()
				}
				if onTick != nil {
					onTick(1)
				}
			}
		}()
	}
	for _, fe := range files {
		select {
		case <-ctx.Done():
			break
		case jobs <- fe:
		}
	}
	close(jobs)
	wg.Wait()
	return buckets
}

type walkShard struct {
	totalFiles         int
	totalBytes         int64
	whitelistedSkipped int
	cacheBytes         int64
	catStats           map[Category]*CategoryStat
	cacheFiles         []FileEntry
	monthMap           map[string]*MonthStat
	largeFiles         []LargeFileItem
	sizeBuckets        map[int64][]FileEntry
}

func newWalkShard() *walkShard {
	cats := make(map[Category]*CategoryStat, len(AllCategories))
	for _, c := range AllCategories {
		cats[c] = &CategoryStat{Category: c}
	}
	return &walkShard{
		catStats:    cats,
		monthMap:    make(map[string]*MonthStat),
		sizeBuckets: make(map[int64][]FileEntry),
	}
}

func walkDirConcurrent(
	ctx context.Context,
	root string,
	opts ScanOptions,
	wlRules []string,
	onFile func(size int64),
) ([]*walkShard, error) {
	const workers = 6
	var mu sync.Mutex
	cond := sync.NewCond(&mu)
	queue := []string{root}
	pending := 1

	stopWake := context.AfterFunc(ctx, func() {
		mu.Lock()
		cond.Broadcast()
		mu.Unlock()
	})
	defer stopWake()

	shards := make([]*walkShard, workers)
	var wg sync.WaitGroup
	for wi := 0; wi < workers; wi++ {
		shard := newWalkShard()
		shards[wi] = shard
		wg.Add(1)
		go func(s *walkShard) {
			defer wg.Done()
			for {
				mu.Lock()
				for len(queue) == 0 && pending > 0 && ctx.Err() == nil {
					cond.Wait()
				}
				if ctx.Err() != nil || len(queue) == 0 {
					mu.Unlock()
					return
				}
				dir := queue[len(queue)-1]
				queue = queue[:len(queue)-1]
				mu.Unlock()

				entries, err := os.ReadDir(dir)
				var subdirs []string
				if err == nil && ctx.Err() == nil {
					for _, d := range entries {
						if ctx.Err() != nil {
							break
						}
						if d.Type()&fs.ModeSymlink != 0 {
							continue
						}
						p := filepath.Join(dir, d.Name())
						if d.IsDir() {
							subdirs = append(subdirs, p)
							continue
						}
						info, err := d.Info()
						if err != nil || !info.Mode().IsRegular() {
							continue
						}
						rel, err := filepath.Rel(root, p)
						if err != nil {
							rel = d.Name()
						}
						size := info.Size()
						cat := ClassifyPath(rel)
						fe := FileEntry{
							Path:     p,
							RelPath:  rel,
							Name:     d.Name(),
							Size:     size,
							ModTime:  info.ModTime(),
							Category: cat,
						}
						s.totalFiles++
						s.totalBytes += size
						cs := s.catStats[cat]
						cs.Count++
						cs.Bytes += size
						if cat == CatCache {
							s.cacheBytes += size
							s.cacheFiles = append(s.cacheFiles, fe)
						}
						whitelisted := isWhitelistedCompiled(p, rel, wlRules)
						if whitelisted {
							s.whitelistedSkipped++
						}
						if !whitelisted && cat != CatDatabases && cat != CatCache {
							ym := fe.ModTime.Format("2006-01")
							ms, ok := s.monthMap[ym]
							if !ok {
								ms = &MonthStat{Month: ym}
								s.monthMap[ym] = ms
							}
							ms.Count++
							ms.Bytes += size
							ms.Files = append(ms.Files, fe)
						}
						if !whitelisted && cat != CatDatabases && size >= opts.MinLargeSize {
							s.largeFiles = append(s.largeFiles, LargeFileItem{
								Entry:       fe,
								Explanation: ExplainFile(rel),
							})
						}
						if !whitelisted && cat != CatDatabases && size >= opts.MinDupSize {
							s.sizeBuckets[size] = append(s.sizeBuckets[size], fe)
						}
						onFile(size)
					}
				}

				mu.Lock()
				if ctx.Err() == nil && len(subdirs) > 0 {
					queue = append(queue, subdirs...)
					pending += len(subdirs)
				}
				pending--
				if pending == 0 || len(subdirs) > 0 || ctx.Err() != nil {
					cond.Broadcast()
				}
				mu.Unlock()
			}
		}(shard)
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return shards, nil
}

// ScanAccount walks root, builds storage category breakdowns, and runs 3-stage duplicate detection.
func ScanAccount(ctx context.Context, root string, opts ScanOptions, onProgress func(ScanProgress)) (*ScanReport, error) {
	start := time.Now()
	if opts.MinDupSize <= 0 {
		opts.MinDupSize = 1024
	}
	if opts.MinLargeSize <= 0 {
		opts.MinLargeSize = 5 * 1024 * 1024
	}
	root = filepath.Clean(root)
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("无效的数据目录: %s", root)
	}

	var cache *HashCache
	if opts.CachePath != "" {
		cache = LoadHashCache(opts.CachePath)
	}
	var cacheHits int64

	report := &ScanReport{
		Root:      root,
		ScannedAt: start,
	}
	catMap := make(map[Category]*CategoryStat, len(AllCategories))
	for _, c := range AllCategories {
		catMap[c] = &CategoryStat{Category: c}
	}
	monthMap := make(map[string]*MonthStat)
	sizeBuckets := make(map[int64][]FileEntry)

	var scannedFiles int64
	var scannedBytes int64
	var emitMu sync.Mutex
	lastEmit := time.Now()
	emit := func(phase string, total int64, force bool) {
		if onProgress == nil {
			return
		}
		emitMu.Lock()
		if !force && time.Since(lastEmit) < 80*time.Millisecond {
			emitMu.Unlock()
			return
		}
		lastEmit = time.Now()
		sf := atomic.LoadInt64(&scannedFiles)
		sb := atomic.LoadInt64(&scannedBytes)
		emitMu.Unlock()
		onProgress(ScanProgress{
			Phase:        phase,
			ScannedFiles: sf,
			ScannedBytes: sb,
			TotalFiles:   total,
		})
	}

	wlRules := compileWhitelist(opts.Whitelist)
	shards, err := walkDirConcurrent(ctx, root, opts, wlRules, func(size int64) {
		atomic.AddInt64(&scannedFiles, 1)
		atomic.AddInt64(&scannedBytes, size)
		emit("正在扫描目录", 0, false)
	})
	if err != nil {
		return nil, err
	}

	for _, s := range shards {
		report.TotalFiles += s.totalFiles
		report.TotalBytes += s.totalBytes
		report.WhitelistedSkipped += s.whitelistedSkipped
		report.CacheBytes += s.cacheBytes
		report.CacheFiles = append(report.CacheFiles, s.cacheFiles...)
		report.LargeFiles = append(report.LargeFiles, s.largeFiles...)
		for _, c := range AllCategories {
			catMap[c].Count += s.catStats[c].Count
			catMap[c].Bytes += s.catStats[c].Bytes
		}
		for ym, sm := range s.monthMap {
			ms, ok := monthMap[ym]
			if !ok {
				ms = &MonthStat{Month: ym}
				monthMap[ym] = ms
			}
			ms.Count += sm.Count
			ms.Bytes += sm.Bytes
			ms.Files = append(ms.Files, sm.Files...)
		}
		for sz, list := range s.sizeBuckets {
			sizeBuckets[sz] = append(sizeBuckets[sz], list...)
		}
	}

	// Stage 1: gather size collision candidates
	var stage1 []FileEntry
	for _, list := range sizeBuckets {
		if len(list) >= 2 {
			stage1 = append(stage1, list...)
		}
	}

	// Stage 2: partial SHA-256 (head 8KB + mid 8KB + tail 8KB) with persistent cache
	if len(stage1) > 0 {
		atomic.StoreInt64(&scannedFiles, 0)
		emit("正在快速抽样比对", int64(len(stage1)), true)
		partial := parallelHash(ctx, stage1, func(fe FileEntry) (string, error) {
			modUnix := fe.ModTime.UnixNano()
			if ph, ok := cache.GetPartial(fe.Path, fe.Size, modUnix); ok {
				atomic.AddInt64(&cacheHits, 1)
				return fmt.Sprintf("%d:%s", fe.Size, ph), nil
			}
			ph, err := hashPartial(fe.Path, fe.Size)
			if err != nil {
				return "", err
			}
			cache.SetPartial(fe.Path, fe.Size, modUnix, ph)
			return fmt.Sprintf("%d:%s", fe.Size, ph), nil
		}, func(n int64) {
			atomic.AddInt64(&scannedFiles, n)
			emit("正在快速抽样比对", int64(len(stage1)), false)
		})
		if ctx.Err() != nil {
			_ = cache.Save()
			return nil, ctx.Err()
		}

		// Pre-Stage-3 NTFS hardlink filter: skip already hardlinked-only groups and
		// hash only 1 representative per unique physical file ID.
		type physGroup struct {
			rep FileEntry
			all []FileEntry
		}
		var stage2 []FileEntry
		siblings := make(map[string][]FileEntry)
		for _, list := range partial {
			if len(list) < 2 {
				continue
			}
			byID := make(map[physicalFileID]int, len(list))
			groups := make([]physGroup, 0, len(list))
			for _, fe := range list {
				if id, ok := getPhysicalFileID(fe.Path); ok {
					if gi, exists := byID[id]; exists {
						groups[gi].all = append(groups[gi].all, fe)
						continue
					}
					byID[id] = len(groups)
				}
				groups = append(groups, physGroup{rep: fe, all: []FileEntry{fe}})
			}
			if len(groups) < 2 {
				continue
			}
			for _, g := range groups {
				stage2 = append(stage2, g.rep)
				if len(g.all) > 1 {
					siblings[normCacheKey(g.rep.Path)] = g.all
				}
			}
		}

		if len(stage2) > 0 {
			atomic.StoreInt64(&scannedFiles, 0)
			emit("正在精确校验 SHA-256", int64(len(stage2)), true)
			full := parallelHash(ctx, stage2, func(fe FileEntry) (string, error) {
				modUnix := fe.ModTime.UnixNano()
				if fh, ok := cache.GetFull(fe.Path, fe.Size, modUnix); ok {
					atomic.AddInt64(&cacheHits, 1)
					return fmt.Sprintf("%d:%s", fe.Size, fh), nil
				}
				fh, err := hashFull(ctx, fe.Path)
				if err != nil {
					return "", err
				}
				cache.SetFull(fe.Path, fe.Size, modUnix, fh)
				return fmt.Sprintf("%d:%s", fe.Size, fh), nil
			}, func(n int64) {
				atomic.AddInt64(&scannedFiles, n)
				emit("正在精确校验 SHA-256", int64(len(stage2)), false)
			})
			if ctx.Err() != nil {
				_ = cache.Save()
				return nil, ctx.Err()
			}

			for key, reps := range full {
				if len(reps) < 2 {
					continue
				}
				expanded := make([]FileEntry, 0, len(reps))
				for _, rep := range reps {
					if sibs, ok := siblings[normCacheKey(rep.Path)]; ok {
						expanded = append(expanded, sibs...)
					} else {
						expanded = append(expanded, rep)
					}
				}
				uniqueInodes := countUniqueFiles(expanded)
				if uniqueInodes < 2 {
					continue
				}
				sort.Slice(expanded, func(i, j int) bool {
					if opts.KeepOldest {
						return expanded[i].ModTime.Before(expanded[j].ModTime)
					}
					return expanded[i].ModTime.After(expanded[j].ModTime)
				})
				keepIdx := SmartKeepIndex(expanded, opts.KeepOldest)
				var latest time.Time
				for _, fe := range expanded {
					if fe.ModTime.After(latest) {
						latest = fe.ModTime
					}
				}
				digest := key
				if idx := strings.IndexByte(key, ':'); idx >= 0 {
					digest = key[idx+1:]
				}
				reclaim := expanded[0].Size * int64(uniqueInodes-1)
				report.DuplicateBytes += reclaim
				grp := DuplicateGroup{
					Hash:             digest,
					FileSize:         expanded[0].Size,
					ReclaimableBytes: reclaim,
					KeepIndex:        keepIdx,
					LatestModTime:    latest,
					Files:            expanded,
					Selected:         true,
				}
				grp.Explanation = ExplainGroup(grp)
				report.DuplicateGroups = append(report.DuplicateGroups, grp)
			}
		}
	}

	_ = cache.Save()
	report.CacheHits = int(atomic.LoadInt64(&cacheHits))

	sort.Slice(report.DuplicateGroups, func(i, j int) bool {
		return report.DuplicateGroups[i].ReclaimableBytes > report.DuplicateGroups[j].ReclaimableBytes
	})
	sort.Slice(report.LargeFiles, func(i, j int) bool {
		return report.LargeFiles[i].Entry.Size > report.LargeFiles[j].Entry.Size
	})
	for _, ms := range monthMap {
		report.MonthlyStats = append(report.MonthlyStats, *ms)
	}
	sort.Slice(report.MonthlyStats, func(i, j int) bool {
		return report.MonthlyStats[i].Month > report.MonthlyStats[j].Month
	})
	for _, c := range AllCategories {
		report.CategoryStats = append(report.CategoryStats, *catMap[c])
	}
	report.Duration = time.Since(start)
	emit("扫描完成", int64(report.TotalFiles), true)
	return report, nil
}

func countUniqueFiles(files []FileEntry) int {
	seenIDs := make(map[physicalFileID]struct{}, len(files))
	var fallback []os.FileInfo
	count := 0
	for _, f := range files {
		if id, ok := getPhysicalFileID(f.Path); ok {
			if _, exists := seenIDs[id]; !exists {
				seenIDs[id] = struct{}{}
				count++
			}
			continue
		}
		info, err := os.Stat(f.Path)
		if err != nil {
			continue
		}
		matched := false
		for _, u := range fallback {
			if os.SameFile(u, info) {
				matched = true
				break
			}
		}
		if !matched {
			fallback = append(fallback, info)
			count++
		}
	}
	return count
}

// FormatBytes renders a byte count in human-readable form.
func FormatBytes(b int64) string {
	if b < 1024 {
		return fmt.Sprintf("%d B", b)
	}
	const unit = 1024
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	return fmt.Sprintf("%.2f %s", float64(b)/float64(div), units[exp])
}

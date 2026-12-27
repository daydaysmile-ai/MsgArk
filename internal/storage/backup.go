package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const (
	ManifestFileName       = "msgark-backup-manifest.json"
	legacyManifestFileName = "wetoolbox-backup-manifest.json"
)

type BackupScope string

const (
	ScopeAll           BackupScope = "all"
	ScopeDatabases     BackupScope = "databases"
	ScopeMediaAndFiles BackupScope = "media"
)

type ManifestEntry struct {
	RelPath string `json:"rel_path"`
	Size    int64  `json:"size"`
	ModUnix int64  `json:"mod_unix"`
	SHA256  string `json:"sha256"`
}

type BackupManifest struct {
	Version    int                      `json:"version"`
	SourceRoot string                   `json:"source_root"`
	Scope      BackupScope              `json:"scope"`
	UpdatedAt  time.Time                `json:"updated_at"`
	TotalFiles int                      `json:"total_files"`
	TotalBytes int64                    `json:"total_bytes"`
	Entries    map[string]ManifestEntry `json:"entries"`
}

type BackupProgress struct {
	Phase        string
	CurrentFile  string
	DoneFiles    int
	TotalFiles   int
	CopiedBytes  int64
	SkippedFiles int
}

type BackupSummary struct {
	CopiedFiles  int
	SkippedFiles int
	FailedFiles  int
	CopiedBytes  int64
	TotalFiles   int
	TotalBytes   int64
	Duration     time.Duration
	ManifestPath string
}

type RestoreSummary struct {
	RestoredFiles int
	SkippedFiles  int
	FailedFiles   int
	RestoredBytes int64
	Duration      time.Duration
}

func ReadBackupManifest(backupRoot string) (*BackupManifest, error) {
	p := filepath.Join(backupRoot, ManifestFileName)
	raw, err := os.ReadFile(p)
	if err != nil {
		// Backward compatibility for backups created with WeToolbox.
		lp := filepath.Join(backupRoot, legacyManifestFileName)
		rawLegacy, errLegacy := os.ReadFile(lp)
		if errLegacy != nil {
			return nil, err
		}
		raw = rawLegacy
	}
	var m BackupManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("解析备份清单失败: %w", err)
	}
	if m.Entries == nil {
		m.Entries = make(map[string]ManifestEntry)
	}
	return &m, nil
}

func shouldIncludeInBackup(cat Category, scope BackupScope) bool {
	switch scope {
	case ScopeDatabases:
		return cat == CatDatabases
	case ScopeMediaAndFiles:
		return cat == CatFiles || cat == CatImages || cat == CatVideos
	default:
		return cat != CatCache
	}
}

func copyFileWithHash(src, dst string, modTime time.Time) (int64, string, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, "", err
	}
	in, err := os.Open(src)
	if err != nil {
		return 0, "", err
	}
	defer in.Close()

	tmp := dst + ".msgark.part"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), in)
	closeErr := out.Close()
	if err != nil {
		_ = os.Remove(tmp)
		return 0, "", err
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return 0, "", closeErr
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return 0, "", err
	}
	_ = os.Chtimes(dst, modTime, modTime)
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// IncrementalBackup copies only new or modified files from srcRoot to dstRoot,
// recording SHA-256 digests in wetoolbox-backup-manifest.json.
func IncrementalBackup(ctx context.Context, srcRoot, dstRoot string, scope BackupScope, onProgress func(BackupProgress)) (*BackupSummary, error) {
	start := time.Now()
	srcRoot = filepath.Clean(srcRoot)
	dstRoot = filepath.Clean(dstRoot)
	if st, err := os.Stat(srcRoot); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("源目录无效: %s", srcRoot)
	}
	if srcRoot == dstRoot {
		return nil, fmt.Errorf("备份目标目录不能与源目录相同")
	}
	if err := os.MkdirAll(dstRoot, 0o755); err != nil {
		return nil, err
	}

	prev, _ := ReadBackupManifest(dstRoot)
	prevEntries := make(map[string]ManifestEntry)
	if prev != nil {
		prevEntries = prev.Entries
	}

	var candidates []FileEntry
	err := filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(srcRoot, p)
		if err != nil {
			return nil
		}
		cat := ClassifyPath(rel)
		if !shouldIncludeInBackup(cat, scope) {
			return nil
		}
		candidates = append(candidates, FileEntry{
			Path:     p,
			RelPath:  rel,
			Name:     d.Name(),
			Size:     info.Size(),
			ModTime:  info.ModTime(),
			Category: cat,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	summary := &BackupSummary{
		TotalFiles:   len(candidates),
		ManifestPath: filepath.Join(dstRoot, ManifestFileName),
	}
	newManifest := &BackupManifest{
		Version:    1,
		SourceRoot: srcRoot,
		Scope:      scope,
		UpdatedAt:  time.Now(),
		Entries:    make(map[string]ManifestEntry, len(candidates)),
	}

	for i, fe := range candidates {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}
		normRel := filepath.ToSlash(fe.RelPath)
		dstPath := filepath.Join(dstRoot, fe.RelPath)
		modUnix := fe.ModTime.Unix()
		summary.TotalBytes += fe.Size

		if pe, ok := prevEntries[normRel]; ok && pe.Size == fe.Size && pe.ModUnix == modUnix {
			if st, err := os.Stat(dstPath); err == nil && st.Size() == fe.Size {
				summary.SkippedFiles++
				newManifest.Entries[normRel] = pe
				if onProgress != nil && (i%20 == 0 || i == len(candidates)-1) {
					onProgress(BackupProgress{
						Phase:        "跳过未变更文件",
						CurrentFile:  fe.Name,
						DoneFiles:    i + 1,
						TotalFiles:   len(candidates),
						CopiedBytes:  summary.CopiedBytes,
						SkippedFiles: summary.SkippedFiles,
					})
				}
				continue
			}
		}

		n, digest, err := copyFileWithHash(fe.Path, dstPath, fe.ModTime)
		if err != nil {
			summary.FailedFiles++
			continue
		}
		summary.CopiedFiles++
		summary.CopiedBytes += n
		newManifest.Entries[normRel] = ManifestEntry{
			RelPath: normRel,
			Size:    n,
			ModUnix: modUnix,
			SHA256:  digest,
		}
		if onProgress != nil {
			onProgress(BackupProgress{
				Phase:        "正在备份",
				CurrentFile:  fe.Name,
				DoneFiles:    i + 1,
				TotalFiles:   len(candidates),
				CopiedBytes:  summary.CopiedBytes,
				SkippedFiles: summary.SkippedFiles,
			})
		}
	}

	newManifest.TotalFiles = len(newManifest.Entries)
	newManifest.TotalBytes = summary.TotalBytes
	newManifest.UpdatedAt = time.Now()
	summary.Duration = time.Since(start)

	raw, err := json.MarshalIndent(newManifest, "", "  ")
	if err != nil {
		return summary, err
	}
	tmpManifest := summary.ManifestPath + ".tmp"
	if err := os.WriteFile(tmpManifest, raw, 0o644); err != nil {
		return summary, err
	}
	if err := os.Rename(tmpManifest, summary.ManifestPath); err != nil {
		_ = os.Remove(tmpManifest)
		return summary, err
	}
	return summary, nil
}

// RestoreBackup restores files recorded in backupRoot/wetoolbox-backup-manifest.json into targetRoot.
func RestoreBackup(ctx context.Context, backupRoot, targetRoot string, overwrite bool, onProgress func(BackupProgress)) (*RestoreSummary, error) {
	start := time.Now()
	manifest, err := ReadBackupManifest(backupRoot)
	if err != nil {
		return nil, fmt.Errorf("未找到有效备份清单: %w", err)
	}
	if err := os.MkdirAll(targetRoot, 0o755); err != nil {
		return nil, err
	}
	sum := &RestoreSummary{}
	total := len(manifest.Entries)
	idx := 0
	for _, e := range manifest.Entries {
		if ctx.Err() != nil {
			return sum, ctx.Err()
		}
		idx++
		src := filepath.Join(backupRoot, filepath.FromSlash(e.RelPath))
		dst := filepath.Join(targetRoot, filepath.FromSlash(e.RelPath))
		if !overwrite {
			if _, err := os.Stat(dst); err == nil {
				sum.SkippedFiles++
				continue
			}
		}
		n, _, err := copyFileWithHash(src, dst, time.Unix(e.ModUnix, 0))
		if err != nil {
			sum.FailedFiles++
			continue
		}
		sum.RestoredFiles++
		sum.RestoredBytes += n
		if onProgress != nil {
			onProgress(BackupProgress{
				Phase:       "正在还原",
				CurrentFile: filepath.Base(dst),
				DoneFiles:   idx,
				TotalFiles:  total,
				CopiedBytes: sum.RestoredBytes,
			})
		}
	}
	sum.Duration = time.Since(start)
	return sum, nil
}

// BackupDiff summarizes how many files would be added, updated, or skipped by IncrementalBackup.
type BackupDiff struct {
	NewFiles       int
	ModifiedFiles  int
	UnchangedFiles int
	DeltaBytes     int64
	TotalBytes     int64
}

// CompareBackupDiff calculates what an incremental backup would copy without modifying any files.
func CompareBackupDiff(srcRoot, dstRoot string, scope BackupScope) (*BackupDiff, error) {
	srcRoot = filepath.Clean(srcRoot)
	dstRoot = filepath.Clean(dstRoot)
	if st, err := os.Stat(srcRoot); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("源目录无效: %s", srcRoot)
	}
	prev, _ := ReadBackupManifest(dstRoot)
	prevEntries := make(map[string]ManifestEntry)
	if prev != nil {
		prevEntries = prev.Entries
	}
	diff := &BackupDiff{}
	err := filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(srcRoot, p)
		if err != nil {
			return nil
		}
		if !shouldIncludeInBackup(ClassifyPath(rel), scope) {
			return nil
		}
		normRel := filepath.ToSlash(rel)
		size := info.Size()
		modUnix := info.ModTime().Unix()
		diff.TotalBytes += size
		if pe, ok := prevEntries[normRel]; ok {
			dstPath := filepath.Join(dstRoot, rel)
			if pe.Size == size && pe.ModUnix == modUnix {
				if st, err := os.Stat(dstPath); err == nil && st.Size() == size {
					diff.UnchangedFiles++
					return nil
				}
			}
			diff.ModifiedFiles++
			diff.DeltaBytes += size
			return nil
		}
		diff.NewFiles++
		diff.DeltaBytes += size
		return nil
	})
	if err != nil {
		return nil, err
	}
	return diff, nil
}

// VerifyResult reports the outcome of SHA-256 verification across all manifest entries.
type VerifyResult struct {
	TotalEntries   int
	VerifiedFiles  int
	MissingFiles   int
	CorruptedFiles int
	CorruptedPaths []string
	Duration       time.Duration
}

// VerifyBackupIntegrity hashes every file recorded in backupRoot's manifest and compares SHA-256 digests.
func VerifyBackupIntegrity(ctx context.Context, backupRoot string, onProgress func(BackupProgress)) (*VerifyResult, error) {
	start := time.Now()
	manifest, err := ReadBackupManifest(backupRoot)
	if err != nil {
		return nil, fmt.Errorf("未找到有效备份清单: %w", err)
	}
	res := &VerifyResult{TotalEntries: len(manifest.Entries)}
	idx := 0
	for _, e := range manifest.Entries {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		idx++
		fp := filepath.Join(backupRoot, filepath.FromSlash(e.RelPath))
		if _, err := os.Stat(fp); err != nil {
			res.MissingFiles++
			if len(res.CorruptedPaths) < 10 {
				res.CorruptedPaths = append(res.CorruptedPaths, e.RelPath+" (缺失)")
			}
			continue
		}
		digest, err := hashFull(ctx, fp)
		if err != nil || !equalFoldASCII(digest, e.SHA256) {
			res.CorruptedFiles++
			if len(res.CorruptedPaths) < 10 {
				res.CorruptedPaths = append(res.CorruptedPaths, e.RelPath+" (校验不匹配)")
			}
		} else {
			res.VerifiedFiles++
		}
		if onProgress != nil && (idx%10 == 0 || idx == res.TotalEntries) {
			onProgress(BackupProgress{
				Phase:       "正在校验 SHA-256",
				CurrentFile: filepath.Base(fp),
				DoneFiles:   idx,
				TotalFiles:  res.TotalEntries,
			})
		}
	}
	res.Duration = time.Since(start)
	return res, nil
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 32
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 32
		}
		if ca != cb {
			return false
		}
	}
	return true
}

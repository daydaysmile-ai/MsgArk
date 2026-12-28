//go:build windows

package storage

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modShell32           = windows.NewLazySystemDLL("shell32.dll")
	procSHFileOperationW = modShell32.NewProc("SHFileOperationW")
)

const (
	foDelete          = 0x0003
	fofSilent         = 0x0004
	fofNoConfirmation = 0x0010
	fofAllowUndo      = 0x0040
	fofNoErrorUI      = 0x0400
)

// shFileOpStructW matches Windows SHFILEOPSTRUCTW layout.
type shFileOpStructW struct {
	Hwnd                 uintptr
	Func                 uint32
	From                 *uint16
	To                   *uint16
	Flags                uint16
	AnyOperationsAborted int32
	NameMappings         uintptr
	ProgressTitle        *uint16
}

type CleanResult struct {
	Processed      int
	Skipped        int
	Failed         int
	Freed          int64
	Errors         []string
	SucceededPaths []string
}

// CleanProgress reports live progress during batch cleanup, deduplication, or file moves.
type CleanProgress struct {
	Phase       string
	Done        int
	Total       int
	Freed       int64
	CurrentFile string
}

const cleanProgressInterval = 80 * time.Millisecond

// MoveToRecycleBin sends paths to the Windows Recycle Bin in batches.
func MoveToRecycleBin(paths []string) (CleanResult, error) {
	return MoveToRecycleBinWithProgress(context.Background(), paths, nil)
}

// MoveToRecycleBinWithProgress sends paths to the Windows Recycle Bin in batches,
// checking ctx for cancellation and reporting throttled progress via onProgress.
func MoveToRecycleBinWithProgress(ctx context.Context, paths []string, onProgress func(CleanProgress)) (CleanResult, error) {
	var res CleanResult
	total := len(paths)
	done := 0
	var lastEmit time.Time
	emit := func(cur string, force bool) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && !lastEmit.IsZero() && now.Sub(lastEmit) < cleanProgressInterval {
			return
		}
		lastEmit = now
		onProgress(CleanProgress{
			Done:        done,
			Total:       total,
			Freed:       res.Freed,
			CurrentFile: filepath.Base(cur),
		})
	}
	if onProgress != nil {
		emit("", true)
	}
	const batchSize = 64
	for start := 0; start < total; start += batchSize {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		end := start + batchSize
		if end > total {
			end = total
		}
		var valid []string
		var batchBytes int64
		batchSkipped := 0
		for _, p := range paths[start:end] {
			st, err := os.Stat(p)
			if err != nil {
				res.Skipped++
				batchSkipped++
				continue
			}
			valid = append(valid, filepath.Clean(p))
			batchBytes += st.Size()
		}
		done += batchSkipped
		if len(valid) == 0 {
			emit("", false)
			continue
		}
		var utf16Buf []uint16
		var utfValid []string
		for _, p := range valid {
			u, err := syscall.UTF16FromString(p)
			if err != nil {
				res.Failed++
				done++
				res.Errors = append(res.Errors, err.Error())
				continue
			}
			utf16Buf = append(utf16Buf, u...)
			utfValid = append(utfValid, p)
		}
		if len(utfValid) == 0 {
			emit("", false)
			continue
		}
		utf16Buf = append(utf16Buf, 0) // double null terminator

		op := shFileOpStructW{
			Func:  foDelete,
			From:  &utf16Buf[0],
			Flags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI,
		}
		ret, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
		if ret != 0 || op.AnyOperationsAborted != 0 {
			// Fallback: retry individually so one locked file does not abort the batch.
			for _, p := range utfValid {
				if err := ctx.Err(); err != nil {
					return res, err
				}
				st, err := os.Stat(p)
				if err != nil {
					res.Skipped++
					done++
					emit(p, false)
					continue
				}
				u, err := syscall.UTF16FromString(p)
				if err != nil {
					res.Failed++
					done++
					emit(p, false)
					continue
				}
				u = append(u, 0)
				single := shFileOpStructW{
					Func:  foDelete,
					From:  &u[0],
					Flags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI,
				}
				r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&single)))
				if r != 0 {
					res.Failed++
					res.Errors = append(res.Errors, fmt.Sprintf("回收站删除失败 (%d): %s", r, filepath.Base(p)))
				} else {
					res.Processed++
					res.Freed += st.Size()
					res.SucceededPaths = append(res.SucceededPaths, p)
				}
				done++
				emit(p, false)
			}
			continue
		}
		res.Processed += len(utfValid)
		res.Freed += batchBytes
		res.SucceededPaths = append(res.SucceededPaths, utfValid...)
		done += len(utfValid)
		emit(utfValid[len(utfValid)-1], true)
	}
	emit("", true)
	return res, nil
}

// DeletePermanently deletes files directly from disk.
func DeletePermanently(paths []string) (CleanResult, error) {
	return DeletePermanentlyWithProgress(context.Background(), paths, nil)
}

// DeletePermanentlyWithProgress deletes files directly from disk with cancellation
// and throttled progress reporting.
func DeletePermanentlyWithProgress(ctx context.Context, paths []string, onProgress func(CleanProgress)) (CleanResult, error) {
	var res CleanResult
	total := len(paths)
	done := 0
	var lastEmit time.Time
	emit := func(cur string, force bool) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && !lastEmit.IsZero() && now.Sub(lastEmit) < cleanProgressInterval {
			return
		}
		lastEmit = now
		onProgress(CleanProgress{
			Done:        done,
			Total:       total,
			Freed:       res.Freed,
			CurrentFile: filepath.Base(cur),
		})
	}
	if onProgress != nil {
		emit("", true)
	}
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		st, err := os.Stat(p)
		if err != nil {
			res.Skipped++
			done++
			emit(p, false)
			continue
		}
		if err := os.Remove(p); err != nil {
			res.Failed++
			res.Errors = append(res.Errors, fmt.Sprintf("删除失败: %s (%v)", filepath.Base(p), err))
			done++
			emit(p, false)
			continue
		}
		res.Processed++
		res.Freed += st.Size()
		res.SucceededPaths = append(res.SucceededPaths, p)
		done++
		emit(p, false)
	}
	emit("", true)
	return res, nil
}

// HardlinkGroup specifies an explicit kept file and the duplicate paths to
// replace with NTFS hard links pointing to KeepPath.
type HardlinkGroup struct {
	KeepPath  string
	LinkPaths []string
}

// HardlinkDeduplicateTargets replaces each path in LinkPaths with an NTFS hard
// link to KeepPath, freeing disk space while keeping every path readable.
func HardlinkDeduplicateTargets(targets []HardlinkGroup) (CleanResult, error) {
	return HardlinkDeduplicateTargetsWithProgress(context.Background(), targets, nil)
}

// HardlinkDeduplicateTargetsWithProgress replaces each duplicate path with an NTFS
// hard link to KeepPath with cancellation and throttled progress reporting.
func HardlinkDeduplicateTargetsWithProgress(ctx context.Context, targets []HardlinkGroup, onProgress func(CleanProgress)) (CleanResult, error) {
	var res CleanResult
	total := 0
	for _, t := range targets {
		if t.KeepPath != "" {
			total += len(t.LinkPaths)
		}
	}
	done := 0
	var lastEmit time.Time
	emit := func(cur string, force bool) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && !lastEmit.IsZero() && now.Sub(lastEmit) < cleanProgressInterval {
			return
		}
		lastEmit = now
		onProgress(CleanProgress{
			Done:        done,
			Total:       total,
			Freed:       res.Freed,
			CurrentFile: filepath.Base(cur),
		})
	}
	if onProgress != nil {
		emit("", true)
	}
	for _, t := range targets {
		if t.KeepPath == "" || len(t.LinkPaths) == 0 {
			continue
		}
		keepInfo, err := os.Stat(t.KeepPath)
		if err != nil {
			res.Failed++
			res.Errors = append(res.Errors, fmt.Sprintf("保留文件缺失: %s", filepath.Base(t.KeepPath)))
			done += len(t.LinkPaths)
			emit(t.KeepPath, false)
			continue
		}
		keepVol := strings.ToUpper(filepath.VolumeName(t.KeepPath))
		for _, dupPath := range t.LinkPaths {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			dupInfo, err := os.Stat(dupPath)
			if err != nil {
				res.Skipped++
				done++
				emit(dupPath, false)
				continue
			}
			if os.SameFile(keepInfo, dupInfo) {
				res.Skipped++
				done++
				emit(dupPath, false)
				continue
			}
			if strings.ToUpper(filepath.VolumeName(dupPath)) != keepVol {
				res.Skipped++
				res.Errors = append(res.Errors, fmt.Sprintf("跨卷跳过: %s", filepath.Base(dupPath)))
				done++
				emit(dupPath, false)
				continue
			}
			tmpPath := dupPath + ".msgark.tmp"
			if err := os.Rename(dupPath, tmpPath); err != nil {
				res.Failed++
				res.Errors = append(res.Errors, fmt.Sprintf("替换失败(可能被占用): %s", filepath.Base(dupPath)))
				done++
				emit(dupPath, false)
				continue
			}
			if err := os.Link(t.KeepPath, dupPath); err != nil {
				_ = os.Rename(tmpPath, dupPath)
				res.Failed++
				res.Errors = append(res.Errors, fmt.Sprintf("创建硬链接失败: %s (%v)", filepath.Base(dupPath), err))
				done++
				emit(dupPath, false)
				continue
			}
			_ = os.Remove(tmpPath)
			res.Processed++
			res.Freed += dupInfo.Size()
			res.SucceededPaths = append(res.SucceededPaths, dupPath)
			done++
			emit(dupPath, false)
		}
	}
	emit("", true)
	return res, nil
}

// HardlinkDeduplicate replaces duplicate files with NTFS hard links to the kept file,
// freeing disk space while keeping every original path readable by WeChat.
func HardlinkDeduplicate(groups []DuplicateGroup) (CleanResult, error) {
	targets := make([]HardlinkGroup, 0, len(groups))
	for _, g := range groups {
		if len(g.Files) < 2 || g.KeepIndex < 0 || g.KeepIndex >= len(g.Files) {
			continue
		}
		links := make([]string, 0, len(g.Files)-1)
		for i, f := range g.Files {
			if i == g.KeepIndex {
				continue
			}
			links = append(links, f.Path)
		}
		targets = append(targets, HardlinkGroup{
			KeepPath:  g.Files[g.KeepIndex].Path,
			LinkPaths: links,
		})
	}
	return HardlinkDeduplicateTargets(targets)
}

// CollectDuplicatePaths returns all non-kept file paths from the provided groups.
func CollectDuplicatePaths(groups []DuplicateGroup) []string {
	var paths []string
	for _, g := range groups {
		for i, f := range g.Files {
			if i == g.KeepIndex {
				continue
			}
			paths = append(paths, f.Path)
		}
	}
	return paths
}

// CleanCache removes all files categorized as CatCache in the scan report.
func CleanCache(report *ScanReport, useRecycleBin bool) (CleanResult, error) {
	return CleanCacheWithProgress(context.Background(), report, useRecycleBin, nil)
}

// CleanCacheWithProgress removes all files categorized as CatCache with cancellation
// and throttled progress reporting.
func CleanCacheWithProgress(ctx context.Context, report *ScanReport, useRecycleBin bool, onProgress func(CleanProgress)) (CleanResult, error) {
	if report == nil || len(report.CacheFiles) == 0 {
		return CleanResult{}, nil
	}
	paths := make([]string, 0, len(report.CacheFiles))
	for _, f := range report.CacheFiles {
		paths = append(paths, f.Path)
	}
	if useRecycleBin {
		return MoveToRecycleBinWithProgress(ctx, paths, onProgress)
	}
	return DeletePermanentlyWithProgress(ctx, paths, onProgress)
}

// ValidateDeletableAccountDir ensures dirPath is a safe, specific WeChat account directory
// and never a drive root, user profile folder, system folder, or wrapper container folder.
func ValidateDeletableAccountDir(dirPath string) error {
	trimmed := strings.TrimSpace(dirPath)
	if trimmed == "" {
		return fmt.Errorf("账号目录路径为空")
	}
	abs, err := filepath.Abs(filepath.Clean(trimmed))
	if err != nil {
		return fmt.Errorf("无效的路径: %w", err)
	}
	// Reject drive roots (e.g. C:\ or D:\)
	if filepath.Dir(abs) == abs {
		return fmt.Errorf("出于安全保护，禁止删除磁盘根目录: %s", abs)
	}
	baseLower := strings.ToLower(filepath.Base(abs))
	if baseLower == "wechat files" || baseLower == "xwechat_files" {
		return fmt.Errorf("出于安全保护，禁止直接删除包装目录: %s", abs)
	}
	// Reject home, Documents, and top-level system directories.
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		homeAbs, _ := filepath.Abs(filepath.Clean(home))
		docsAbs := filepath.Join(homeAbs, "Documents")
		if strings.EqualFold(abs, homeAbs) || strings.EqualFold(abs, docsAbs) {
			return fmt.Errorf("出于安全保护，禁止删除用户主目录或文档目录: %s", abs)
		}
	}
	for _, env := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "PUBLIC"} {
		if v := os.Getenv(env); v != "" {
			if pAbs, err := filepath.Abs(filepath.Clean(v)); err == nil && strings.EqualFold(abs, pAbs) {
				return fmt.Errorf("出于安全保护，禁止删除系统目录: %s", abs)
			}
		}
	}
	st, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("目录不存在或无法访问: %w", err)
	}
	if !st.IsDir() {
		return fmt.Errorf("目标不是文件夹: %s", abs)
	}
	return nil
}

// DeleteAccountToRecycleBin moves an entire WeChat account folder (all chat records,
// databases, images, videos, files, and cache) into the Windows Recycle Bin.
func DeleteAccountToRecycleBin(dirPath string) error {
	if err := ValidateDeletableAccountDir(dirPath); err != nil {
		return err
	}
	abs, err := filepath.Abs(filepath.Clean(dirPath))
	if err != nil {
		return err
	}
	u, err := syscall.UTF16FromString(abs)
	if err != nil {
		return err
	}
	u = append(u, 0) // double null terminator required by SHFileOperationW

	op := shFileOpStructW{
		Func:  foDelete,
		From:  &u[0],
		Flags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI,
	}
	ret, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	if ret != 0 || op.AnyOperationsAborted != 0 {
		return fmt.Errorf("移入回收站失败 (code=%d)，请确认已完全退出微信且文件未被占用", ret)
	}
	if _, err := os.Stat(abs); !os.IsNotExist(err) {
		return fmt.Errorf("目录未能完整移入回收站，可能有文件正被微信或其他程序占用")
	}
	return nil
}

// MoveFilesToDir moves the given files into dstDir (supporting cross-volume moves
// and automatic filename collision suffixing so nothing is overwritten).
func MoveFilesToDir(paths []string, dstDir string) (CleanResult, error) {
	return MoveFilesToDirWithProgress(context.Background(), paths, dstDir, nil)
}

// MoveFilesToDirWithProgress moves files into dstDir with cancellation and progress reporting.
func MoveFilesToDirWithProgress(ctx context.Context, paths []string, dstDir string, onProgress func(CleanProgress)) (CleanResult, error) {
	var res CleanResult
	if strings.TrimSpace(dstDir) == "" {
		return res, fmt.Errorf("目标迁出目录为空")
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return res, fmt.Errorf("创建目标目录失败: %w", err)
	}
	total := len(paths)
	done := 0
	var lastEmit time.Time
	emit := func(cur string, force bool) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && !lastEmit.IsZero() && now.Sub(lastEmit) < cleanProgressInterval {
			return
		}
		lastEmit = now
		onProgress(CleanProgress{
			Done:        done,
			Total:       total,
			Freed:       res.Freed,
			CurrentFile: filepath.Base(cur),
		})
	}
	alwaysEmit := total <= 50
	if onProgress != nil {
		emit("", true)
	}
	for _, src := range paths {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		emit(src, alwaysEmit)
		st, err := os.Stat(src)
		if err != nil || st.IsDir() {
			res.Skipped++
			done++
			emit(src, alwaysEmit)
			continue
		}
		dst := uniqueDestPath(dstDir, filepath.Base(src))
		if err := os.Rename(src, dst); err != nil {
			// Cross-volume fallback: stream copy then remove source.
			if cpErr := moveCrossVolume(src, dst); cpErr != nil {
				res.Failed++
				res.Errors = append(res.Errors, fmt.Sprintf("迁出失败: %s (%v)", filepath.Base(src), cpErr))
				done++
				emit(src, alwaysEmit)
				continue
			}
		}
		res.Processed++
		res.Freed += st.Size()
		res.SucceededPaths = append(res.SucceededPaths, src)
		done++
		emit(src, alwaysEmit)
	}
	emit("", true)
	return res, nil
}

// MoveFilesToDirByMonth moves each file into a YYYY-MM subdirectory under dstDir
// based on its modification time.
func MoveFilesToDirByMonth(paths []string, dstDir string) (CleanResult, error) {
	return MoveFilesToDirByMonthWithProgress(context.Background(), paths, dstDir, nil)
}

// MoveFilesToDirByMonthWithProgress moves each file into a YYYY-MM subdirectory
// under dstDir with cancellation and progress reporting.
func MoveFilesToDirByMonthWithProgress(ctx context.Context, paths []string, dstDir string, onProgress func(CleanProgress)) (CleanResult, error) {
	var res CleanResult
	if strings.TrimSpace(dstDir) == "" {
		return res, fmt.Errorf("目标迁出目录为空")
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return res, fmt.Errorf("创建目标目录失败: %w", err)
	}
	total := len(paths)
	done := 0
	var lastEmit time.Time
	emit := func(cur string, force bool) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && !lastEmit.IsZero() && now.Sub(lastEmit) < cleanProgressInterval {
			return
		}
		lastEmit = now
		onProgress(CleanProgress{
			Done:        done,
			Total:       total,
			Freed:       res.Freed,
			CurrentFile: filepath.Base(cur),
		})
	}
	alwaysEmit := total <= 50
	if onProgress != nil {
		emit("", true)
	}
	for _, src := range paths {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		emit(src, alwaysEmit)
		st, err := os.Stat(src)
		if err != nil || st.IsDir() {
			res.Skipped++
			done++
			emit(src, alwaysEmit)
			continue
		}
		monthDir := filepath.Join(dstDir, st.ModTime().Format("2006-01"))
		if err := os.MkdirAll(monthDir, 0o755); err != nil {
			res.Failed++
			res.Errors = append(res.Errors, fmt.Sprintf("创建月份目录失败: %s (%v)", filepath.Base(src), err))
			done++
			emit(src, alwaysEmit)
			continue
		}
		dst := uniqueDestPath(monthDir, filepath.Base(src))
		if err := os.Rename(src, dst); err != nil {
			if cpErr := moveCrossVolume(src, dst); cpErr != nil {
				res.Failed++
				res.Errors = append(res.Errors, fmt.Sprintf("迁出失败: %s (%v)", filepath.Base(src), cpErr))
				done++
				emit(src, alwaysEmit)
				continue
			}
		}
		res.Processed++
		res.Freed += st.Size()
		res.SucceededPaths = append(res.SucceededPaths, src)
		done++
		emit(src, alwaysEmit)
	}
	emit("", true)
	return res, nil
}

func uniqueDestPath(dir, name string) string {
	candidate := filepath.Join(dir, name)
	if _, err := os.Stat(candidate); os.IsNotExist(err) {
		return candidate
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 10000; i++ {
		c := filepath.Join(dir, fmt.Sprintf("%s_%d%s", stem, i, ext))
		if _, err := os.Stat(c); os.IsNotExist(err) {
			return c
		}
	}
	return candidate
}

func moveCrossVolume(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".msgark.part"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, cpErr := io.Copy(out, in)
	clErr := out.Close()
	if cpErr != nil {
		_ = os.Remove(tmp)
		return cpErr
	}
	if clErr != nil {
		_ = os.Remove(tmp)
		return clErr
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Remove(src)
}

package storage

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// ExportScanReportCSV writes a UTF-8 BOM CSV space audit report (Excel-friendly)
// summarizing the scan overview, category breakdown, monthly usage, duplicates, and large files.
func ExportScanReportCSV(rep *ScanReport, dstPath string) error {
	if rep == nil {
		return fmt.Errorf("暂无可导出的扫描报告")
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return fmt.Errorf("创建导出目录失败: %w", err)
	}
	f, err := os.Create(dstPath)
	if err != nil {
		return fmt.Errorf("创建报告文件失败: %w", err)
	}
	defer f.Close()

	// Write UTF-8 BOM so Microsoft Excel detects Chinese characters properly.
	if _, err := f.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return err
	}

	w := csv.NewWriter(f)
	writeRow := func(cols ...string) error {
		return w.Write(cols)
	}

	_ = writeRow("【MsgArk 信舟 · 空间体检报告】")
	_ = writeRow("扫描目录", rep.Root)
	_ = writeRow("扫描时间", rep.ScannedAt.Format("2006-01-02 15:04:05"))
	_ = writeRow("文件总数", strconv.Itoa(rep.TotalFiles))
	_ = writeRow("总空间占用", FormatBytes(rep.TotalBytes))
	_ = writeRow("可清理缓存", FormatBytes(rep.CacheBytes))
	_ = writeRow("重复可释放", FormatBytes(rep.DuplicateBytes))
	_ = writeRow("大文件数量", strconv.Itoa(len(rep.LargeFiles)))
	_ = writeRow("哈希缓存命中", strconv.Itoa(rep.CacheHits))
	_ = writeRow()

	_ = writeRow("【分类空间占比】")
	_ = writeRow("分类", "文件数", "大小", "占比")
	for _, cs := range rep.CategoryStats {
		pct := "0.0%"
		if rep.TotalBytes > 0 {
			pct = fmt.Sprintf("%.1f%%", float64(cs.Bytes)*100/float64(rep.TotalBytes))
		}
		_ = writeRow(string(cs.Category), strconv.Itoa(cs.Count), FormatBytes(cs.Bytes), pct)
	}
	_ = writeRow()

	_ = writeRow("【按月占用分布】")
	_ = writeRow("月份", "文件数", "大小")
	for _, ms := range rep.MonthlyStats {
		_ = writeRow(ms.Month, strconv.Itoa(ms.Count), FormatBytes(ms.Bytes))
	}
	_ = writeRow()

	_ = writeRow("【重复文件分组（Top 500）】")
	_ = writeRow("文件名", "类型说明", "风险", "副本数", "单文件大小", "可释放空间", "最新修改时间", "代表路径")
	dupLimit := len(rep.DuplicateGroups)
	if dupLimit > 500 {
		dupLimit = 500
	}
	for i := 0; i < dupLimit; i++ {
		g := rep.DuplicateGroups[i]
		name, rel := "", ""
		if len(g.Files) > 0 {
			ki := g.KeepIndex
			if ki < 0 || ki >= len(g.Files) {
				ki = 0
			}
			name = g.Files[ki].Name
			rel = g.Files[ki].RelPath
		}
		_ = writeRow(
			name,
			g.Explanation.TypeLabel,
			g.Explanation.Risk.Label(),
			strconv.Itoa(len(g.Files)),
			FormatBytes(g.FileSize),
			FormatBytes(g.ReclaimableBytes),
			g.LatestModTime.Format("2006-01-02 15:04:05"),
			rel,
		)
	}
	_ = writeRow()

	_ = writeRow("【大文件清单（Top 500）】")
	_ = writeRow("文件名", "类型说明", "风险", "大小", "修改时间", "相对路径")
	largeLimit := len(rep.LargeFiles)
	if largeLimit > 500 {
		largeLimit = 500
	}
	for i := 0; i < largeLimit; i++ {
		item := rep.LargeFiles[i]
		_ = writeRow(
			item.Entry.Name,
			item.Explanation.TypeLabel,
			item.Explanation.Risk.Label(),
			FormatBytes(item.Entry.Size),
			item.Entry.ModTime.Format("2006-01-02 15:04:05"),
			item.Entry.RelPath,
		)
	}

	w.Flush()
	return w.Error()
}

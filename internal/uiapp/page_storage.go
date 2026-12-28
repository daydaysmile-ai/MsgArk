package uiapp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"msgark/internal/multiinstance"
	"msgark/internal/storage"
	"msgark/internal/winutil"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

const (
	dupColName = iota
	dupColType
	dupColRisk
	dupColCopies
	dupColFileSize
	dupColReclaim
	dupColModTime
)

type dupTreeRow struct {
	key      int
	groupIdx int
	fileIdx  int // -1 for group row, >=0 for child copy row
	depth    int
	isBranch bool
	expanded bool
}

func riskTone(r storage.RiskLevel) BadgeTone {
	switch r {
	case storage.RiskLow:
		return ToneSuccess
	case storage.RiskHigh:
		return ToneDanger
	default:
		return ToneWarning
	}
}

func ensureBoolSlice(buf []bool, n int) []bool {
	if len(buf) < n {
		next := make([]bool, n)
		copy(next, buf)
		return next
	}
	return buf
}

func (m *Model) scaleLen(v float32) float32 {
	scale := m.uiScale
	if scale <= 0 {
		scale = 1.0
	}
	return float32(math.Round(float64(v * scale)))
}

func (m *Model) renderFileInspector(theme gfx.Theme, fe storage.FileEntry, exp storage.FileExplanation) {
	m.requestPreview(fe.Path, fe.RelPath)
	pv, hasPv := m.previewCache[fe.Path]
	loading := m.previewLoading[fe.Path]

	extTag := strings.TrimPrefix(strings.ToUpper(filepath.Ext(fe.Name)), ".")
	if extTag == "" {
		extTag = "FILE"
	} else if len(extTag) > 5 {
		extTag = extTag[:5]
	}

	ui.Row().FillWidth().Pad(12).Gap(12).Items(ui.Center).
		Radius(theme.Metrics.RadiusControl).
		Background(theme.Muted.WithAlpha(0.45)).
		Border(1, theme.Border).
		Children(func() {
			tile := ui.Column().Size(68, 68).Shrink(0).Items(ui.Center).Justify(ui.Center).Gap(2).
				Radius(6).
				Background(theme.Card).
				Border(1, theme.Border).
				Hit(ui.ID(), "点击预览:"+fe.Name)
			if Interactive(tile, theme).Clicked() {
				m.openFilePreview(fe, exp)
			}
			tile.Children(func() {
				if hasPv && pv.hasBmp {
					ui.Image(pv.bmp).Size(68, 68).Radius(6)
				} else if loading {
					ui.Text("解码中").FontSize(theme.Metrics.FontSizeS).Muted()
				} else {
					ui.Text(extTag).FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightSemibold).Color(theme.Primary)
					ui.Text("预览").FontSize(theme.Metrics.FontSizeS).Muted()
				}
			})

			ui.Column().Grow(1).Gap(4).Children(func() {
				ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
					ui.Text("文件说明").Muted().FontSize(theme.Metrics.FontSizeS).Shrink(0)
					Badge(theme, riskTone(exp.Risk), exp.Risk.Label())
					Badge(theme, ToneNeutral, exp.TypeLabel)
					ui.Text(fe.Name).Weight(gfx.WeightMedium).Grow(1).Ellipsis()
					ui.Text("修改时间 " + fe.ModTime.Format("2006-01-02 15:04:05")).Muted().FontSize(theme.Metrics.FontSizeS).Shrink(0)
				})
				ui.Paragraph("影响："+exp.Impact+" 建议："+exp.Advice, 2).FontSize(theme.Metrics.FontSizeS).Muted()
				ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
					ui.Text("路径：" + fe.Path).FontSize(theme.Metrics.FontSizeS).Muted().Grow(1).Ellipsis()
					if hasPv && pv.note != "" {
						ui.Text(pv.note).FontSize(theme.Metrics.FontSizeS).Muted().Shrink(0)
					}
					if ui.Button("预览").Outline().Shrink(0).Clicked() {
						m.openFilePreview(fe, exp)
					}
					if ui.Button("加入白名单").Ghost().Shrink(0).Clicked() {
						m.addWhitelistAndNotify(fe.RelPath)
					}
				})
			})
		})
}

func (m *Model) startStorageScan() {
	if m.scanningStorage {
		return
	}
	root := strings.TrimSpace(m.storageRoot)
	if root == "" {
		m.toast("请选择目录", "请先选择一个微信账号数据目录（WeChat Files / xwechat_files）", ui.ToastWarning)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.scanCancel = cancel
	m.scanningStorage = true
	m.scanProgress = storage.ScanProgress{Phase: "准备扫描..."}
	whitelistSnap := append([]string(nil), m.settings.Whitelist...)
	opts := storage.ScanOptions{
		MinDupSize:   1024,
		MinLargeSize: 5 * 1024 * 1024,
		KeepOldest:   m.keepOldest,
		Whitelist:    whitelistSnap,
		CachePath:    storage.DefaultHashCachePath(),
	}
	go func() {
		report, err := storage.ScanAccount(ctx, root, opts, func(p storage.ScanProgress) {
			m.post(func() { m.scanProgress = p })
		})
		m.post(func() {
			m.scanningStorage = false
			m.scanCancel = nil
			if err != nil {
				if err == context.Canceled {
					m.storageStatus = "扫描已取消"
					return
				}
				m.storageStatus = fmt.Sprintf("扫描失败: %v", err)
				m.toast("扫描失败", err.Error(), ui.ToastError)
				return
			}
			m.scanReport = report
			m.dupSelection.Clear()
			m.dupFileChecks = nil
			m.largeSelection.Clear()
			m.largeInspectedIdx = -1
			m.monthSelection.Clear()
			m.selectedMonth = ""
			m.monthFilteredIdx = nil
			m.monthInspectedIdx = -1
			m.dupExpanded = make(map[int]bool)
			m.dupInspectedGroup = -1
			m.dupInspectedFile = -1
			m.ensureDupFileChecks()
			autoSelected := 0
			for i, g := range report.DuplicateGroups {
				if g.Explanation.Risk != storage.RiskHigh && !g.Explanation.IsEncryptedMedia {
					m.selectGroupDuplicates(i)
					autoSelected++
				}
			}
			if len(report.DuplicateGroups) > 0 {
				m.dupInspectedGroup = 0
			}
			extra := ""
			if report.WhitelistedSkipped > 0 {
				extra += fmt.Sprintf("，白名单跳过 %d 项", report.WhitelistedSkipped)
			}
			if report.CacheHits > 0 {
				extra += fmt.Sprintf("，缓存命中 %d 项", report.CacheHits)
			}
			m.storageStatus = fmt.Sprintf("扫描完成（%v）：重复 %d 组，大文件 %d 个%s（已智能预选 %d 组安全普通文件）",
				report.Duration.Round(1000000), len(report.DuplicateGroups), len(report.LargeFiles), extra, autoSelected)
			m.toast("扫描完成", fmt.Sprintf("重复 %d 组 / 大文件 %d 个", len(report.DuplicateGroups), len(report.LargeFiles)), ui.ToastSuccess)
		})
	}()
}

func (m *Model) ensureDupFileChecks() {
	if m.scanReport == nil {
		return
	}
	groups := m.scanReport.DuplicateGroups
	if len(m.dupFileChecks) != len(groups) {
		next := make([][]bool, len(groups))
		for i := range next {
			if i < len(m.dupFileChecks) {
				next[i] = m.dupFileChecks[i]
			}
		}
		m.dupFileChecks = next
	}
	for i, g := range groups {
		if len(m.dupFileChecks[i]) != len(g.Files) {
			row := make([]bool, len(g.Files))
			copy(row, m.dupFileChecks[i])
			m.dupFileChecks[i] = row
		}
	}
}

func (m *Model) isDupFileChecked(gi, fi int) bool {
	if gi < 0 || gi >= len(m.dupFileChecks) || fi < 0 || fi >= len(m.dupFileChecks[gi]) {
		return false
	}
	return m.dupFileChecks[gi][fi]
}

func (m *Model) dupGroupCheckedCount(gi int) int {
	if gi < 0 || gi >= len(m.dupFileChecks) {
		return 0
	}
	cnt := 0
	for _, c := range m.dupFileChecks[gi] {
		if c {
			cnt++
		}
	}
	return cnt
}

func (m *Model) selectGroupDuplicates(gi int) {
	m.ensureDupFileChecks()
	if m.scanReport == nil || gi < 0 || gi >= len(m.scanReport.DuplicateGroups) {
		return
	}
	g := m.scanReport.DuplicateGroups[gi]
	keep := g.KeepIndex
	if keep < 0 || keep >= len(g.Files) {
		keep = 0
	}
	for fi := range g.Files {
		m.dupFileChecks[gi][fi] = fi != keep
	}
}

func (m *Model) clearGroupChecks(gi int) {
	if gi < 0 || gi >= len(m.dupFileChecks) {
		return
	}
	for fi := range m.dupFileChecks[gi] {
		m.dupFileChecks[gi][fi] = false
	}
}

func (m *Model) clearAllDupChecks() {
	for gi := range m.dupFileChecks {
		for fi := range m.dupFileChecks[gi] {
			m.dupFileChecks[gi][fi] = false
		}
	}
}

func (m *Model) selectedDupStats() (fileCnt, groupCnt, allCheckedGroups, highCnt, encCnt int, totalBytes int64) {
	if m.scanReport == nil {
		return
	}
	for _, gi := range m.dupFilteredIdx {
		if gi < 0 || gi >= len(m.scanReport.DuplicateGroups) {
			continue
		}
		g := m.scanReport.DuplicateGroups[gi]
		gChecked := 0
		for fi, fe := range g.Files {
			if !m.isDupFileChecked(gi, fi) {
				continue
			}
			gChecked++
			fileCnt++
			totalBytes += fe.Size
			exp := storage.ExplainFile(fe.RelPath)
			if exp.Risk == storage.RiskHigh {
				highCnt++
			}
			if exp.IsEncryptedMedia {
				encCnt++
			}
		}
		if gChecked > 0 {
			groupCnt++
			if gChecked == len(g.Files) {
				allCheckedGroups++
			}
		}
	}
	return
}

func (m *Model) collectSelectedDupPaths() []string {
	if m.scanReport == nil {
		return nil
	}
	var paths []string
	for _, gi := range m.dupFilteredIdx {
		if gi < 0 || gi >= len(m.scanReport.DuplicateGroups) {
			continue
		}
		g := m.scanReport.DuplicateGroups[gi]
		for fi, fe := range g.Files {
			if m.isDupFileChecked(gi, fi) {
				paths = append(paths, fe.Path)
			}
		}
	}
	return paths
}

func (m *Model) collectSelectedHardlinkGroups() (targets []storage.HardlinkGroup, skippedAllChecked int) {
	if m.scanReport == nil {
		return nil, 0
	}
	for _, gi := range m.dupFilteredIdx {
		if gi < 0 || gi >= len(m.scanReport.DuplicateGroups) {
			continue
		}
		g := m.scanReport.DuplicateGroups[gi]
		var linkPaths []string
		keepPath := ""
		if g.KeepIndex >= 0 && g.KeepIndex < len(g.Files) && !m.isDupFileChecked(gi, g.KeepIndex) {
			keepPath = g.Files[g.KeepIndex].Path
		}
		for fi, fe := range g.Files {
			if m.isDupFileChecked(gi, fi) {
				linkPaths = append(linkPaths, fe.Path)
			} else if keepPath == "" {
				keepPath = fe.Path
			}
		}
		if len(linkPaths) == 0 {
			continue
		}
		if keepPath == "" {
			skippedAllChecked++
			continue
		}
		targets = append(targets, storage.HardlinkGroup{
			KeepPath:  keepPath,
			LinkPaths: linkPaths,
		})
	}
	return targets, skippedAllChecked
}

func (m *Model) toggleSort(col int) {
	if m.dupSortCol == col {
		m.dupSortDesc = !m.dupSortDesc
		return
	}
	m.dupSortCol = col
	m.dupSortDesc = col != dupColName && col != dupColType
}

func cmpTime(a, b time.Time) int {
	if a.Before(b) {
		return -1
	}
	if a.After(b) {
		return 1
	}
	return 0
}

func matchesLargeTypeFilter(name string, filter int) bool {
	if filter == 0 {
		return true
	}
	ext := strings.ToLower(filepath.Ext(name))
	isVideo := ext == ".mp4" || ext == ".mov" || ext == ".mkv" || ext == ".avi" || ext == ".wmv" || ext == ".webm" || ext == ".flv"
	isDoc := ext == ".pdf" || ext == ".doc" || ext == ".docx" || ext == ".xls" || ext == ".xlsx" || ext == ".ppt" || ext == ".pptx" || ext == ".txt" || ext == ".md" || ext == ".csv"
	isArchive := ext == ".zip" || ext == ".rar" || ext == ".7z" || ext == ".tar" || ext == ".gz" || ext == ".bz2" || ext == ".xz"
	isInstaller := ext == ".exe" || ext == ".msi" || ext == ".dmg" || ext == ".pkg" || ext == ".apk" || ext == ".iso"
	switch filter {
	case 1:
		return isVideo
	case 2:
		return isDoc
	case 3:
		return isArchive
	case 4:
		return isInstaller
	case 5:
		return !isVideo && !isDoc && !isArchive && !isInstaller
	default:
		return true
	}
}

func (m *Model) applyCleanResultToReport(removedPaths, hardlinkedPaths []string) {
	if m.scanReport == nil {
		return
	}
	storage.PruneScanReport(m.scanReport, removedPaths, hardlinkedPaths)
	m.dupFileChecks = nil
	m.ensureDupFileChecks()
	m.largeSelection.Clear()
	m.monthSelection.Clear()
	m.dupInspectedGroup = -1
	m.dupInspectedFile = -1
	m.largeInspectedIdx = -1
	m.monthInspectedIdx = -1
	if m.selectedMonth != "" {
		found := false
		for _, ms := range m.scanReport.MonthlyStats {
			if ms.Month == m.selectedMonth {
				found = true
				break
			}
		}
		if !found {
			m.selectedMonth = ""
		}
	}
}

func (m *Model) startExportReport() {
	if m.scanReport == nil {
		m.toast("暂无扫描数据", "请先执行一次扫描后再导出体检报告", ui.ToastWarning)
		return
	}
	rep := m.scanReport
	m.pickFolder("选择空间体检报告导出目录", func(dir string) {
		name := fmt.Sprintf("MsgArk-空间体检报告-%s.csv", time.Now().Format("20060102-150405"))
		dstPath := filepath.Join(dir, name)
		go func() {
			err := storage.ExportScanReportCSV(rep, dstPath)
			m.post(func() {
				if err != nil {
					m.toast("导出报告失败", err.Error(), ui.ToastError)
					return
				}
				m.toast("已导出空间体检报告", dstPath, ui.ToastSuccess)
			})
		}()
	})
}

func (m *Model) sortedFilteredGroupIndices() []int {
	if m.scanReport == nil {
		return nil
	}
	needle := strings.ToLower(strings.TrimSpace(m.dupFilter))
	indices := make([]int, 0, len(m.scanReport.DuplicateGroups))
	for i, g := range m.scanReport.DuplicateGroups {
		if needle != "" {
			matched := strings.Contains(strings.ToLower(g.Explanation.TypeLabel), needle) ||
				strings.Contains(strings.ToLower(g.Explanation.Risk.Label()), needle)
			if !matched {
				for _, f := range g.Files {
					if strings.Contains(strings.ToLower(f.RelPath), needle) {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
		}
		indices = append(indices, i)
	}

	sort.SliceStable(indices, func(a, b int) bool {
		ga := m.scanReport.DuplicateGroups[indices[a]]
		gb := m.scanReport.DuplicateGroups[indices[b]]
		var c int
		switch m.dupSortCol {
		case dupColName:
			na, nb := "", ""
			if len(ga.Files) > 0 && ga.KeepIndex < len(ga.Files) {
				na = strings.ToLower(ga.Files[ga.KeepIndex].Name)
			}
			if len(gb.Files) > 0 && gb.KeepIndex < len(gb.Files) {
				nb = strings.ToLower(gb.Files[gb.KeepIndex].Name)
			}
			c = cmp.Compare(na, nb)
		case dupColType:
			c = cmp.Compare(ga.Explanation.TypeLabel, gb.Explanation.TypeLabel)
		case dupColRisk:
			c = cmp.Compare(ga.Explanation.Risk, gb.Explanation.Risk)
		case dupColCopies:
			c = cmp.Compare(len(ga.Files), len(gb.Files))
		case dupColFileSize:
			c = cmp.Compare(ga.FileSize, gb.FileSize)
		case dupColModTime:
			c = cmpTime(ga.LatestModTime, gb.LatestModTime)
		default:
			c = cmp.Compare(ga.ReclaimableBytes, gb.ReclaimableBytes)
		}
		if m.dupSortDesc {
			return c > 0
		}
		return c < 0
	})
	return indices
}

func isMigrateRelPath(rel string) bool {
	norm := strings.ToLower(filepath.ToSlash(rel))
	return strings.Contains(norm, "/migrate/") || strings.HasPrefix(norm, "business/migrate")
}

func (m *Model) applySmartSelect(preset string) {
	if m.scanReport == nil {
		return
	}
	m.ensureDupFileChecks()
	m.clearAllDupChecks()
	pickedGroups := 0
	pickedFiles := 0
	staleCutoff := time.Now().Add(-30 * 24 * time.Hour)
	for _, idx := range m.dupFilteredIdx {
		g := m.scanReport.DuplicateGroups[idx]
		switch preset {
		case "recommended":
			if g.Explanation.IsEncryptedMedia {
				continue
			}
			if g.Explanation.Risk != storage.RiskHigh {
				m.selectGroupDuplicates(idx)
				cnt := m.dupGroupCheckedCount(idx)
				if cnt > 0 {
					pickedGroups++
					pickedFiles += cnt
				}
				continue
			}
			// Mixed group optimization: if a primary non-high-risk copy exists
			// alongside stale (>30d) migrate copies, check only the stale migrate copies.
			hasSafeCopy := false
			for _, fe := range g.Files {
				if storage.ExplainFile(fe.RelPath).Risk != storage.RiskHigh && !isMigrateRelPath(fe.RelPath) {
					hasSafeCopy = true
					break
				}
			}
			if hasSafeCopy {
				groupChecked := 0
				for fi, fe := range g.Files {
					if isMigrateRelPath(fe.RelPath) && fe.ModTime.Before(staleCutoff) {
						m.dupFileChecks[idx][fi] = true
						groupChecked++
					}
				}
				if groupChecked > 0 {
					pickedGroups++
					pickedFiles += groupChecked
				}
			}
		case "large":
			if g.Explanation.Risk != storage.RiskHigh && g.ReclaimableBytes >= 10*1024*1024 {
				m.selectGroupDuplicates(idx)
				cnt := m.dupGroupCheckedCount(idx)
				if cnt > 0 {
					pickedGroups++
					pickedFiles += cnt
				}
			}
		case "dat":
			if g.Explanation.IsEncryptedMedia {
				m.selectGroupDuplicates(idx)
				cnt := m.dupGroupCheckedCount(idx)
				if cnt > 0 {
					pickedGroups++
					pickedFiles += cnt
				}
			}
		case "safe_all":
			if g.Explanation.Risk != storage.RiskHigh {
				m.selectGroupDuplicates(idx)
				cnt := m.dupGroupCheckedCount(idx)
				if cnt > 0 {
					pickedGroups++
					pickedFiles += cnt
				}
			}
		case "migrate":
			groupChecked := 0
			for fi, fe := range g.Files {
				if isMigrateRelPath(fe.RelPath) {
					m.dupFileChecks[idx][fi] = true
					groupChecked++
				}
			}
			if groupChecked > 0 {
				pickedGroups++
				pickedFiles += groupChecked
			}
		}
	}
	if pickedFiles == 0 {
		if preset == "recommended" {
			m.toast("没有可自动勾选的安全普通文件", "当前剩余多为纯迁移目录或 .dat 加密图，可按需点「仅勾迁移」或「加密图(.dat)」+「硬链接去重」", ui.ToastWarning)
		} else {
			m.toast("未找到符合条件的重复项", "当前筛选条件下没有可勾选的文件，可切换其他快捷预设", ui.ToastInfo)
		}
		return
	}
	switch preset {
	case "recommended":
		m.toast("智能推荐已勾选", fmt.Sprintf("已勾选 %d 组中的 %d 个待删副本（均保留正式文件）", pickedGroups, pickedFiles), ui.ToastInfo)
	case "large":
		m.toast("大文件筛选已勾选", fmt.Sprintf("已勾选 %d 组中的 %d 个 ≥10MB 安全副本", pickedGroups, pickedFiles), ui.ToastInfo)
	case "dat":
		m.toast("已勾选加密图片/缩略图", fmt.Sprintf("已勾选 %d 组中的 %d 个 .dat，推荐点击「硬链接去重」避免裂图", pickedGroups, pickedFiles), ui.ToastWarning)
	case "safe_all":
		m.toast("已全选安全项", fmt.Sprintf("已勾选 %d 组中的 %d 个待删副本（已排除高风险目录）", pickedGroups, pickedFiles), ui.ToastInfo)
	case "migrate":
		m.toast("已勾选迁移目录副本", fmt.Sprintf("已勾选 %d 组中的 %d 个 migrate 目录文件（请确认已完成微信迁移）", pickedGroups, pickedFiles), ui.ToastWarning)
	}
}

func (m *Model) addWhitelistAndNotify(rule string) {
	if m.settings.AddWhitelist(rule) {
		m.saveSettings()
		m.toast("已加入白名单", "下次扫描将跳过："+rule, ui.ToastSuccess)
	} else {
		m.toast("已在白名单中", rule, ui.ToastInfo)
	}
}

func (m *Model) beginCleanOp(phase string, total int) (context.Context, func(storage.CleanProgress)) {
	ctx, cancel := context.WithCancel(context.Background())
	m.cleaning = true
	m.cleanCancel = cancel
	m.cleanProgress = storage.CleanProgress{Phase: phase, Total: total}
	m.storageStatus = phase
	onProg := func(p storage.CleanProgress) {
		p.Phase = phase
		m.post(func() {
			m.cleanProgress = p
		})
	}
	return ctx, onProg
}

func (m *Model) startDupCleanup(mode string) {
	if m.cleaning || m.deletingAccount || m.scanReport == nil {
		return
	}
	var targets []storage.HardlinkGroup
	var skippedAll int
	var paths []string
	total := 0
	phase := "正在移入回收站..."
	actionLabel := "重复文件移入回收站"
	detailLabel := ""

	switch mode {
	case "hardlink":
		targets, skippedAll = m.collectSelectedHardlinkGroups()
		if len(targets) == 0 {
			if skippedAll > 0 {
				m.toast("无法硬链接", "所选分组均勾选了全部副本，请至少取消勾选 1 份保留，或改用移入回收站", ui.ToastWarning)
			} else {
				m.toast("未勾选文件", "请先勾选要处理的重复文件", ui.ToastWarning)
			}
			return
		}
		for _, t := range targets {
			total += len(t.LinkPaths)
		}
		phase = "正在硬链接去重..."
		actionLabel = "硬链接去重"
		detailLabel = fmt.Sprintf("%d 组硬链接去重", len(targets))
	case "permanent":
		paths = m.collectSelectedDupPaths()
		if len(paths) == 0 {
			m.toast("未勾选文件", "请先勾选要彻底删除的重复文件", ui.ToastWarning)
			return
		}
		total = len(paths)
		phase = "正在彻底删除重复文件..."
		actionLabel = "彻底删除重复文件"
		detailLabel = fmt.Sprintf("%d 个已勾选文件", len(paths))
	default:
		paths = m.collectSelectedDupPaths()
		if len(paths) == 0 {
			m.toast("未勾选文件", "请先勾选要移入回收站的重复文件", ui.ToastWarning)
			return
		}
		total = len(paths)
		detailLabel = fmt.Sprintf("%d 个已勾选文件", len(paths))
	}

	ctx, onProg := m.beginCleanOp(phase, total)
	go func() {
		var res storage.CleanResult
		var err error
		switch mode {
		case "hardlink":
			res, err = storage.HardlinkDeduplicateTargetsWithProgress(ctx, targets, onProg)
		case "permanent":
			res, err = storage.DeletePermanentlyWithProgress(ctx, paths, onProg)
		default:
			res, err = storage.MoveToRecycleBinWithProgress(ctx, paths, onProg)
		}
		m.post(func() {
			m.cleaning = false
			m.cleanCancel = nil
			if errors.Is(err, context.Canceled) {
				if res.Processed > 0 {
					m.settings.RecordCleanup(actionLabel+"（已取消）", detailLabel, res.Processed, res.Freed)
					m.saveSettings()
					if mode == "hardlink" {
						m.applyCleanResultToReport(nil, res.SucceededPaths)
					} else {
						m.applyCleanResultToReport(res.SucceededPaths, nil)
					}
				}
				msg := fmt.Sprintf("已取消：此前已完成 %d 个文件（释放 %s）", res.Processed, storage.FormatBytes(res.Freed))
				m.storageStatus = msg
				m.toast("已停止操作", msg, ui.ToastInfo)
				return
			}
			if err != nil {
				m.toast("清理失败", err.Error(), ui.ToastError)
				return
			}
			msg := fmt.Sprintf("已处理 %d 个文件，释放 %s", res.Processed, storage.FormatBytes(res.Freed))
			if res.Failed > 0 {
				msg += fmt.Sprintf("，失败 %d 个", res.Failed)
			}
			if res.Skipped > 0 {
				msg += fmt.Sprintf("，跳过 %d 个", res.Skipped)
			}
			if skippedAll > 0 {
				msg += fmt.Sprintf("，另有 %d 组因全选未保留已跳过硬链接", skippedAll)
			}
			m.settings.RecordCleanup(actionLabel, detailLabel, res.Processed, res.Freed)
			m.saveSettings()
			if mode == "hardlink" {
				m.applyCleanResultToReport(nil, res.SucceededPaths)
			} else {
				m.applyCleanResultToReport(res.SucceededPaths, nil)
			}
			m.storageStatus = msg
			m.toast("去重完成", msg, ui.ToastSuccess)
		})
	}()
}

func (m *Model) startCleanCache() {
	if m.cleaning || m.deletingAccount || m.scanReport == nil {
		return
	}
	rep := m.scanReport
	ctx, onProg := m.beginCleanOp("正在清理缓存（移入回收站）...", len(rep.CacheFiles))
	go func() {
		res, err := storage.CleanCacheWithProgress(ctx, rep, true, onProg)
		m.post(func() {
			m.cleaning = false
			m.cleanCancel = nil
			if errors.Is(err, context.Canceled) {
				if res.Processed > 0 {
					m.settings.RecordCleanup("清理缓存（已取消）", rep.Root, res.Processed, res.Freed)
					m.saveSettings()
					m.applyCleanResultToReport(res.SucceededPaths, nil)
				}
				msg := fmt.Sprintf("已取消缓存清理：此前已清理 %d 个文件（释放 %s）", res.Processed, storage.FormatBytes(res.Freed))
				m.storageStatus = msg
				m.toast("已停止操作", msg, ui.ToastInfo)
				return
			}
			if err != nil {
				m.toast("清理缓存失败", err.Error(), ui.ToastError)
				return
			}
			msg := fmt.Sprintf("已清理 %d 个缓存文件，释放 %s", res.Processed, storage.FormatBytes(res.Freed))
			m.settings.RecordCleanup("清理缓存（回收站）", rep.Root, res.Processed, res.Freed)
			m.saveSettings()
			m.applyCleanResultToReport(res.SucceededPaths, nil)
			m.storageStatus = msg
			m.toast("缓存清理完成", msg, ui.ToastSuccess)
		})
	}()
}

func (m *Model) startLargeAction(mode, dstDir string) {
	if m.cleaning || m.deletingAccount || m.scanReport == nil {
		return
	}
	var paths []string
	for _, idx := range m.largeFilteredIdx {
		if idx >= 0 && idx < len(m.scanReport.LargeFiles) && m.largeSelection.Has(idx) {
			paths = append(paths, m.scanReport.LargeFiles[idx].Entry.Path)
		}
	}
	if len(paths) == 0 {
		m.toast("未勾选大文件", "请先勾选要处理的大文件", ui.ToastWarning)
		return
	}
	byMonth := m.largeMoveByMonth
	actionLabel := "大文件移入回收站"
	phase := "正在将大文件移入回收站..."
	if mode == "move" {
		actionLabel = "大文件迁出归档"
		phase = "正在迁出大文件..."
	}
	ctx, onProg := m.beginCleanOp(phase, len(paths))
	go func() {
		var res storage.CleanResult
		var err error
		if mode == "move" {
			if byMonth {
				res, err = storage.MoveFilesToDirByMonthWithProgress(ctx, paths, dstDir, onProg)
			} else {
				res, err = storage.MoveFilesToDirWithProgress(ctx, paths, dstDir, onProg)
			}
		} else {
			res, err = storage.MoveToRecycleBinWithProgress(ctx, paths, onProg)
		}
		m.post(func() {
			m.cleaning = false
			m.cleanCancel = nil
			if errors.Is(err, context.Canceled) {
				if res.Processed > 0 {
					m.settings.RecordCleanup(actionLabel+"（已取消）", dstDir, res.Processed, res.Freed)
					m.saveSettings()
					m.applyCleanResultToReport(res.SucceededPaths, nil)
				}
				msg := fmt.Sprintf("已取消：此前已完成 %d 个文件（%s）", res.Processed, storage.FormatBytes(res.Freed))
				m.storageStatus = msg
				m.toast("已停止操作", msg, ui.ToastInfo)
				return
			}
			if err != nil {
				m.toast("处理失败", err.Error(), ui.ToastError)
				return
			}
			msg := fmt.Sprintf("%s完成：处理 %d 个文件，释放/迁出 %s", actionLabel, res.Processed, storage.FormatBytes(res.Freed))
			m.settings.RecordCleanup(actionLabel, dstDir, res.Processed, res.Freed)
			m.saveSettings()
			m.applyCleanResultToReport(res.SucceededPaths, nil)
			m.storageStatus = msg
			m.toast("操作完成", msg, ui.ToastSuccess)
		})
	}()
}

func (m *Model) startCleanMonth(ms storage.MonthStat) {
	if m.cleaning || m.deletingAccount || len(ms.Files) == 0 {
		return
	}
	paths := make([]string, 0, len(ms.Files))
	for _, f := range ms.Files {
		paths = append(paths, f.Path)
	}
	ctx, onProg := m.beginCleanOp(fmt.Sprintf("正在清理 %s 文件（移入回收站）...", ms.Month), len(paths))
	go func() {
		res, err := storage.MoveToRecycleBinWithProgress(ctx, paths, onProg)
		m.post(func() {
			m.cleaning = false
			m.cleanCancel = nil
			if errors.Is(err, context.Canceled) {
				if res.Processed > 0 {
					m.settings.RecordCleanup("按月清理（已取消）", ms.Month, res.Processed, res.Freed)
					m.saveSettings()
					m.applyCleanResultToReport(res.SucceededPaths, nil)
				}
				msg := fmt.Sprintf("已取消清理 %s：此前已处理 %d 个文件（释放 %s）", ms.Month, res.Processed, storage.FormatBytes(res.Freed))
				m.storageStatus = msg
				m.toast("已停止操作", msg, ui.ToastInfo)
				return
			}
			if err != nil {
				m.toast("按月清理失败", err.Error(), ui.ToastError)
				return
			}
			msg := fmt.Sprintf("已将 %s 的 %d 个文件移入回收站，释放 %s", ms.Month, res.Processed, storage.FormatBytes(res.Freed))
			m.settings.RecordCleanup("按月清理（回收站）", ms.Month, res.Processed, res.Freed)
			m.saveSettings()
			m.applyCleanResultToReport(res.SucceededPaths, nil)
			m.storageStatus = msg
			m.toast("按月清理完成", msg, ui.ToastSuccess)
		})
	}()
}

func (m *Model) startMoveMonth(ms storage.MonthStat, dstDir string) {
	if m.cleaning || m.deletingAccount || len(ms.Files) == 0 {
		return
	}
	paths := make([]string, 0, len(ms.Files))
	for _, f := range ms.Files {
		paths = append(paths, f.Path)
	}
	ctx, onProg := m.beginCleanOp(fmt.Sprintf("正在迁出 %s 文件...", ms.Month), len(paths))
	go func() {
		res, err := storage.MoveFilesToDirWithProgress(ctx, paths, dstDir, onProg)
		m.post(func() {
			m.cleaning = false
			m.cleanCancel = nil
			if errors.Is(err, context.Canceled) {
				if res.Processed > 0 {
					m.settings.RecordCleanup("按月迁出（已取消）", ms.Month+" -> "+dstDir, res.Processed, res.Freed)
					m.saveSettings()
					m.applyCleanResultToReport(res.SucceededPaths, nil)
				}
				msg := fmt.Sprintf("已取消迁出 %s：此前已迁出 %d 个文件（%s）", ms.Month, res.Processed, storage.FormatBytes(res.Freed))
				m.storageStatus = msg
				m.toast("已停止操作", msg, ui.ToastInfo)
				return
			}
			if err != nil {
				m.toast("按月迁出失败", err.Error(), ui.ToastError)
				return
			}
			msg := fmt.Sprintf("已迁出 %s 的 %d 个文件（%s）至 %s", ms.Month, res.Processed, storage.FormatBytes(res.Freed), dstDir)
			m.settings.RecordCleanup("按月迁出归档", ms.Month+" -> "+dstDir, res.Processed, res.Freed)
			m.saveSettings()
			m.applyCleanResultToReport(res.SucceededPaths, nil)
			m.storageStatus = msg
			m.toast("迁出完成", msg, ui.ToastSuccess)
		})
	}()
}

func (m *Model) startMonthSelectedAction(ms storage.MonthStat, mode, dstDir string) {
	if m.cleaning || m.deletingAccount || len(ms.Files) == 0 {
		return
	}
	var paths []string
	for _, idx := range m.monthFilteredIdx {
		if idx >= 0 && idx < len(ms.Files) && m.monthSelection.Has(idx) {
			paths = append(paths, ms.Files[idx].Path)
		}
	}
	if len(paths) == 0 {
		m.toast("未勾选文件", "请先勾选要处理的本月文件", ui.ToastWarning)
		return
	}
	actionLabel := "月度明细移入回收站"
	detail := ms.Month
	phase := "正在将本月所选文件移入回收站..."
	if mode == "move" {
		actionLabel = "月度明细迁出归档"
		detail = ms.Month + " -> " + dstDir
		phase = "正在迁出本月所选文件..."
	}
	ctx, onProg := m.beginCleanOp(phase, len(paths))
	go func() {
		var res storage.CleanResult
		var err error
		if mode == "move" {
			res, err = storage.MoveFilesToDirWithProgress(ctx, paths, dstDir, onProg)
		} else {
			res, err = storage.MoveToRecycleBinWithProgress(ctx, paths, onProg)
		}
		m.post(func() {
			m.cleaning = false
			m.cleanCancel = nil
			if errors.Is(err, context.Canceled) {
				if res.Processed > 0 {
					m.settings.RecordCleanup(actionLabel+"（已取消）", detail, res.Processed, res.Freed)
					m.saveSettings()
					m.applyCleanResultToReport(res.SucceededPaths, nil)
				}
				msg := fmt.Sprintf("已取消：此前已完成 %d 个文件（%s）", res.Processed, storage.FormatBytes(res.Freed))
				m.storageStatus = msg
				m.toast("已停止操作", msg, ui.ToastInfo)
				return
			}
			if err != nil {
				m.toast("处理失败", err.Error(), ui.ToastError)
				return
			}
			msg := fmt.Sprintf("%s完成：处理 %d 个文件，释放/迁出 %s", actionLabel, res.Processed, storage.FormatBytes(res.Freed))
			m.settings.RecordCleanup(actionLabel, detail, res.Processed, res.Freed)
			m.saveSettings()
			m.applyCleanResultToReport(res.SucceededPaths, nil)
			m.storageStatus = msg
			m.toast("操作完成", msg, ui.ToastSuccess)
		})
	}()
}

func (m *Model) startDeleteAccount() {
	if m.deletingAccount {
		return
	}
	target := m.deleteAccountTarget
	if strings.TrimSpace(target.Path) == "" {
		return
	}
	m.deletingAccount = true
	m.storageStatus = fmt.Sprintf("正在将账号「%s」全部记录移入回收站...", target.DisplayName)
	go func() {
		err := storage.DeleteAccountToRecycleBin(target.Path)
		m.post(func() {
			m.deletingAccount = false
			if err != nil {
				m.storageStatus = "删除失败: " + err.Error()
				m.toast("删除账号失败", err.Error(), ui.ToastError)
				return
			}
			m.settings.RecordCleanup("删除整个账号（回收站）", target.DisplayName, 1, 0)
			m.saveSettings()
			if m.scanReport != nil && strings.EqualFold(m.scanReport.Root, target.Path) {
				m.scanReport = nil
				m.dupSelection.Clear()
				m.dupFileChecks = nil
				m.largeSelection.Clear()
				m.largeInspectedIdx = -1
				m.monthSelection.Clear()
				m.selectedMonth = ""
				m.monthFilteredIdx = nil
				m.monthInspectedIdx = -1
				m.dupFilteredIdx = nil
				m.dupExpanded = make(map[int]bool)
				m.dupInspectedGroup = -1
			}
			m.accounts = storage.DiscoverAccounts()
			if len(m.accounts) == 0 {
				m.selectedAccount = 0
				m.storageRoot = ""
				m.backupAccountIdx = 0
				m.backupSrc = ""
			} else {
				if m.selectedAccount >= len(m.accounts) {
					m.selectedAccount = len(m.accounts) - 1
				}
				m.storageRoot = m.accounts[m.selectedAccount].Path
				if m.backupAccountIdx >= len(m.accounts) {
					m.backupAccountIdx = len(m.accounts) - 1
				}
				if strings.EqualFold(m.backupSrc, target.Path) {
					m.backupSrc = m.accounts[m.backupAccountIdx].Path
				}
			}
			msg := fmt.Sprintf("已将账号「%s」的全部记录移入 Windows 回收站", target.DisplayName)
			m.storageStatus = msg
			m.toast("账号已移入回收站", target.Path, ui.ToastSuccess)
		})
	}()
}

func (m *Model) renderSortHeader(theme gfx.Theme, col int, title string, width float32, grow bool) {
	label := title
	if m.dupSortCol == col {
		if m.dupSortDesc {
			label = title + " ↓"
		} else {
			label = title + " ↑"
		}
	}
	cell := ui.Row().Height(28).Items(ui.Center).Radius(theme.Metrics.RadiusControl).
		Hit(ui.ID(), "排序:"+title)
	if grow {
		cell.Grow(1)
	} else {
		cell.Width(width).Shrink(0)
	}
	cell = Interactive(cell, theme)
	if cell.Clicked() {
		m.toggleSort(col)
	}
	cell.Children(func() {
		t := ui.Text(label).FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium).Ellipsis()
		if m.dupSortCol == col {
			t.Color(theme.Primary)
		} else {
			t.Muted()
		}
	})
}

func (m *Model) renderStoragePage(theme gfx.Theme) {
	SectionHeader(theme, "空间分析、清理与重复去重", "自动识别微信 4.x / 3.x 账号目录，支持重复去重、大文件专清、按月分布、图片预览与白名单")

	// Account selector & scan trigger
	CardSurface(theme, func() {
		ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Children(func() {
			ui.Text("目标账号目录").Weight(gfx.WeightMedium)
			ui.Checkbox(&m.keepOldest, "去重时保留最早文件（默认智能保留主目录最新）")
		})
		if len(m.accounts) > 0 {
			idxs := make([]int, len(m.accounts))
			for i := range m.accounts {
				idxs[i] = i
			}
			sel := m.selectedAccount
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text("已探测账号").Muted().FontSize(theme.Metrics.FontSizeS).Shrink(0)
				ui.Select(&sel, idxs, func(i int) string { return m.accounts[i].DisplayName }).Grow(1).MinWidth(260)
				ui.Text(fmt.Sprintf("共 %d 个", len(m.accounts))).Muted().FontSize(theme.Metrics.FontSizeS).Shrink(0)
				delAccBtn := ui.Button("删除该账号").Danger().Shrink(0)
				if m.scanningStorage || m.cleaning || m.deletingAccount {
					delAccBtn = delAccBtn.Disabled(true)
				}
				if delAccBtn.Clicked() && !m.scanningStorage && !m.cleaning && !m.deletingAccount {
					if m.selectedAccount >= 0 && m.selectedAccount < len(m.accounts) {
						m.deleteAccountTarget = m.accounts[m.selectedAccount]
						procs, _ := multiinstance.ListWeChatProcesses()
						m.deleteAccountWXRunning = len(procs) > 0
						m.confirmDeleteAccount = true
					}
				}
			})
			if sel != m.selectedAccount && sel >= 0 && sel < len(m.accounts) {
				m.selectedAccount = sel
				m.storageRoot = m.accounts[sel].Path
			}
		}
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.TextField(&m.storageRoot, "账号数据目录", "例如 D:\\微信数据\\xwechat_files\\wxid_xxx").Grow(1)
			if ui.Button("选择目录").Outline().Shrink(0).Clicked() {
				m.pickFolder("选择微信账号数据目录", func(dir string) {
					m.storageRoot = dir
				})
			}
			if ui.Button("打开").Ghost().Shrink(0).Clicked() && m.storageRoot != "" {
				_ = winutil.OpenInExplorer(m.storageRoot)
			}
			scanBtn := ui.Button("开始扫描").Primary().Shrink(0)
			if m.scanningStorage || m.cleaning || m.deletingAccount {
				scanBtn = scanBtn.Disabled(true)
			}
			if scanBtn.Clicked() && !m.scanningStorage && !m.cleaning && !m.deletingAccount {
				m.startStorageScan()
			}
		})

		if m.scanningStorage {
			frac := float32(-1)
			if m.scanProgress.TotalFiles > 0 {
				frac = float32(m.scanProgress.ScannedFiles) / float32(m.scanProgress.TotalFiles)
			}
			detail := fmt.Sprintf("已扫描 %d 项 (%s)", m.scanProgress.ScannedFiles, storage.FormatBytes(m.scanProgress.ScannedBytes))
			ProgressRow(theme, m.scanProgress.Phase, detail, frac, func() {
				if m.scanCancel != nil {
					m.scanCancel()
				}
			})
		} else if m.storageStatus != "" {
			ui.Text(m.storageStatus).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
		}
	})

	// KPI stat cards
	totalBytes, cacheBytes, dupBytes, largeCnt := "—", "—", "—", "—"
	if m.scanReport != nil {
		totalBytes = storage.FormatBytes(m.scanReport.TotalBytes)
		cacheBytes = storage.FormatBytes(m.scanReport.CacheBytes)
		dupBytes = storage.FormatBytes(m.scanReport.DuplicateBytes)
		largeCnt = fmt.Sprintf("%d 个", len(m.scanReport.LargeFiles))
	}
	ui.Row().FillWidth().Gap(12).Children(func() {
		StatCard(theme, "总空间占用", totalBytes, "全目录统计", gfx.RGB(59, 130, 246), gfx.RGB(37, 99, 235))
		StatCard(theme, "可清理缓存", cacheBytes, "临时/缩略图缓存/日志", gfx.RGB(245, 158, 11), gfx.RGB(217, 119, 6))
		StatCard(theme, "重复可释放", dupBytes, "三级 SHA-256 校验", gfx.RGB(16, 185, 129), gfx.RGB(5, 150, 105))
		StatCard(theme, "大文件 (≥5MB)", largeCnt, fmt.Sprintf("累计已释放 %s", storage.FormatBytes(m.settings.TotalFreedBytes())), gfx.RGB(139, 92, 246), gfx.RGB(124, 58, 237))
	})

	// Category breakdown
	if m.scanReport != nil {
		CardSurface(theme, func() {
			ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Children(func() {
				ui.Text("空间分类占比").Weight(gfx.WeightMedium)
				cleanBtn := ui.Button("一键清理缓存").Outline()
				if m.cleaning || m.deletingAccount || len(m.scanReport.CacheFiles) == 0 {
					cleanBtn = cleanBtn.Disabled(true)
				}
				if cleanBtn.Clicked() && !m.cleaning && !m.deletingAccount && len(m.scanReport.CacheFiles) > 0 {
					m.confirmCleanCache = true
				}
			})
			ui.Column().FillWidth().Gap(8).Children(func() {
				for _, cs := range m.scanReport.CategoryStats {
					ui.Key("cat_" + string(cs.Category))
					var frac float32
					if m.scanReport.TotalBytes > 0 {
						frac = float32(cs.Bytes) / float32(m.scanReport.TotalBytes)
					}
					ui.Row().FillWidth().Gap(12).Items(ui.Center).Children(func() {
						ui.Text(string(cs.Category)).Width(88).FontSize(theme.Metrics.FontSizeS)
						ui.Progress(frac).Grow(1).Height(8).Label(string(cs.Category))
						ui.Text(fmt.Sprintf("%s (%d)", storage.FormatBytes(cs.Bytes), cs.Count)).Width(150).FontSize(theme.Metrics.FontSizeS).Muted()
					})
				}
			})
		})
	}

	// Sub-navigation tabs
	tabs := []int{0, 1, 2}
	ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Gap(8).Children(func() {
		ui.Tabs(&m.storageTab, tabs, func(t int) string {
			switch t {
			case 1:
				return "大文件专清"
			case 2:
				return "按月分布与日志"
			default:
				return "重复文件去重"
			}
		})
		ui.Row().Gap(8).Shrink(0).Children(func() {
			expBtn := ui.Button("导出报告").Outline()
			if m.scanReport == nil {
				expBtn = expBtn.Disabled(true)
			}
			if expBtn.Clicked() && m.scanReport != nil {
				m.startExportReport()
			}
			if ui.Button(fmt.Sprintf("白名单 (%d)", len(m.settings.Whitelist))).Outline().Clicked() {
				m.confirmWhitelist = true
			}
			if ui.Button("安全说明").Outline().Clicked() {
				m.confirmSafetyGuide = true
			}
		})
	})

	switch m.storageTab {
	case 1:
		m.renderLargeFilesCard(theme)
	case 2:
		m.renderMonthlyAndHistoryCards(theme)
	default:
		m.renderDuplicatesCard(theme)
	}
}

func (m *Model) renderDuplicatesCard(theme gfx.Theme) {
	CardSurface(theme, func() {
		filterW := m.winWidth * 0.22
		if filterW < 220 {
			filterW = 220
		} else if filterW > 340 {
			filterW = 340
		}
		ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Gap(8).Children(func() {
			ui.Text("重复文件分组（勾选 = 删除/去重，不勾 = 保留，点击展开副本）").Weight(gfx.WeightMedium)
			ui.TextField(&m.dupFilter, "筛选重复文件", "文件名 / 路径 / 类型 / 风险").Width(filterW)
		})

		if m.scanReport == nil {
			EmptyState(theme, "尚未扫描", "点击上方「开始扫描」检测缓存垃圾、大文件与重复接收的文件/图片/视频。")
			return
		}
		if len(m.scanReport.DuplicateGroups) == 0 {
			EmptyState(theme, "没有发现重复文件", "当前目录非常整洁。")
			return
		}

		m.dupFilteredIdx = m.sortedFilteredGroupIndices()
		m.ensureDupFileChecks()

		// Smart selection & tree expand/collapse toolbar
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Flow().Grow(1).Gap(6).Children(func() {
				if ui.Button("智能推荐").Outline().Shrink(0).Clicked() {
					m.applySmartSelect("recommended")
				}
				if ui.Button("大文件≥10MB").Ghost().Shrink(0).Clicked() {
					m.applySmartSelect("large")
				}
				if ui.Button("加密图(.dat)").Ghost().Shrink(0).Clicked() {
					m.applySmartSelect("dat")
				}
				if ui.Button("全选安全项").Ghost().Shrink(0).Clicked() {
					m.applySmartSelect("safe_all")
				}
				if ui.Button("仅勾迁移").Ghost().Shrink(0).Clicked() {
					m.applySmartSelect("migrate")
				}
				if ui.Button("清空").Ghost().Shrink(0).Clicked() {
					m.clearAllDupChecks()
				}
			})
			ui.Row().Gap(4).Shrink(0).Items(ui.Center).Children(func() {
				if ui.Button("全部展开").Ghost().Shrink(0).Clicked() {
					for _, gi := range m.dupFilteredIdx {
						m.dupExpanded[gi] = true
					}
				}
				if ui.Button("全部折叠").Ghost().Shrink(0).Clicked() {
					m.dupExpanded = make(map[int]bool)
				}
			})
		})

		cbW := m.scaleLen(24)
		typeW := m.scaleLen(116)
		riskW := m.scaleLen(66)
		copiesW := m.scaleLen(54)
		fileSizeW := m.scaleLen(84)
		reclaimW := m.scaleLen(84)
		timeW := m.scaleLen(124)
		actionW := m.scaleLen(162)

		// Sortable column header bar (aligned with ui.Tree branch rows: PadLeft(24)+PadLeft(4)=28, PadRight(8)+PadRight(12)=20)
		checkedGrpCnt := 0
		for _, gi := range m.dupFilteredIdx {
			if m.dupGroupCheckedCount(gi) > 0 {
				checkedGrpCnt++
			}
		}
		allGrpChecked := len(m.dupFilteredIdx) > 0 && checkedGrpCnt == len(m.dupFilteredIdx)
		someGrpChecked := checkedGrpCnt > 0 && !allGrpChecked
		m.dupHeaderCheck = allGrpChecked

		ui.Row().FillWidth().PadLeft(28).PadRight(20).Gap(6).Items(ui.Center).
			Radius(theme.Metrics.RadiusControl).
			Background(theme.Muted.WithAlpha(0.55)).
			Children(func() {
				ui.Row().Width(cbW).Shrink(0).Items(ui.Center).Children(func() {
					if ui.Checkbox(&m.dupHeaderCheck, "").Mixed(someGrpChecked).Changed() {
						if allGrpChecked {
							for _, gi := range m.dupFilteredIdx {
								m.clearGroupChecks(gi)
							}
						} else {
							for _, gi := range m.dupFilteredIdx {
								m.selectGroupDuplicates(gi)
							}
						}
					}
				})
				m.renderSortHeader(theme, dupColName, "文件名 / 副本路径", 0, true)
				m.renderSortHeader(theme, dupColType, "类型说明", typeW, false)
				m.renderSortHeader(theme, dupColRisk, "风险", riskW, false)
				m.renderSortHeader(theme, dupColCopies, "副本", copiesW, false)
				m.renderSortHeader(theme, dupColFileSize, "单文件", fileSizeW, false)
				m.renderSortHeader(theme, dupColReclaim, "可释放", reclaimW, false)
				m.renderSortHeader(theme, dupColModTime, "修改时间", timeW, false)
			})

		// Flatten visible tree rows
		rows := make([]dupTreeRow, 0, len(m.dupFilteredIdx)*2)
		for _, gi := range m.dupFilteredIdx {
			g := m.scanReport.DuplicateGroups[gi]
			exp := m.dupExpanded[gi]
			rows = append(rows, dupTreeRow{
				key:      gi*10000 + 1,
				groupIdx: gi,
				fileIdx:  -1,
				depth:    0,
				isBranch: true,
				expanded: exp,
			})
			if exp {
				for fi := range g.Files {
					rows = append(rows, dupTreeRow{
						key:      gi*10000 + fi + 2,
						groupIdx: gi,
						fileIdx:  fi,
						depth:    1,
						isBranch: false,
					})
				}
			}
		}

		scale := m.uiScale
		if scale <= 0 {
			scale = 1.0
		}
		m.dupTree.RowHeight = float32(math.Round(float64(34 * scale)))
		m.dupTree.Indent = 20
		m.dupTree.Key = func(i int) int {
			if i >= 0 && i < len(rows) {
				return rows[i].key
			}
			return i
		}
		m.dupTree.Node = func(i int) ui.TreeNode {
			if i < 0 || i >= len(rows) {
				return ui.TreeNode{}
			}
			r := rows[i]
			return ui.TreeNode{
				Depth:    r.depth,
				Branch:   r.isBranch,
				Expanded: r.expanded,
				Selected: r.groupIdx == m.dupInspectedGroup && r.fileIdx == m.dupInspectedFile,
			}
		}

		tableH := m.winHeight - 580
		if tableH < 260 {
			tableH = 260
		}
		m.dupCheckBuf = ensureBoolSlice(m.dupCheckBuf, len(m.scanReport.DuplicateGroups))
		ui.Tree(&m.dupTree, len(rows), func(i int) string {
			if i < 0 || i >= len(rows) {
				return ""
			}
			r := rows[i]
			g := m.scanReport.DuplicateGroups[r.groupIdx]
			if r.fileIdx < 0 {
				return g.Files[g.KeepIndex].Name
			}
			return g.Files[r.fileIdx].RelPath
		}, func(i int) {
			if i < 0 || i >= len(rows) {
				return
			}
			r := rows[i]
			g := &m.scanReport.DuplicateGroups[r.groupIdx]
			if r.fileIdx < 0 {
				keep := g.Files[g.KeepIndex]
				checkedCnt := m.dupGroupCheckedCount(r.groupIdx)
				m.dupCheckBuf[r.groupIdx] = checkedCnt > 0
				isMixed := checkedCnt > 0 && checkedCnt < len(g.Files)-1
				ui.Row().FillWidth().Gap(6).Items(ui.Center).PadLeft(4).PadRight(12).Children(func() {
					ui.Row().Width(cbW).Shrink(0).Items(ui.Center).Children(func() {
						if ui.Checkbox(&m.dupCheckBuf[r.groupIdx], "").Mixed(isMixed).Changed() {
							if checkedCnt > 0 {
								m.clearGroupChecks(r.groupIdx)
							} else {
								m.selectGroupDuplicates(r.groupIdx)
							}
						}
					})
					ui.Text(keep.Name).Grow(1).Ellipsis().Weight(gfx.WeightMedium)
					ui.Text(g.Explanation.TypeLabel).Width(typeW).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
					ui.Row().Width(riskW).Shrink(0).Items(ui.Center).Children(func() {
						Badge(theme, riskTone(g.Explanation.Risk), g.Explanation.Risk.Label())
					})
					cntTxt := ui.Text(fmt.Sprintf("%d/%d", checkedCnt, len(g.Files))).Width(copiesW).Shrink(0).FontSize(theme.Metrics.FontSizeS)
					if checkedCnt > 0 {
						cntTxt.Color(theme.Primary)
					} else {
						cntTxt.Muted()
					}
					ui.Text(storage.FormatBytes(g.FileSize)).Width(fileSizeW).Shrink(0).FontSize(theme.Metrics.FontSizeS)
					ui.Text(storage.FormatBytes(g.ReclaimableBytes)).Width(reclaimW).Shrink(0).FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium)
					ui.Text(g.LatestModTime.Format("2006-01-02 15:04")).Width(timeW).Shrink(0).FontSize(theme.Metrics.FontSizeS).Muted()
				})
				return
			}

			fe := g.Files[r.fileIdx]
			fexp := storage.ExplainFile(fe.RelPath)
			ui.Row().FillWidth().Gap(6).Items(ui.Center).PadLeft(4).PadRight(12).Children(func() {
				ui.Row().Width(cbW).Shrink(0).Items(ui.Center).Children(func() {
					_ = ui.Checkbox(&m.dupFileChecks[r.groupIdx][r.fileIdx], "").Changed()
				})
				ui.Text(fe.RelPath).Grow(1).Ellipsis().FontSize(theme.Metrics.FontSizeS)
				ui.Text(fexp.TypeLabel).Width(typeW).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
				ui.Text(fe.ModTime.Format("2006-01-02 15:04")).Width(timeW).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS)
				ui.Text(storage.FormatBytes(fe.Size)).Width(fileSizeW).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS)
				ui.Row().Width(actionW).Shrink(0).Gap(2).Items(ui.Center).Children(func() {
					if ui.Button("预览").Ghost().Shrink(0).Clicked() {
						m.openFilePreview(fe, fexp)
					}
					if ui.Button("定位").Ghost().Shrink(0).Clicked() {
						_ = winutil.RevealInExplorer(fe.Path)
					}
					if ui.Button("忽略").Ghost().Shrink(0).Clicked() {
						m.addWhitelistAndNotify(fe.RelPath)
					}
				})
			})
		}).FillWidth().Height(tableH).AlwaysScrollbars()

		if idx, ok := m.dupTree.Toggled(); ok && idx >= 0 && idx < len(rows) {
			gi := rows[idx].groupIdx
			m.dupExpanded[gi] = !m.dupExpanded[gi]
			m.dupInspectedGroup = gi
			m.dupInspectedFile = -1
		}
		if idx, ok := m.dupTree.Chosen(); ok && idx >= 0 && idx < len(rows) {
			r := rows[idx]
			m.dupInspectedGroup = r.groupIdx
			m.dupInspectedFile = r.fileIdx
			if r.isBranch {
				m.dupExpanded[r.groupIdx] = !m.dupExpanded[r.groupIdx]
			}
		}

		// Inline file explanation & thumbnail preview inspector
		inspIdx := m.dupInspectedGroup
		if (inspIdx < 0 || inspIdx >= len(m.scanReport.DuplicateGroups)) && len(m.dupFilteredIdx) > 0 {
			inspIdx = m.dupFilteredIdx[0]
		}
		if inspIdx >= 0 && inspIdx < len(m.scanReport.DuplicateGroups) {
			g := m.scanReport.DuplicateGroups[inspIdx]
			fe := g.Files[g.KeepIndex]
			exp := g.Explanation
			if m.dupInspectedGroup == inspIdx && m.dupInspectedFile >= 0 && m.dupInspectedFile < len(g.Files) {
				fe = g.Files[m.dupInspectedFile]
				exp = storage.ExplainFile(fe.RelPath)
			}
			m.renderFileInspector(theme, fe, exp)
		}

		// Cleanup action bar
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			fileCnt, groupCnt, allCheckedGroups, highCnt, encCnt, selBytes := m.selectedDupStats()
			if fileCnt > 0 {
				summary := fmt.Sprintf("已勾选 %d 个文件（%d 组，预计释放 %s）", fileCnt, groupCnt, storage.FormatBytes(selBytes))
				if allCheckedGroups > 0 {
					summary += fmt.Sprintf("（含 %d 组全选未保留）", allCheckedGroups)
				} else if highCnt > 0 {
					summary += fmt.Sprintf("（含 %d 个高风险）", highCnt)
				} else if encCnt > 0 {
					summary += fmt.Sprintf("（含 %d 个 .dat，推荐硬链接）", encCnt)
				}
				ui.Text(summary).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
			} else {
				ui.Text("勾选要删除/去重的文件（不勾的保留），或点击「智能推荐」").Muted().FontSize(theme.Metrics.FontSizeS)
			}
			ui.Spacer()
			busy := m.cleaning || m.deletingAccount
			recycleBtn := ui.Button(fmt.Sprintf("移入回收站 (%d)", fileCnt)).Outline()
			hardlinkBtn := ui.Button("硬链接去重（推荐）").Primary()
			permBtn := ui.Button("彻底删除").Danger()
			if busy {
				recycleBtn = recycleBtn.Disabled(true)
				hardlinkBtn = ui.Button("处理中...").Primary().Disabled(true)
				permBtn = permBtn.Disabled(true)
			} else if fileCnt == 0 {
				recycleBtn = recycleBtn.Disabled(true)
				hardlinkBtn = hardlinkBtn.Disabled(true)
				permBtn = permBtn.Disabled(true)
			}
			if recycleBtn.Clicked() && !busy && fileCnt > 0 {
				if highCnt > 0 || encCnt > 0 || allCheckedGroups > 0 {
					m.confirmRecycleRisk = true
				} else {
					m.startDupCleanup("recycle")
				}
			}
			if hardlinkBtn.Clicked() && !busy && fileCnt > 0 {
				m.startDupCleanup("hardlink")
			}
			if permBtn.Clicked() && !busy && fileCnt > 0 {
				m.confirmHardDelete = true
			}
		})
	})
}

func (m *Model) renderLargeFilesCard(theme gfx.Theme) {
	CardSurface(theme, func() {
		ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Gap(8).Children(func() {
			ui.Text("大文件专清（支持移入回收站或迁出归档）").Weight(gfx.WeightMedium)
			ui.TextField(&m.largeFilter, "筛选大文件", "按文件名/路径/类型筛选").Width(240)
		})

		if m.scanReport == nil {
			EmptyState(theme, "尚未扫描", "请先点击上方「开始扫描」识别大体积文件。")
			return
		}

		// Threshold, age & type filters
		ui.Row().FillWidth().Gap(12).Items(ui.Center).Children(func() {
			ui.Text("大小").Muted().FontSize(theme.Metrics.FontSizeS).Shrink(0)
			sizes := []int{5, 20, 50, 100}
			ui.Choice(&m.largeMinMB, sizes, func(mb int) string { return fmt.Sprintf("≥%dMB", mb) })
			ui.Text("时间").Muted().FontSize(theme.Metrics.FontSizeS).Shrink(0)
			ages := []int{0, 1, 2, 3}
			ui.Choice(&m.largeAgeFilter, ages, func(a int) string {
				switch a {
				case 1:
					return "半年前"
				case 2:
					return "1年前"
				case 3:
					return "2年前"
				default:
					return "全部"
				}
			})
		})

		minBytes := int64(m.largeMinMB) * 1024 * 1024
		var cutoff time.Time
		now := time.Now()
		switch m.largeAgeFilter {
		case 1:
			cutoff = now.AddDate(0, -6, 0)
		case 2:
			cutoff = now.AddDate(-1, 0, 0)
		case 3:
			cutoff = now.AddDate(-2, 0, 0)
		}
		needle := strings.ToLower(strings.TrimSpace(m.largeFilter))

		var filteredBytes int64
		m.largeFilteredIdx = m.largeFilteredIdx[:0]
		for i, item := range m.scanReport.LargeFiles {
			if item.Entry.Size < minBytes {
				continue
			}
			if !cutoff.IsZero() && item.Entry.ModTime.After(cutoff) {
				continue
			}
			if !matchesLargeTypeFilter(item.Entry.Name, m.largeTypeFilter) {
				continue
			}
			if needle != "" &&
				!strings.Contains(strings.ToLower(item.Entry.RelPath), needle) &&
				!strings.Contains(strings.ToLower(item.Explanation.TypeLabel), needle) {
				continue
			}
			m.largeFilteredIdx = append(m.largeFilteredIdx, i)
			filteredBytes += item.Entry.Size
		}

		ui.Row().FillWidth().Gap(12).Items(ui.Center).Justify(ui.Between).Children(func() {
			ui.Row().Gap(8).Items(ui.Center).Children(func() {
				ui.Text("类型").Muted().FontSize(theme.Metrics.FontSizeS).Shrink(0)
				types := []int{0, 1, 2, 3, 4, 5}
				ui.Choice(&m.largeTypeFilter, types, func(t int) string {
					switch t {
					case 1:
						return "视频"
					case 2:
						return "文档"
					case 3:
						return "压缩包"
					case 4:
						return "安装包"
					case 5:
						return "其他"
					default:
						return "全部"
					}
				})
			})
			ui.Text(fmt.Sprintf("当前显示 %d 个 · %s", len(m.largeFilteredIdx), storage.FormatBytes(filteredBytes))).Muted().FontSize(theme.Metrics.FontSizeS).Shrink(0)
		})

		if len(m.largeFilteredIdx) == 0 {
			EmptyState(theme, "没有符合条件的大文件", "可尝试调小体积阈值、切换类型或放宽时间范围。")
			return
		}

		sort.SliceStable(m.largeFilteredIdx, func(a, b int) bool {
			ia := m.scanReport.LargeFiles[m.largeFilteredIdx[a]]
			ib := m.scanReport.LargeFiles[m.largeFilteredIdx[b]]
			var c int
			switch m.largeSortCol {
			case 1:
				c = cmpTime(ia.Entry.ModTime, ib.Entry.ModTime)
			case 2:
				c = cmp.Compare(ia.Explanation.Risk, ib.Explanation.Risk)
			case 3:
				c = cmp.Compare(strings.ToLower(ia.Entry.Name), strings.ToLower(ib.Entry.Name))
			default:
				c = cmp.Compare(ia.Entry.Size, ib.Entry.Size)
			}
			if m.largeSortDesc {
				return c > 0
			}
			return c < 0
		})

		toggleLargeSort := func(col int) {
			if m.largeSortCol == col {
				m.largeSortDesc = !m.largeSortDesc
			} else {
				m.largeSortCol = col
				m.largeSortDesc = col != 3
			}
		}

		cbW := m.scaleLen(24)
		typeW := m.scaleLen(112)
		riskW := m.scaleLen(66)
		sizeW := m.scaleLen(88)
		timeW := m.scaleLen(124)
		actionW := m.scaleLen(162)

		// Aligned header bar (matches ui.Tree non-branch rows: PadLeft(0)+PadLeft(4)=4, PadRight(8)+PadRight(12)=20)
		largeCheckedCnt := 0
		for _, idx := range m.largeFilteredIdx {
			if m.largeSelection.Has(idx) {
				largeCheckedCnt++
			}
		}
		allLargeChecked := len(m.largeFilteredIdx) > 0 && largeCheckedCnt == len(m.largeFilteredIdx)
		someLargeChecked := largeCheckedCnt > 0 && !allLargeChecked
		m.largeHeaderCheck = allLargeChecked

		ui.Row().FillWidth().PadLeft(4).PadRight(20).Gap(6).Items(ui.Center).
			Radius(theme.Metrics.RadiusControl).Background(theme.Muted.WithAlpha(0.55)).
			Children(func() {
				ui.Row().Width(cbW).Shrink(0).Items(ui.Center).Children(func() {
					if ui.Checkbox(&m.largeHeaderCheck, "").Mixed(someLargeChecked).Changed() {
						if allLargeChecked {
							for _, idx := range m.largeFilteredIdx {
								m.largeSelection.Remove(idx)
							}
						} else {
							for _, idx := range m.largeFilteredIdx {
								m.largeSelection.Add(idx)
							}
						}
					}
				})
				hdr := func(col int, title string, w float32, grow bool) {
					lbl := title
					if m.largeSortCol == col {
						if m.largeSortDesc {
							lbl += " ↓"
						} else {
							lbl += " ↑"
						}
					}
					c := ui.Row().Height(28).Items(ui.Center).Hit(ui.ID(), "大文件排序:"+title)
					if grow {
						c.Grow(1)
					} else {
						c.Width(w).Shrink(0)
					}
					if Interactive(c, theme).Clicked() {
						toggleLargeSort(col)
					}
					c.Children(func() {
						t := ui.Text(lbl).FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium)
						if m.largeSortCol == col {
							t.Color(theme.Primary)
						} else {
							t.Muted()
						}
					})
				}
				hdr(3, "文件名", 0, true)
				ui.Text("类型说明").Width(typeW).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS)
				hdr(2, "风险", riskW, false)
				hdr(0, "大小", sizeW, false)
				hdr(1, "修改时间", timeW, false)
				ui.Text("操作").Width(actionW).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS)
			})

		m.largeTree.RowHeight = m.scaleLen(34)
		m.largeTree.Key = func(i int) int {
			if i >= 0 && i < len(m.largeFilteredIdx) {
				return m.largeFilteredIdx[i] + 1
			}
			return i
		}
		m.largeTree.Node = func(i int) ui.TreeNode {
			if i < 0 || i >= len(m.largeFilteredIdx) {
				return ui.TreeNode{}
			}
			return ui.TreeNode{
				Selected: m.largeFilteredIdx[i] == m.largeInspectedIdx,
			}
		}

		tableH := m.winHeight - 580
		if tableH < 260 {
			tableH = 260
		}
		m.largeCheckBuf = ensureBoolSlice(m.largeCheckBuf, len(m.scanReport.LargeFiles))
		ui.Tree(&m.largeTree, len(m.largeFilteredIdx), func(i int) string {
			if i < 0 || i >= len(m.largeFilteredIdx) {
				return ""
			}
			return m.scanReport.LargeFiles[m.largeFilteredIdx[i]].Entry.Name
		}, func(i int) {
			if i < 0 || i >= len(m.largeFilteredIdx) {
				return
			}
			origIdx := m.largeFilteredIdx[i]
			item := m.scanReport.LargeFiles[origIdx]
			m.largeCheckBuf[origIdx] = m.largeSelection.Has(origIdx)
			ui.Row().FillWidth().Gap(6).Items(ui.Center).PadLeft(4).PadRight(12).Children(func() {
				ui.Row().Width(cbW).Shrink(0).Items(ui.Center).Children(func() {
					if ui.Checkbox(&m.largeCheckBuf[origIdx], "").Changed() {
						if m.largeCheckBuf[origIdx] {
							m.largeSelection.Add(origIdx)
						} else {
							m.largeSelection.Remove(origIdx)
						}
					}
				})
				ui.Text(item.Entry.Name).Grow(1).Ellipsis().FontSize(theme.Metrics.FontSizeS)
				ui.Text(item.Explanation.TypeLabel).Width(typeW).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
				ui.Row().Width(riskW).Shrink(0).Items(ui.Center).Children(func() {
					Badge(theme, riskTone(item.Explanation.Risk), item.Explanation.Risk.Label())
				})
				ui.Text(storage.FormatBytes(item.Entry.Size)).Width(sizeW).Shrink(0).Weight(gfx.WeightMedium).FontSize(theme.Metrics.FontSizeS)
				ui.Text(item.Entry.ModTime.Format("2006-01-02 15:04")).Width(timeW).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS)
				ui.Row().Width(actionW).Shrink(0).Gap(2).Items(ui.Center).Children(func() {
					if ui.Button("预览").Ghost().Shrink(0).Clicked() {
						m.largeInspectedIdx = origIdx
						m.openFilePreview(item.Entry, item.Explanation)
					}
					if ui.Button("定位").Ghost().Shrink(0).Clicked() {
						_ = winutil.RevealInExplorer(item.Entry.Path)
					}
					if ui.Button("忽略").Ghost().Shrink(0).Clicked() {
						m.addWhitelistAndNotify(item.Entry.RelPath)
					}
				})
			})
		}).FillWidth().Height(tableH).AlwaysScrollbars()

		if idx, ok := m.largeTree.Chosen(); ok && idx >= 0 && idx < len(m.largeFilteredIdx) {
			m.largeInspectedIdx = m.largeFilteredIdx[idx]
		}

		inspIdx := m.largeInspectedIdx
		if inspIdx < 0 || inspIdx >= len(m.scanReport.LargeFiles) {
			inspIdx = m.largeFilteredIdx[0]
		}
		if inspIdx >= 0 && inspIdx < len(m.scanReport.LargeFiles) {
			item := m.scanReport.LargeFiles[inspIdx]
			m.renderFileInspector(theme, item.Entry, item.Explanation)
		}

		// Action bar
		var selCnt int
		var selBytes int64
		for _, idx := range m.largeFilteredIdx {
			if m.largeSelection.Has(idx) {
				selCnt++
				selBytes += m.scanReport.LargeFiles[idx].Entry.Size
			}
		}
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(fmt.Sprintf("已选 %d 个大文件（%s）", selCnt, storage.FormatBytes(selBytes))).Muted().FontSize(theme.Metrics.FontSizeS)
			if ui.Button("全选非高风险").Ghost().Clicked() {
				m.largeSelection.Clear()
				for _, idx := range m.largeFilteredIdx {
					if m.scanReport.LargeFiles[idx].Explanation.Risk != storage.RiskHigh {
						m.largeSelection.Add(idx)
					}
				}
			}
			if ui.Button("清空").Ghost().Clicked() {
				m.largeSelection.Clear()
			}
			ui.Spacer()
			busy := m.cleaning || m.deletingAccount
			_ = ui.Checkbox(&m.largeMoveByMonth, "按月分目录").Changed()
			moveBtn := ui.Button("迁出到目录").Outline()
			recBtn := ui.Button(fmt.Sprintf("移入回收站 (%d)", selCnt)).Primary()
			if busy {
				moveBtn = moveBtn.Disabled(true)
				recBtn = ui.Button("处理中...").Primary().Disabled(true)
			} else if selCnt == 0 {
				moveBtn = moveBtn.Disabled(true)
				recBtn = recBtn.Disabled(true)
			}
			if moveBtn.Clicked() && !busy && selCnt > 0 {
				m.pickFolder("选择大文件归档迁出目录", func(dir string) {
					m.startLargeAction("move", dir)
				})
			}
			if recBtn.Clicked() && !busy && selCnt > 0 {
				m.startLargeAction("recycle", "")
			}
		})
	})
}

func (m *Model) renderMonthlyAndHistoryCards(theme gfx.Theme) {
	var matchedMonth *storage.MonthStat
	// Monthly distribution card
	CardSurface(theme, func() {
		ui.Text("按月占用分布（点击任意月份查看明细，不含聊天数据库与缓存）").Weight(gfx.WeightMedium)
		if m.scanReport == nil || len(m.scanReport.MonthlyStats) == 0 {
			EmptyState(theme, "暂无按月统计数据", "点击上方「开始扫描」后会生成各月份占用排行与清理入口。")
		} else {
			var maxBytes int64
			for _, ms := range m.scanReport.MonthlyStats {
				if ms.Bytes > maxBytes {
					maxBytes = ms.Bytes
				}
			}
			toggleMonth := func(month string) {
				if m.selectedMonth == month {
					m.selectedMonth = ""
				} else {
					m.selectedMonth = month
				}
				m.monthSelection.Clear()
				m.monthInspectedIdx = -1
			}
			ui.Column().FillWidth().Gap(6).Children(func() {
				limit := len(m.scanReport.MonthlyStats)
				if limit > 24 {
					limit = 24
				}
				for i := 0; i < limit; i++ {
					ms := m.scanReport.MonthlyStats[i]
					isSelected := m.selectedMonth == ms.Month
					if isSelected {
						cp := m.scanReport.MonthlyStats[i]
						matchedMonth = &cp
					}
					ui.Key("mon_" + ms.Month)
					var frac float32
					if maxBytes > 0 {
						frac = float32(ms.Bytes) / float32(maxBytes)
					}
					ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
						target := ms
						rowHit := ui.Row().Grow(1).PadX(8).PadY(6).Gap(10).Items(ui.Center).
							Radius(theme.Metrics.RadiusControl).
							Hit(ui.ID(), "查看月份:"+target.Month)
						if isSelected {
							rowHit.Background(theme.Primary.WithAlpha(0.10))
						}
						if Interactive(rowHit, theme).Clicked() {
							toggleMonth(target.Month)
						}
						rowHit.Children(func() {
							lbl := ui.Text(target.Month).Width(72).Shrink(0).Weight(gfx.WeightMedium).FontSize(theme.Metrics.FontSizeS)
							if isSelected {
								lbl.Color(theme.Primary)
							}
							ui.Progress(frac).Grow(1).Height(8)
							ui.Text(fmt.Sprintf("%s (%d)", storage.FormatBytes(target.Bytes), target.Count)).Width(136).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS)
						})
						detailLabel := "明细"
						if isSelected {
							detailLabel = "收起"
						}
						if ui.Button(detailLabel).Ghost().Shrink(0).Clicked() {
							toggleMonth(target.Month)
						}
						busy := m.cleaning || m.deletingAccount
						moveMonBtn := ui.Button("迁出").Ghost().Shrink(0)
						cleanMonBtn := ui.Button("清理该月").Outline().Shrink(0)
						if busy {
							moveMonBtn = moveMonBtn.Disabled(true)
							cleanMonBtn = cleanMonBtn.Disabled(true)
						}
						if moveMonBtn.Clicked() && !busy {
							m.pickFolder("选择 "+target.Month+" 归档迁出目录", func(dir string) {
								m.startMoveMonth(target, dir)
							})
						}
						if cleanMonBtn.Clicked() && !busy {
							m.cleanMonthTarget = target
							m.confirmCleanMonth = true
						}
					})
				}
			})
		}
	})

	if matchedMonth != nil {
		m.renderMonthDetailCard(theme, *matchedMonth)
	}

	// Cleanup history card
	CardSurface(theme, func() {
		ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Children(func() {
			ui.Row().Items(ui.Center).Gap(8).Children(func() {
				ui.Text("清理操作历史").Weight(gfx.WeightMedium)
				Badge(theme, ToneSuccess, "累计释放 "+storage.FormatBytes(m.settings.TotalFreedBytes()))
			})
			ui.Row().Gap(8).Children(func() {
				if ui.Button("打开回收站").Outline().Clicked() {
					_ = winutil.OpenRecycleBin()
				}
				if ui.Button("清空历史").Ghost().Clicked() {
					m.settings.CleanupHistory = nil
					m.saveSettings()
				}
			})
		})
		if len(m.settings.CleanupHistory) == 0 {
			ui.Text("暂无清理记录。每次去重、缓存清理、大文件或按月清理后会自动记录在这里。").Muted().FontSize(theme.Metrics.FontSizeS)
		} else {
			ui.Column().FillWidth().Gap(6).Children(func() {
				limit := len(m.settings.CleanupHistory)
				if limit > 15 {
					limit = 15
				}
				for i := 0; i < limit; i++ {
					rec := m.settings.CleanupHistory[i]
					ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
						ui.Text(rec.Time).Width(136).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS)
						Badge(theme, ToneNeutral, rec.Action)
						ui.Text(fmt.Sprintf("%d 项 · %s", rec.Count, storage.FormatBytes(rec.FreedBytes))).Width(130).Shrink(0).FontSize(theme.Metrics.FontSizeS)
						ui.Text(rec.Detail).Grow(1).Ellipsis().Muted().FontSize(theme.Metrics.FontSizeS)
					})
				}
			})
		}
	})
}

func (m *Model) renderMonthDetailCard(theme gfx.Theme, ms storage.MonthStat) {
	CardSurface(theme, func() {
		filterW := m.winWidth * 0.22
		if filterW < 200 {
			filterW = 200
		} else if filterW > 300 {
			filterW = 300
		}
		ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Gap(8).Children(func() {
			ui.Text(fmt.Sprintf("%s 文件明细（共 %d 个 · %s）", ms.Month, ms.Count, storage.FormatBytes(ms.Bytes))).Weight(gfx.WeightMedium).Ellipsis()
			ui.Row().Gap(8).Items(ui.Center).Shrink(0).Children(func() {
				ui.TextField(&m.monthFilter, "筛选本月文件", "按文件名或路径筛选").Width(filterW)
				if ui.Button("收起").Ghost().Shrink(0).Clicked() {
					m.selectedMonth = ""
					m.monthSelection.Clear()
					m.monthInspectedIdx = -1
				}
			})
		})

		if len(ms.Files) == 0 {
			EmptyState(theme, "本月没有文件明细", "该月份记录不包含可展示的非数据库文件。")
			return
		}

		// Category filter
		var filteredBytes int64
		needle := strings.ToLower(strings.TrimSpace(m.monthFilter))
		m.monthFilteredIdx = m.monthFilteredIdx[:0]
		for i, fe := range ms.Files {
			switch m.monthCatFilter {
			case 1:
				if fe.Category != storage.CatFiles {
					continue
				}
			case 2:
				if fe.Category != storage.CatImages {
					continue
				}
			case 3:
				if fe.Category != storage.CatVideos {
					continue
				}
			case 4:
				if fe.Category != storage.CatOther {
					continue
				}
			}
			if needle != "" &&
				!strings.Contains(strings.ToLower(fe.Name), needle) &&
				!strings.Contains(strings.ToLower(fe.RelPath), needle) {
				continue
			}
			m.monthFilteredIdx = append(m.monthFilteredIdx, i)
			filteredBytes += fe.Size
		}

		cats := []int{0, 1, 2, 3, 4}
		ui.Row().FillWidth().Gap(12).Items(ui.Center).Justify(ui.Between).Children(func() {
			ui.Choice(&m.monthCatFilter, cats, func(c int) string {
				switch c {
				case 1:
					return "接收文件"
				case 2:
					return "图片"
				case 3:
					return "视频"
				case 4:
					return "其他"
				default:
					return "全部"
				}
			})
			ui.Text(fmt.Sprintf("当前显示 %d 个 · %s", len(m.monthFilteredIdx), storage.FormatBytes(filteredBytes))).Muted().FontSize(theme.Metrics.FontSizeS).Shrink(0)
		})

		if len(m.monthFilteredIdx) == 0 {
			EmptyState(theme, "没有匹配的文件", "请尝试切换分类或清空搜索关键词。")
			return
		}

		// Lazy sort: only compute ExplainFile when sorting by risk column
		if m.monthSortCol == 3 {
			riskCache := make(map[int]storage.RiskLevel, len(m.monthFilteredIdx))
			for _, idx := range m.monthFilteredIdx {
				riskCache[idx] = storage.ExplainFile(ms.Files[idx].RelPath).Risk
			}
			sort.SliceStable(m.monthFilteredIdx, func(a, b int) bool {
				ia, ib := m.monthFilteredIdx[a], m.monthFilteredIdx[b]
				c := cmp.Compare(riskCache[ia], riskCache[ib])
				if m.monthSortDesc {
					return c > 0
				}
				return c < 0
			})
		} else {
			sort.SliceStable(m.monthFilteredIdx, func(a, b int) bool {
				fa := ms.Files[m.monthFilteredIdx[a]]
				fb := ms.Files[m.monthFilteredIdx[b]]
				var c int
				switch m.monthSortCol {
				case 1:
					c = cmpTime(fa.ModTime, fb.ModTime)
				case 2:
					c = cmp.Compare(strings.ToLower(fa.Name), strings.ToLower(fb.Name))
				default:
					c = cmp.Compare(fa.Size, fb.Size)
				}
				if m.monthSortDesc {
					return c > 0
				}
				return c < 0
			})
		}

		toggleMonthSort := func(col int) {
			if m.monthSortCol == col {
				m.monthSortDesc = !m.monthSortDesc
			} else {
				m.monthSortCol = col
				m.monthSortDesc = col != 2
			}
		}

		cbW := m.scaleLen(24)
		typeW := m.scaleLen(112)
		riskW := m.scaleLen(66)
		sizeW := m.scaleLen(88)
		timeW := m.scaleLen(124)
		actionW := m.scaleLen(162)

		// Sortable column header bar (aligned with ui.Tree non-branch rows: PadLeft(0)+PadLeft(4)=4, PadRight(8)+PadRight(12)=20)
		monCheckedCnt := 0
		for _, idx := range m.monthFilteredIdx {
			if m.monthSelection.Has(idx) {
				monCheckedCnt++
			}
		}
		allMonChecked := len(m.monthFilteredIdx) > 0 && monCheckedCnt == len(m.monthFilteredIdx)
		someMonChecked := monCheckedCnt > 0 && !allMonChecked
		m.monthHeaderCheck = allMonChecked

		ui.Row().FillWidth().PadLeft(4).PadRight(20).Gap(6).Items(ui.Center).
			Radius(theme.Metrics.RadiusControl).Background(theme.Muted.WithAlpha(0.55)).
			Children(func() {
				ui.Row().Width(cbW).Shrink(0).Items(ui.Center).Children(func() {
					if ui.Checkbox(&m.monthHeaderCheck, "").Mixed(someMonChecked).Changed() {
						if allMonChecked {
							for _, idx := range m.monthFilteredIdx {
								m.monthSelection.Remove(idx)
							}
						} else {
							for _, idx := range m.monthFilteredIdx {
								m.monthSelection.Add(idx)
							}
						}
					}
				})
				hdr := func(col int, title string, w float32, grow bool) {
					lbl := title
					if m.monthSortCol == col {
						if m.monthSortDesc {
							lbl += " ↓"
						} else {
							lbl += " ↑"
						}
					}
					c := ui.Row().Height(28).Items(ui.Center).Hit(ui.ID(), "月度排序:"+title)
					if grow {
						c.Grow(1)
					} else {
						c.Width(w).Shrink(0)
					}
					if Interactive(c, theme).Clicked() {
						toggleMonthSort(col)
					}
					c.Children(func() {
						t := ui.Text(lbl).FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium)
						if m.monthSortCol == col {
							t.Color(theme.Primary)
						} else {
							t.Muted()
						}
					})
				}
				hdr(2, "文件名", 0, true)
				ui.Text("类型说明").Width(typeW).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS)
				hdr(3, "风险", riskW, false)
				hdr(0, "大小", sizeW, false)
				hdr(1, "修改时间", timeW, false)
				ui.Text("操作").Width(actionW).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS)
			})

		m.monthTree.RowHeight = m.scaleLen(34)
		m.monthTree.Key = func(i int) int {
			if i >= 0 && i < len(m.monthFilteredIdx) {
				return m.monthFilteredIdx[i] + 1
			}
			return i
		}
		m.monthTree.Node = func(i int) ui.TreeNode {
			if i < 0 || i >= len(m.monthFilteredIdx) {
				return ui.TreeNode{}
			}
			return ui.TreeNode{
				Selected: m.monthFilteredIdx[i] == m.monthInspectedIdx,
			}
		}

		tableH := m.winHeight - 520
		if tableH < 260 {
			tableH = 260
		}
		m.monthCheckBuf = ensureBoolSlice(m.monthCheckBuf, len(ms.Files))
		ui.Tree(&m.monthTree, len(m.monthFilteredIdx), func(i int) string {
			if i < 0 || i >= len(m.monthFilteredIdx) {
				return ""
			}
			return ms.Files[m.monthFilteredIdx[i]].Name
		}, func(i int) {
			if i < 0 || i >= len(m.monthFilteredIdx) {
				return
			}
			origIdx := m.monthFilteredIdx[i]
			fe := ms.Files[origIdx]
			exp := storage.ExplainFile(fe.RelPath)
			m.monthCheckBuf[origIdx] = m.monthSelection.Has(origIdx)
			ui.Row().FillWidth().Gap(6).Items(ui.Center).PadLeft(4).PadRight(12).Children(func() {
				ui.Row().Width(cbW).Shrink(0).Items(ui.Center).Children(func() {
					if ui.Checkbox(&m.monthCheckBuf[origIdx], "").Changed() {
						if m.monthCheckBuf[origIdx] {
							m.monthSelection.Add(origIdx)
						} else {
							m.monthSelection.Remove(origIdx)
						}
					}
				})
				ui.Text(fe.Name).Grow(1).Ellipsis().FontSize(theme.Metrics.FontSizeS)
				ui.Text(exp.TypeLabel).Width(typeW).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
				ui.Row().Width(riskW).Shrink(0).Items(ui.Center).Children(func() {
					Badge(theme, riskTone(exp.Risk), exp.Risk.Label())
				})
				ui.Text(storage.FormatBytes(fe.Size)).Width(sizeW).Shrink(0).Weight(gfx.WeightMedium).FontSize(theme.Metrics.FontSizeS)
				ui.Text(fe.ModTime.Format("2006-01-02 15:04")).Width(timeW).Shrink(0).Muted().FontSize(theme.Metrics.FontSizeS)
				ui.Row().Width(actionW).Shrink(0).Gap(2).Items(ui.Center).Children(func() {
					if ui.Button("预览").Ghost().Shrink(0).Clicked() {
						m.monthInspectedIdx = origIdx
						m.openFilePreview(fe, exp)
					}
					if ui.Button("定位").Ghost().Shrink(0).Clicked() {
						_ = winutil.RevealInExplorer(fe.Path)
					}
					if ui.Button("忽略").Ghost().Shrink(0).Clicked() {
						m.addWhitelistAndNotify(fe.RelPath)
					}
				})
			})
		}).FillWidth().Height(tableH).AlwaysScrollbars()

		if idx, ok := m.monthTree.Chosen(); ok && idx >= 0 && idx < len(m.monthFilteredIdx) {
			m.monthInspectedIdx = m.monthFilteredIdx[idx]
		}

		// Inline file explanation & thumbnail preview inspector
		inspIdx := m.monthInspectedIdx
		if inspIdx < 0 || inspIdx >= len(ms.Files) {
			inspIdx = m.monthFilteredIdx[0]
		}
		if inspIdx >= 0 && inspIdx < len(ms.Files) {
			fe := ms.Files[inspIdx]
			exp := storage.ExplainFile(fe.RelPath)
			m.renderFileInspector(theme, fe, exp)
		}

		// Action bar
		var selCnt int
		var selBytes int64
		for _, idx := range m.monthFilteredIdx {
			if m.monthSelection.Has(idx) {
				selCnt++
				selBytes += ms.Files[idx].Size
			}
		}
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(fmt.Sprintf("已选 %d 个文件（%s）", selCnt, storage.FormatBytes(selBytes))).Muted().FontSize(theme.Metrics.FontSizeS)
			if ui.Button("全选非高风险").Ghost().Clicked() {
				m.monthSelection.Clear()
				for _, idx := range m.monthFilteredIdx {
					if storage.ExplainFile(ms.Files[idx].RelPath).Risk != storage.RiskHigh {
						m.monthSelection.Add(idx)
					}
				}
			}
			if ui.Button("清空").Ghost().Clicked() {
				m.monthSelection.Clear()
			}
			ui.Spacer()
			busy := m.cleaning || m.deletingAccount
			moveSelBtn := ui.Button("迁出所选").Outline()
			recSelBtn := ui.Button(fmt.Sprintf("移入回收站 (%d)", selCnt)).Primary()
			if busy {
				moveSelBtn = moveSelBtn.Disabled(true)
				recSelBtn = ui.Button("处理中...").Primary().Disabled(true)
			} else if selCnt == 0 {
				moveSelBtn = moveSelBtn.Disabled(true)
				recSelBtn = recSelBtn.Disabled(true)
			}
			if moveSelBtn.Clicked() && !busy && selCnt > 0 {
				target := ms
				m.pickFolder("选择 "+target.Month+" 所选文件归档目录", func(dir string) {
					m.startMonthSelectedAction(target, "move", dir)
				})
			}
			if recSelBtn.Clicked() && !busy && selCnt > 0 {
				m.startMonthSelectedAction(ms, "recycle", "")
			}
		})
	})
}

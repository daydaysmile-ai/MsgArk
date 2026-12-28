package uiapp

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"msgark/internal/storage"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

func TestAllPagesRenderCleanlyLightAndDark(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	m := NewModel()
	m.shortcutModalOpen = false
	var delivery app.Delivery
	driver, err := app.NewDriver(NewConfig(m, &delivery), nil)
	if err != nil {
		t.Fatalf("app.NewDriver failed: %v", err)
	}
	defer driver.Close()

	pages := []NavPage{PagePatcher, PageMulti, PageStorage, PageBackup}
	for _, dark := range []bool{false, true} {
		m.dark = dark
		m.applyTheme()
		for _, p := range pages {
			m.active = p
			if err := driver.Paint(); err != nil {
				t.Fatalf("Paint failed (dark=%v, page=%d): %v", dark, p, err)
			}
			snap := driver.Snapshot()
			if len(snap.Hits) == 0 {
				t.Fatalf("expected interactive controls on page=%d (dark=%v)", p, dark)
			}
		}
	}
}

func TestResizeScalesAndExpandsLayout(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	m := NewModel()
	m.shortcutModalOpen = false
	var delivery app.Delivery
	driver, err := app.NewDriver(NewConfig(m, &delivery), nil)
	if err != nil {
		t.Fatalf("app.NewDriver failed: %v", err)
	}
	defer driver.Close()

	if err := driver.Paint(); err != nil {
		t.Fatalf("initial Paint failed: %v", err)
	}
	baseScale := m.uiScale

	if err := driver.Resize(1920, 1080); err != nil {
		t.Fatalf("Resize failed: %v", err)
	}
	if m.winWidth != 1920 || m.winHeight != 1080 {
		t.Fatalf("expected winSize 1920x1080, got %.0fx%.0f", m.winWidth, m.winHeight)
	}
	if m.uiScale <= baseScale {
		t.Fatalf("expected uiScale to grow on 1920px width: base=%.2f got=%.2f", baseScale, m.uiScale)
	}
}

func TestAdminElevationGuardFiresOnce(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	m := NewModel()
	var calls atomic.Int32
	block := make(chan struct{})
	m.relaunchAdminFn = func() error {
		calls.Add(1)
		<-block
		return nil
	}
	m.exitFn = func(int) {}

	m.triggerElevation()
	m.triggerElevation()
	m.triggerElevation()

	time.Sleep(40 * time.Millisecond)
	close(block)

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected relaunchAdminFn to be called exactly once, got %d", got)
	}
}

func TestBrandAssetsEmbeddedAndValid(t *testing.T) {
	icon := BuildWindowIcon(256)
	if icon.Size != 256 || len(icon.RGBA) != 256*256*4 {
		t.Fatalf("unexpected WindowIcon size=%d len=%d", icon.Size, len(icon.RGBA))
	}
	bm := BrandBitmap()
	if bm.Width != 256 || bm.Height != 256 || len(bm.Pix) != 256*256*4 || bm.ID == 0 {
		t.Fatalf("unexpected BrandBitmap: %dx%d len=%d id=%d", bm.Width, bm.Height, len(bm.Pix), bm.ID)
	}
	nonZeroAlpha := 0
	for i := 3; i < len(icon.RGBA); i += 4 {
		if icon.RGBA[i] > 0 {
			nonZeroAlpha++
		}
	}
	if nonZeroAlpha < 256*256/2 {
		t.Fatalf("expected mostly opaque squircle icon, got %d visible pixels", nonZeroAlpha)
	}
}

func TestFirstRunShortcutPromptOnceAndConfirm(t *testing.T) {
	tmpAppData := t.TempDir()
	t.Setenv("APPDATA", tmpAppData)

	m := NewModel()
	// Override real shortcut check so test is deterministic regardless of user's desktop.
	m.shortcutExistsFn = func() bool { return false }
	m.settings = LoadSettings(m.settingsPath)
	m.shortcutModalOpen = !m.settings.ShortcutPrompted && !m.shortcutExistsFn()
	if !m.shortcutModalOpen {
		t.Fatalf("expected first-run shortcut modal to open")
	}

	var calls atomic.Int32
	m.createShortcutFn = func() (string, error) {
		calls.Add(1)
		return `C:\mock\MsgArk 信舟.lnk`, nil
	}

	m.confirmCreateShortcut()
	m.confirmCreateShortcut()
	time.Sleep(40 * time.Millisecond)

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected createShortcutFn to be called once, got %d", got)
	}
	if m.shortcutModalOpen {
		t.Fatalf("expected modal to close after confirm")
	}

	// Second launch must NOT prompt again.
	m2 := NewModel()
	if m2.settings.ShortcutPrompted != true {
		t.Fatalf("expected persisted ShortcutPrompted=true")
	}
	if m2.shortcutModalOpen {
		t.Fatalf("expected second launch not to open shortcut modal")
	}
}

func TestDupTreeSortExpandAndSmartSelect(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	m := NewModel()
	m.shortcutModalOpen = false
	m.active = PageStorage
	now := time.Now()
	g0 := storage.DuplicateGroup{
		Hash:             "h0",
		FileSize:         12 * 1024 * 1024,
		ReclaimableBytes: 24 * 1024 * 1024,
		KeepIndex:        0,
		LatestModTime:    now,
		Files: []storage.FileEntry{
			{Path: `D:\wx\msg\file\2026-01\report.pdf`, RelPath: `msg\file\2026-01\report.pdf`, Name: "report.pdf", Size: 12 * 1024 * 1024, ModTime: now},
			{Path: `D:\wx\msg\file\2026-02\report.pdf`, RelPath: `msg\file\2026-02\report.pdf`, Name: "report.pdf", Size: 12 * 1024 * 1024, ModTime: now.Add(-time.Hour)},
			{Path: `D:\wx\msg\file\2026-03\report.pdf`, RelPath: `msg\file\2026-03\report.pdf`, Name: "report.pdf", Size: 12 * 1024 * 1024, ModTime: now.Add(-2 * time.Hour)},
		},
	}
	g0.Explanation = storage.ExplainGroup(g0)

	g1 := storage.DuplicateGroup{
		Hash:             "h1",
		FileSize:         500 * 1024,
		ReclaimableBytes: 1500 * 1024,
		KeepIndex:        0,
		LatestModTime:    now.Add(-24 * time.Hour),
		Files: []storage.FileEntry{
			{Path: `D:\wx\msg\attach\abc\2026-04\Img\257_t.dat`, RelPath: `msg\attach\abc\2026-04\Img\257_t.dat`, Name: "257_t.dat", Size: 500 * 1024, ModTime: now.Add(-24 * time.Hour)},
			{Path: `D:\wx\msg\attach\def\2026-04\Img\257_t.dat`, RelPath: `msg\attach\def\2026-04\Img\257_t.dat`, Name: "257_t.dat", Size: 500 * 1024, ModTime: now.Add(-25 * time.Hour)},
		},
	}
	g1.Explanation = storage.ExplainGroup(g1)

	g2 := storage.DuplicateGroup{
		Hash:             "h2",
		FileSize:         20 * 1024 * 1024,
		ReclaimableBytes: 20 * 1024 * 1024,
		KeepIndex:        0,
		LatestModTime:    now.Add(-48 * time.Hour),
		Files: []storage.FileEntry{
			{Path: `D:\wx\business\migrate\local\p\tmp.bin`, RelPath: `business\migrate\local\p\tmp.bin`, Name: "tmp.bin", Size: 20 * 1024 * 1024, ModTime: now.Add(-48 * time.Hour)},
			{Path: `D:\wx\business\migrate\local\q\tmp.bin`, RelPath: `business\migrate\local\q\tmp.bin`, Name: "tmp.bin", Size: 20 * 1024 * 1024, ModTime: now.Add(-49 * time.Hour)},
		},
	}
	g2.Explanation = storage.ExplainGroup(g2)

	g3 := storage.DuplicateGroup{
		Hash:             "h3",
		FileSize:         15 * 1024 * 1024,
		ReclaimableBytes: 15 * 1024 * 1024,
		KeepIndex:        0,
		LatestModTime:    now.Add(-60 * 24 * time.Hour),
		Files: []storage.FileEntry{
			{Path: `D:\wx\msg\file\2024-11\bid.zip`, RelPath: `msg\file\2024-11\bid.zip`, Name: "bid.zip", Size: 15 * 1024 * 1024, ModTime: now.Add(-60 * 24 * time.Hour)},
			{Path: `D:\wx\business\migrate\local\p\bid.zip`, RelPath: `business\migrate\local\p\bid.zip`, Name: "bid.zip", Size: 15 * 1024 * 1024, ModTime: now.Add(-60 * 24 * time.Hour)},
		},
	}
	g3.Explanation = storage.ExplainGroup(g3)

	m.scanReport = &storage.ScanReport{
		Root:            `D:\wx`,
		TotalFiles:      9,
		TotalBytes:      130 * 1024 * 1024,
		DuplicateBytes:  g0.ReclaimableBytes + g1.ReclaimableBytes + g2.ReclaimableBytes + g3.ReclaimableBytes,
		DuplicateGroups: []storage.DuplicateGroup{g0, g1, g2, g3},
	}
	m.dupExpanded[0] = true

	var delivery app.Delivery
	driver, err := app.NewDriver(NewConfig(m, &delivery), nil)
	if err != nil {
		t.Fatalf("app.NewDriver failed: %v", err)
	}
	defer driver.Close()

	// Exercise all 7 sort columns + paint expanded tree
	for col := dupColName; col <= dupColModTime; col++ {
		m.toggleSort(col)
		if err := driver.Paint(); err != nil {
			t.Fatalf("Paint failed for sort col %d: %v", col, err)
		}
	}

	// Smart selection: recommended should check 2/3 in g0 (skip KeepIndex 0),
	// 0 in g1 (.dat), 0 in g2 (pure migrate), and ONLY the stale migrate copy (1/2) in g3
	m.applySmartSelect("recommended")
	if m.dupGroupCheckedCount(0) != 2 || m.isDupFileChecked(0, g0.KeepIndex) ||
		m.dupGroupCheckedCount(1) != 0 || m.dupGroupCheckedCount(2) != 0 ||
		m.dupGroupCheckedCount(3) != 1 || m.isDupFileChecked(3, 0) || !m.isDupFileChecked(3, 1) {
		t.Fatalf("unexpected recommended selection: g0=%d (keep=%v) g1=%d g2=%d g3=%d (primary=%v migrate=%v)",
			m.dupGroupCheckedCount(0), m.isDupFileChecked(0, g0.KeepIndex),
			m.dupGroupCheckedCount(1), m.dupGroupCheckedCount(2),
			m.dupGroupCheckedCount(3), m.isDupFileChecked(3, 0), m.isDupFileChecked(3, 1))
	}

	// Smart selection: dat should check 1/2 in g1 (skip KeepIndex 0), 0 in g0, g2, g3
	m.applySmartSelect("dat")
	if m.dupGroupCheckedCount(0) != 0 || m.dupGroupCheckedCount(1) != 1 || m.isDupFileChecked(1, g1.KeepIndex) ||
		m.dupGroupCheckedCount(2) != 0 || m.dupGroupCheckedCount(3) != 0 {
		t.Fatalf("unexpected dat selection: g0=%d g1=%d (keep=%v) g2=%d g3=%d",
			m.dupGroupCheckedCount(0), m.dupGroupCheckedCount(1),
			m.isDupFileChecked(1, g1.KeepIndex), m.dupGroupCheckedCount(2), m.dupGroupCheckedCount(3))
	}

	// Smart selection: migrate should check ONLY files under business/migrate (2 in g2, 1 in g3)
	m.applySmartSelect("migrate")
	if m.dupGroupCheckedCount(0) != 0 || m.dupGroupCheckedCount(1) != 0 || m.dupGroupCheckedCount(2) != 2 || m.dupGroupCheckedCount(3) != 1 {
		t.Fatalf("unexpected migrate selection: g0=%d g1=%d g2=%d g3=%d",
			m.dupGroupCheckedCount(0), m.dupGroupCheckedCount(1), m.dupGroupCheckedCount(2), m.dupGroupCheckedCount(3))
	}

	// Instant in-memory prune must update report cleanly without panicking on repaint
	m.applyCleanResultToReport([]string{g0.Files[1].Path}, nil)
	if len(m.scanReport.DuplicateGroups) != 4 || len(m.scanReport.DuplicateGroups[0].Files) != 2 {
		t.Fatalf("unexpected report after prune: groups=%d g0Files=%d",
			len(m.scanReport.DuplicateGroups), len(m.scanReport.DuplicateGroups[0].Files))
	}
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint after applyCleanResultToReport failed: %v", err)
	}

	// Render Large Files & Monthly/History tabs with synthetic data
	m.scanReport.LargeFiles = []storage.LargeFileItem{
		{Entry: g0.Files[0], Explanation: g0.Explanation},
		{Entry: g2.Files[0], Explanation: g2.Explanation},
	}
	m.scanReport.MonthlyStats = []storage.MonthStat{
		{Month: "2026-01", Count: 3, Bytes: 36 * 1024 * 1024, Files: g0.Files},
	}
	m.settings.AddWhitelist(`msg/file/2026-09/keep.pdf`)
	m.settings.RecordCleanup("硬链接去重", "1 组", 2, 24*1024*1024)
	for _, tab := range []int{0, 1, 2} {
		m.storageTab = tab
		if err := driver.Paint(); err != nil {
			t.Fatalf("Paint failed for storageTab=%d: %v", tab, err)
		}
	}
	m.storageTab = 2
	m.selectedMonth = "2026-01"
	for col := 0; col <= 3; col++ {
		m.monthSortCol = col
		if err := driver.Paint(); err != nil {
			t.Fatalf("Paint failed for month detail card sortCol=%d: %v", col, err)
		}
	}
	if len(m.monthFilteredIdx) != 3 {
		t.Fatalf("expected 3 filtered month files, got %d", len(m.monthFilteredIdx))
	}
	// Verify large files header alignment at 1080x720 and 1920x1080
	m.storageTab = 1
	for _, sz := range [][2]int{{1080, 720}, {1920, 1080}} {
		if err := driver.Resize(sz[0], sz[1]); err != nil {
			t.Fatalf("Resize(%dx%d) failed: %v", sz[0], sz[1], err)
		}
		if err := driver.Paint(); err != nil {
			t.Fatalf("Paint large files (%dx%d) failed: %v", sz[0], sz[1], err)
		}
		snap := driver.Snapshot()
		pos := map[string]float32{}
		for _, h := range snap.Hits {
			pos[h.Label] = h.Bounds.X
		}
		for _, lbl := range []string{"大文件排序:文件名", "大文件排序:风险", "大文件排序:大小", "大文件排序:修改时间"} {
			if _, ok := pos[lbl]; !ok {
				t.Fatalf("missing header hit %q at %dx%d", lbl, sz[0], sz[1])
			}
		}
		if sz[0] == 1080 && pos["大文件排序:文件名"] >= 360 {
			t.Fatalf("expected 文件名 header left-aligned (<360), got X=%.1f", pos["大文件排序:文件名"])
		}
		if !(pos["大文件排序:文件名"] < pos["大文件排序:风险"] &&
			pos["大文件排序:风险"] < pos["大文件排序:大小"] &&
			pos["大文件排序:大小"] < pos["大文件排序:修改时间"]) {
			t.Fatalf("unexpected header X order at %dx%d: %v", sz[0], sz[1], pos)
		}
	}

	// Exercise file preview modal rendering
	m.openFilePreview(g0.Files[0], g0.Explanation)
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint failed for preview modal: %v", err)
	}
	m.previewModalOpen = false

	m.confirmWhitelist = true
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint failed for whitelist modal: %v", err)
	}
}

func TestStorageCheckboxesClickAndScrollbars(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	m := NewModel()
	m.shortcutModalOpen = false
	m.active = PageStorage
	now := time.Now()

	var large []storage.LargeFileItem
	var monthFiles []storage.FileEntry
	var groups []storage.DuplicateGroup
	for i := 0; i < 26; i++ {
		sz := int64(200-i) * 1024 * 1024
		fe := storage.FileEntry{
			Path:     `D:\wx\msg\file\2026-01\file_` + string(rune('a'+i)) + `.zip`,
			RelPath:  `msg\file\2026-01\file_` + string(rune('a'+i)) + `.zip`,
			Name:     `file_` + string(rune('a'+i)) + `.zip`,
			Size:     sz,
			ModTime:  now.Add(-time.Duration(i) * time.Hour),
			Category: storage.CatFiles,
		}
		exp := storage.ExplainFile(fe.RelPath)
		large = append(large, storage.LargeFileItem{Entry: fe, Explanation: exp})
		monthFiles = append(monthFiles, fe)
		if i < 3 {
			g := storage.DuplicateGroup{
				Hash:             "dup_" + fe.Name,
				FileSize:         sz,
				ReclaimableBytes: sz,
				KeepIndex:        0,
				LatestModTime:    fe.ModTime,
				Files:            []storage.FileEntry{fe, fe},
			}
			g.Explanation = storage.ExplainGroup(g)
			groups = append(groups, g)
		}
	}

	m.scanReport = &storage.ScanReport{
		Root:            `D:\wx`,
		TotalFiles:      len(large),
		TotalBytes:      4 * 1024 * 1024 * 1024,
		DuplicateGroups: groups,
		LargeFiles:      large,
		MonthlyStats: []storage.MonthStat{
			{Month: "2026-01", Count: len(monthFiles), Bytes: 3 * 1024 * 1024 * 1024, Files: monthFiles},
		},
	}

	var delivery app.Delivery
	driver, err := app.NewDriver(NewConfig(m, &delivery), nil)
	if err != nil {
		t.Fatalf("app.NewDriver failed: %v", err)
	}
	defer driver.Close()

	clickFirstRowCheckbox := func(headerLabel string, wantScrollbar bool) {
		t.Helper()
		if err := driver.Paint(); err != nil {
			t.Fatalf("Paint failed: %v", err)
		}
		snap := driver.Snapshot()
		var headerY float32 = -1
		var hasScrollbar bool
		for _, h := range snap.Hits {
			if h.Label == headerLabel {
				headerY = h.Bounds.Y
			}
			if h.Label == "Vertical scrollbar" {
				hasScrollbar = true
			}
		}
		if wantScrollbar && !hasScrollbar {
			t.Fatalf("expected Vertical scrollbar hit on tab %d", m.storageTab)
		}
		if headerY < 0 {
			t.Fatalf("missing header %q on tab %d", headerLabel, m.storageTab)
		}
		var cbHit *gfx.Hit
		for i := range snap.Hits {
			h := &snap.Hits[i]
			if h.Role == gfx.RoleCheckbox && h.Bounds.Y > headerY {
				if cbHit == nil || h.Bounds.Y < cbHit.Bounds.Y {
					cbHit = h
				}
			}
		}
		if cbHit == nil {
			t.Fatalf("no row checkbox hit found below %q (Y=%.1f)", headerLabel, headerY)
		}
		if err := driver.Click(cbHit.Bounds.X+cbHit.Bounds.Width/2, cbHit.Bounds.Y+cbHit.Bounds.Height/2); err != nil {
			t.Fatalf("driver.Click failed: %v", err)
		}
	}

	// Tab 1: Large files — scrollbar visible + click checks & unchecks + header select-all
	if err := driver.Resize(1080, 1100); err != nil {
		t.Fatalf("Resize(1080x1100) failed: %v", err)
	}
	m.storageTab = 1
	clickFirstRowCheckbox("大文件排序:文件名", true)
	if !m.largeSelection.Has(0) {
		t.Fatalf("expected largeSelection.Has(0) == true after first click")
	}
	clickFirstRowCheckbox("大文件排序:文件名", true)
	if m.largeSelection.Has(0) {
		t.Fatalf("expected largeSelection.Has(0) == false after second click")
	}
	// Header select-all checkbox is the first RoleCheckbox at the same Y band as 大文件排序:文件名
	clickLargeHeaderCheckbox := func() {
		t.Helper()
		if err := driver.Paint(); err != nil {
			t.Fatalf("Paint failed: %v", err)
		}
		snap := driver.Snapshot()
		var headerY float32 = -1
		for _, h := range snap.Hits {
			if h.Label == "大文件排序:文件名" {
				headerY = h.Bounds.Y
			}
		}
		for _, h := range snap.Hits {
			if h.Role == gfx.RoleCheckbox && h.Bounds.Y >= headerY-6 && h.Bounds.Y <= headerY+30 && h.Bounds.X < 360 {
				if err := driver.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
					t.Fatalf("click large header checkbox failed: %v", err)
				}
				return
			}
		}
		t.Fatalf("missing large header checkbox near Y=%.1f", headerY)
	}
	clickLargeHeaderCheckbox()
	if !m.largeSelection.Has(0) || !m.largeSelection.Has(len(large)-1) {
		t.Fatalf("expected header select-all to check all filtered large files")
	}
	clickLargeHeaderCheckbox()
	if m.largeSelection.Has(0) || m.largeSelection.Has(len(large)-1) {
		t.Fatalf("expected second header select-all click to clear all filtered large files")
	}

	// Tab 0: Duplicate groups — parent checkbox checks N-1 copies / clears all,
	// child row checkbox toggles independently, and all-checked group is skipped by hardlink
	m.storageTab = 0
	clickFirstRowCheckbox("排序:文件名 / 副本路径", false)
	if got := m.dupGroupCheckedCount(0); got != len(groups[0].Files)-1 {
		t.Fatalf("expected parent click to check %d copies, got %d", len(groups[0].Files)-1, got)
	}
	clickFirstRowCheckbox("排序:文件名 / 副本路径", false)
	if got := m.dupGroupCheckedCount(0); got != 0 {
		t.Fatalf("expected second parent click to clear all checks, got %d", got)
	}

	if err := driver.Resize(1080, 1100); err != nil {
		t.Fatalf("Resize(1080x1100) failed: %v", err)
	}
	m.dupExpanded[0] = true
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint expanded dupTree failed: %v", err)
	}
	clickNthRowCheckbox := func(headerLabel string, n int) {
		t.Helper()
		if err := driver.Paint(); err != nil {
			t.Fatalf("Paint failed: %v", err)
		}
		snap := driver.Snapshot()
		var headerY float32 = -1
		for _, h := range snap.Hits {
			if h.Label == headerLabel {
				headerY = h.Bounds.Y
			}
		}
		var hits []gfx.Hit
		for _, h := range snap.Hits {
			if h.Role == gfx.RoleCheckbox && h.Bounds.Y > headerY {
				hits = append(hits, h)
			}
		}
		for i := 0; i < len(hits); i++ {
			for j := i + 1; j < len(hits); j++ {
				if hits[j].Bounds.Y < hits[i].Bounds.Y {
					hits[i], hits[j] = hits[j], hits[i]
				}
			}
		}
		if n >= len(hits) {
			t.Fatalf("expected checkbox #%d below %q, found %d", n, headerLabel, len(hits))
		}
		if err := driver.Click(hits[n].Bounds.X+hits[n].Bounds.Width/2, hits[n].Bounds.Y+hits[n].Bounds.Height/2); err != nil {
			t.Fatalf("driver.Click child checkbox #%d failed: %v", n, err)
		}
	}
	// Checkbox #1 is the first expanded child row (file index 0)
	clickNthRowCheckbox("排序:文件名 / 副本路径", 1)
	if !m.isDupFileChecked(0, 0) {
		t.Fatalf("expected child row 0 checked after click: checks=%v", m.dupFileChecks)
	}
	clickNthRowCheckbox("排序:文件名 / 副本路径", 1)
	if m.isDupFileChecked(0, 0) {
		t.Fatalf("expected child row 0 unchecked after second click")
	}
	// Check ALL files in group 0 -> recycle/delete includes all, hardlink safely skips
	m.dupFileChecks[0][0] = true
	m.dupFileChecks[0][1] = true
	if got := len(m.collectSelectedDupPaths()); got != 2 {
		t.Fatalf("expected 2 paths when all copies checked, got %d", got)
	}
	hlTargets, skippedAll := m.collectSelectedHardlinkGroups()
	if len(hlTargets) != 0 || skippedAll != 1 {
		t.Fatalf("expected all-checked group skipped by hardlink: targets=%d skipped=%d", len(hlTargets), skippedAll)
	}
	m.clearAllDupChecks()
	m.dupExpanded[0] = false

	// Tab 2: Month detail — scrollbar visible + click checks & unchecks
	if err := driver.Resize(1080, 1100); err != nil {
		t.Fatalf("Resize(1080x1100) failed: %v", err)
	}
	m.storageTab = 2
	m.selectedMonth = "2026-01"
	clickFirstRowCheckbox("月度排序:文件名", true)
	if !m.monthSelection.Has(0) {
		t.Fatalf("expected monthSelection.Has(0) == true after first click")
	}
	clickFirstRowCheckbox("月度排序:文件名", true)
	if m.monthSelection.Has(0) {
		t.Fatalf("expected monthSelection.Has(0) == false after second click")
	}

	// MP4 preview modal click open & close regression test
	mp4 := storage.FileEntry{
		Path:     `D:\wx\msg\video\2026-01\sample.mp4`,
		RelPath:  `msg\video\2026-01\sample.mp4`,
		Name:     "sample.mp4",
		Size:     150 * 1024 * 1024,
		ModTime:  now.Add(time.Hour),
		Category: storage.CatVideos,
	}
	m.scanReport.LargeFiles = append([]storage.LargeFileItem{{Entry: mp4, Explanation: storage.ExplainFile(mp4.RelPath)}}, m.scanReport.LargeFiles...)
	m.largeSortCol = 1
	m.largeSortDesc = true
	m.storageTab = 1
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint large files for mp4 preview failed: %v", err)
	}
	snap := driver.Snapshot()
	var headerY float32 = -1
	for _, h := range snap.Hits {
		if h.Label == "大文件排序:文件名" {
			headerY = h.Bounds.Y
		}
	}
	var previewBtn *gfx.Hit
	for i := range snap.Hits {
		h := &snap.Hits[i]
		if h.Label == "预览" && h.Bounds.Y > headerY {
			if previewBtn == nil || h.Bounds.Y < previewBtn.Bounds.Y {
				previewBtn = h
			}
		}
	}
	if previewBtn == nil {
		t.Fatalf("missing row 预览 button below header")
	}
	if err := driver.Click(previewBtn.Bounds.X+previewBtn.Bounds.Width/2, previewBtn.Bounds.Y+previewBtn.Bounds.Height/2); err != nil {
		t.Fatalf("click 预览 failed: %v", err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint preview modal for mp4 failed: %v", err)
	}
	if !m.previewModalOpen || m.previewModalEntry.Name != "sample.mp4" {
		t.Fatalf("expected mp4 preview modal open, got open=%v name=%q", m.previewModalOpen, m.previewModalEntry.Name)
	}
	var closeBtn *gfx.Hit
	for i := range driver.Snapshot().Hits {
		h := &driver.Snapshot().Hits[i]
		if h.Label == "关闭" {
			closeBtn = h
			break
		}
	}
	if closeBtn == nil {
		t.Fatalf("missing 关闭 button in preview modal")
	}
	if err := driver.Click(closeBtn.Bounds.X+closeBtn.Bounds.Width/2, closeBtn.Bounds.Y+closeBtn.Bounds.Height/2); err != nil {
		t.Fatalf("click 关闭 failed: %v", err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint after closing modal failed: %v", err)
	}
	if m.previewModalOpen {
		t.Fatalf("expected previewModalOpen == false after clicking 关闭")
	}
}

func TestPreviewModalNoteWrapsWithinModalBounds(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	m := NewModel()
	m.shortcutModalOpen = false
	var delivery app.Delivery
	driver, err := app.NewDriver(NewConfig(m, &delivery), nil)
	if err != nil {
		t.Fatalf("app.NewDriver failed: %v", err)
	}
	defer driver.Close()

	fe := storage.FileEntry{
		Path:    `D:\WeChat\WeChat Files\xwechat_files\acc\business\emoticon\Persist\d1\d136a8ec585566baed64364ff8ee3e96`,
		RelPath: `business\emoticon\Persist\d1\d136a8ec585566baed64364ff8ee3e96`,
		Name:    "d136a8ec585566baed64364ff8ee3e96",
		Size:    354 * 1024,
		ModTime: time.Now(),
	}
	m.openFilePreview(fe, storage.ExplainFile(fe.RelPath))
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint preview modal failed: %v", err)
	}

	snap := driver.Snapshot()
	var modalLayer uint16
	var hasModal bool
	for _, txt := range snap.Texts {
		if txt.Value == "文件预览" && (!hasModal || txt.Layer > modalLayer) {
			modalLayer = txt.Layer
			hasModal = true
		}
	}
	if !hasModal {
		t.Fatalf("missing 文件预览 modal title text")
	}
	var matchedLines int
	for i, txt := range snap.Texts {
		if txt.Layer != modalLayer {
			continue
		}
		val := strings.TrimSpace(txt.Value)
		if val == "" || !strings.Contains(m.previewModalNote, val) {
			continue
		}
		w := snap.TextWidths[i]
		if w <= 0 {
			t.Fatalf("expected positive measured width for preview note line %q", val)
		}
		left := txt.Bounds.X
		right := left + w
		if left < 220 || right > 860 {
			t.Fatalf("preview note line %q overflows modal bounds: left=%.1f right=%.1f (width=%.1f, expected within [220, 860])",
				val, left, right, w)
		}
		matchedLines++
	}
	if matchedLines < 2 {
		t.Fatalf("expected previewModalNote to wrap into at least 2 lines, got %d (note=%q)", matchedLines, m.previewModalNote)
	}
}

func TestSlowOperationsRenderProgressFeedback(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	m := NewModel()
	m.shortcutModalOpen = false
	var delivery app.Delivery
	driver, err := app.NewDriver(NewConfig(m, &delivery), nil)
	if err != nil {
		t.Fatalf("app.NewDriver failed: %v", err)
	}
	defer driver.Close()

	// 1. Pinned cleanup progress bar with cancel button on PageStorage
	m.active = PageStorage
	m.cleaning = true
	m.cleanCancel = func() {}
	m.cleanProgress = storage.CleanProgress{
		Phase:       "正在移入回收站...",
		Done:        500,
		Total:       17214,
		Freed:       128 * 1024 * 1024,
		CurrentFile: "257_t.dat",
	}
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint cleaning progress failed: %v", err)
	}
	snap := driver.Snapshot()
	var foundPhase, foundCancel bool
	for _, txt := range snap.Texts {
		if strings.Contains(txt.Value, "正在移入回收站...") {
			foundPhase = true
		}
	}
	for _, h := range snap.Hits {
		if h.Label == "取消" {
			foundCancel = true
		}
	}
	if !foundPhase || !foundCancel {
		t.Fatalf("expected pinned progress phase and 取消 hit: foundPhase=%v foundCancel=%v", foundPhase, foundCancel)
	}

	// 2. Account deletion pinned indeterminate progress
	m.cleaning = false
	m.cleanCancel = nil
	m.deletingAccount = true
	m.deleteAccountTarget = storage.AccountDir{DisplayName: "wxid_demo"}
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint deletingAccount progress failed: %v", err)
	}
	foundDel := false
	for _, txt := range driver.Snapshot().Texts {
		if strings.Contains(txt.Value, "正在将账号目录移入回收站...") {
			foundDel = true
		}
	}
	if !foundDel {
		t.Fatalf("expected deletingAccount pinned progress text")
	}

	// 3. Patcher & rule update progress
	m.deletingAccount = false
	m.active = PagePatcher
	m.patching = true
	m.patchingPhase = "正在为 Weixin 安装补丁..."
	m.updatingRules = true
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint patcher progress failed: %v", err)
	}

	// 4. Multi-instance mutex unlock progress
	m.patching = false
	m.updatingRules = false
	m.active = PageMulti
	m.procUnlocking = true
	m.multiUnlockTotal = 2
	m.multiUnlockDone = 1
	m.multiUnlockCurrentPID = 1234
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint multi unlock progress failed: %v", err)
	}

	// 5. Backup diff preview progress
	m.procUnlocking = false
	m.active = PageBackup
	m.backupDiffing = true
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint backup diff progress failed: %v", err)
	}
	m.backupDiffing = false

	// 6. confirmRecycleRisk modal text wraps cleanly within 520px modal bounds ([280, 800] at 1080px width)
	m.active = PageStorage
	now := time.Now()
	highFile := storage.FileEntry{
		Path:    `D:\wx\business\migrate\local\p\big.bin`,
		RelPath: `business\migrate\local\p\big.bin`,
		Name:    "big.bin",
		Size:    10 * 1024 * 1024,
		ModTime: now,
	}
	encFile := storage.FileEntry{
		Path:    `D:\wx\msg\attach\abc\2026-04\Img\257_t.dat`,
		RelPath: `msg\attach\abc\2026-04\Img\257_t.dat`,
		Name:    "257_t.dat",
		Size:    256 * 1024,
		ModTime: now,
	}
	m.scanReport = &storage.ScanReport{
		Root: `D:\wx`,
		DuplicateGroups: []storage.DuplicateGroup{
			{Hash: "h1", FileSize: highFile.Size, KeepIndex: 0, Files: []storage.FileEntry{highFile, highFile}},
			{Hash: "h2", FileSize: encFile.Size, KeepIndex: 0, Files: []storage.FileEntry{encFile, encFile}},
		},
	}
	m.dupFileChecks = [][]bool{
		{true, false},
		{true, false},
	}
	m.confirmRecycleRisk = true
	if err := driver.Paint(); err != nil {
		t.Fatalf("Paint confirmRecycleRisk modal failed: %v", err)
	}
	riskSnap := driver.Snapshot()
	var modalLayer uint16
	var hasModal bool
	for _, txt := range riskSnap.Texts {
		if txt.Value == "风险提示：包含需谨慎清理的文件" && (!hasModal || txt.Layer > modalLayer) {
			modalLayer = txt.Layer
			hasModal = true
		}
	}
	if !hasModal {
		t.Fatalf("missing confirmRecycleRisk modal title text")
	}
	checkedWarningLines := 0
	for i, txt := range riskSnap.Texts {
		if txt.Layer != modalLayer {
			continue
		}
		val := strings.TrimSpace(txt.Value)
		if val == "" {
			continue
		}
		if strings.HasPrefix(val, "•") || strings.Contains(val, "高风险") || strings.Contains(val, "加密图片") || strings.Contains(val, "强烈建议") {
			w := riskSnap.TextWidths[i]
			if w <= 0 {
				continue
			}
			left := txt.Bounds.X
			right := left + w
			if left < 280 || right > 800 {
				t.Fatalf("confirmRecycleRisk line %q overflows modal bounds: left=%.1f right=%.1f (expected within [280, 800])",
					val, left, right)
			}
			checkedWarningLines++
		}
	}
	if checkedWarningLines < 3 {
		t.Fatalf("expected at least 3 checked warning lines in confirmRecycleRisk modal, got %d", checkedWarningLines)
	}
}

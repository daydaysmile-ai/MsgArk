package storage

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScanDedupHardlinkAndBackup(t *testing.T) {
	root := t.TempDir()
	write := func(rel string, data []byte) string {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	dupData := bytes.Repeat([]byte("HELLO-WECHAT-DUP-"), 200) // > 1KB
	sameSizeDiff := bytes.Repeat([]byte("DIFFERENT-DATA---"), 200)
	if len(dupData) != len(sameSizeDiff) {
		t.Fatalf("test setup sizes must match")
	}

	p1 := write("FileStorage/File/2026-01/report.pdf", dupData)
	p2 := write("FileStorage/File/2026-02/report_copy.pdf", dupData)
	_ = write("FileStorage/File/2026-02/other.pdf", sameSizeDiff)
	_ = write("FileStorage/Cache/temp.dat", bytes.Repeat([]byte{0x11}, 2048))
	// Identical content inside Msg/db_storage MUST be excluded from duplicates.
	_ = write("db_storage/message/msg1.db", dupData)
	_ = write("db_storage/message/msg2.db", dupData)

	// Make p2 newer so it becomes KeepIndex=0
	future := time.Now().Add(10 * time.Minute)
	_ = os.Chtimes(p2, future, future)

	report, err := ScanAccount(context.Background(), root, ScanOptions{MinDupSize: 1024}, nil)
	if err != nil {
		t.Fatalf("ScanAccount failed: %v", err)
	}
	if report.TotalFiles != 6 {
		t.Fatalf("expected 6 files, got %d", report.TotalFiles)
	}
	if report.CacheBytes != 2048 {
		t.Fatalf("expected 2048 cache bytes, got %d", report.CacheBytes)
	}
	if len(report.DuplicateGroups) != 1 {
		t.Fatalf("expected 1 duplicate group (DBs excluded & diff content excluded), got %d", len(report.DuplicateGroups))
	}
	g := report.DuplicateGroups[0]
	if g.Files[g.KeepIndex].Path != p2 {
		t.Fatalf("expected newer file p2 to be kept, got %s", g.Files[g.KeepIndex].Path)
	}

	// Hardlink dedup
	res, err := HardlinkDeduplicate(report.DuplicateGroups)
	if err != nil {
		t.Fatalf("HardlinkDeduplicate failed: %v", err)
	}
	if res.Processed != 1 || res.Freed != int64(len(dupData)) {
		t.Fatalf("unexpected hardlink result: %+v", res)
	}
	i1, _ := os.Stat(p1)
	i2, _ := os.Stat(p2)
	if !os.SameFile(i1, i2) {
		t.Fatalf("expected p1 and p2 to share the same NTFS file ID after hardlink dedup")
	}

	// Cache cleanup (permanent delete for deterministic test)
	cres, err := CleanCache(report, false)
	if err != nil || cres.Processed != 1 || cres.Freed != 2048 {
		t.Fatalf("unexpected cache clean result: %+v err=%v", cres, err)
	}

	// Incremental backup: 1st run copies all non-cache files (5 files)
	bakDir := t.TempDir()
	sum1, err := IncrementalBackup(context.Background(), root, bakDir, ScopeAll, nil)
	if err != nil {
		t.Fatalf("backup 1 failed: %v", err)
	}
	if sum1.CopiedFiles != 5 || sum1.SkippedFiles != 0 {
		t.Fatalf("unexpected backup 1 summary: %+v", sum1)
	}

	// Incremental backup: 2nd run skips all 5 unchanged files
	sum2, err := IncrementalBackup(context.Background(), root, bakDir, ScopeAll, nil)
	if err != nil {
		t.Fatalf("backup 2 failed: %v", err)
	}
	if sum2.CopiedFiles != 0 || sum2.SkippedFiles != 5 {
		t.Fatalf("unexpected backup 2 summary: %+v", sum2)
	}

	// Restore into a fresh directory
	restoreDir := t.TempDir()
	rsum, err := RestoreBackup(context.Background(), bakDir, restoreDir, true, nil)
	if err != nil {
		t.Fatalf("RestoreBackup failed: %v", err)
	}
	if rsum.RestoredFiles != 5 {
		t.Fatalf("expected 5 restored files, got %+v", rsum)
	}
}

func TestValidateDeletableAccountDirSafety(t *testing.T) {
	base := t.TempDir()
	// Wrapper folders must be rejected.
	for _, name := range []string{"WeChat Files", "xwechat_files"} {
		p := filepath.Join(base, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := ValidateDeletableAccountDir(p); err == nil {
			t.Errorf("expected wrapper folder %q to be rejected", p)
		}
	}
	// Drive root must be rejected.
	if err := ValidateDeletableAccountDir(`C:\`); err == nil {
		t.Errorf("expected drive root to be rejected")
	}
	// User home must be rejected.
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if err := ValidateDeletableAccountDir(home); err == nil {
			t.Errorf("expected user home dir %q to be rejected", home)
		}
	}
	// Specific account subfolder under wrapper must pass.
	acc := filepath.Join(base, "WeChat Files", "wxid_test123")
	if err := os.MkdirAll(acc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ValidateDeletableAccountDir(acc); err != nil {
		t.Errorf("expected account dir %q to pass validation, got: %v", acc, err)
	}
}

func TestReadWeChat4ConfigRootsAndIgnoredAllUsers(t *testing.T) {
	if !isIgnoredAccountFolder("all_users") {
		t.Errorf("expected all_users to be ignored")
	}
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "Tencent", "xwechat", "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	customRoot := filepath.Join(tmp, "CustomData")
	iniPath := filepath.Join(cfgDir, "51a1ff.ini")
	if err := os.WriteFile(iniPath, []byte("\uFEFF"+customRoot+"\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	roots := readWeChat4ConfigRoots(tmp)
	want := filepath.Join(customRoot, "xwechat_files")
	found := false
	for _, r := range roots {
		if r == want {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected %q in roots %v", want, roots)
	}
}

func TestExplainFileAndSmartKeepIndex(t *testing.T) {
	cases := []struct {
		rel     string
		wantR   RiskLevel
		wantEnc bool
	}{
		{"msg/attach/3cfd/2026-04/Img/257_t.dat", RiskMedium, true},
		{"msg/attach/3cfd/2026-04/Img/257.dat", RiskMedium, true},
		{"business/migrate/local/p/foo.pdf", RiskHigh, false},
		{"msg/file/2024-06/report.pdf", RiskMedium, false},
		{"cache/temp.tmp", RiskLow, false},
		{"apm_record/stat.bin", RiskLow, false},
		{"db_storage/message/msg.db", RiskHigh, false},
	}
	for _, tc := range cases {
		got := ExplainFile(tc.rel)
		if got.Risk != tc.wantR || got.IsEncryptedMedia != tc.wantEnc {
			t.Errorf("ExplainFile(%q) = {Risk:%v Enc:%v Type:%q}, want {Risk:%v Enc:%v}",
				tc.rel, got.Risk, got.IsEncryptedMedia, got.TypeLabel, tc.wantR, tc.wantEnc)
		}
	}

	now := time.Now()
	files := []FileEntry{
		{RelPath: "business/migrate/local/p/doc.pdf", ModTime: now},
		{RelPath: "msg/file/2025-10/doc.pdf", ModTime: now.Add(-time.Hour)},
	}
	if idx := SmartKeepIndex(files, false); idx != 1 {
		t.Fatalf("expected SmartKeepIndex to prefer msg/file (idx 1), got %d", idx)
	}
}

func TestDecodeThumbnailXORAndV4Magic(t *testing.T) {
	dir := t.TempDir()
	// Create a valid 16x16 PNG, XOR every byte with 0x5A, and save as .dat
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 10, G: 190, B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	xored := make([]byte, buf.Len())
	for i, b := range buf.Bytes() {
		xored[i] = b ^ 0x5A
	}
	datPath := filepath.Join(dir, "sample.dat")
	if err := os.WriteFile(datPath, xored, 0o644); err != nil {
		t.Fatal(err)
	}
	thumb, tag, err := DecodeThumbnail(datPath, 64)
	if err != nil {
		t.Fatalf("DecodeThumbnail XOR PNG failed: %v", err)
	}
	if thumb.Bounds().Dx() != 16 || tag != "XOR-PNG" {
		t.Fatalf("unexpected thumbnail %v tag=%q", thumb.Bounds(), tag)
	}

	// WeChat 4.x V2 magic header must return ErrEncryptedV4
	v4Path := filepath.Join(dir, "v4.dat")
	if err := os.WriteFile(v4Path, []byte{0x07, 0x08, 0x56, 0x32, 0x00, 0x01, 0x02, 0x03, 0x04}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecodeThumbnail(v4Path, 64); !errors.Is(err, ErrEncryptedV4) {
		t.Fatalf("expected ErrEncryptedV4, got %v", err)
	}
}

func TestLargeFilesWhitelistMoveDiffAndVerify(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	bak := t.TempDir()

	write := func(rel string, data []byte) string {
		p := filepath.Join(src, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	big := bytes.Repeat([]byte("BIGDATA-"), 2048) // 16 KB
	pBig := write("msg/file/2026-01/huge.pdf", big)
	_ = write("msg/file/2026-01/keep_ignored.pdf", big)

	rep, err := ScanAccount(context.Background(), src, ScanOptions{
		MinDupSize:   1024,
		MinLargeSize: 8 * 1024,
		Whitelist:    []string{`msg/file/2026-01/keep_ignored.pdf`},
	}, nil)
	if err != nil {
		t.Fatalf("ScanAccount failed: %v", err)
	}
	if rep.WhitelistedSkipped != 1 || len(rep.LargeFiles) != 1 || len(rep.MonthlyStats) != 1 {
		t.Fatalf("unexpected report: skipped=%d large=%d months=%d",
			rep.WhitelistedSkipped, len(rep.LargeFiles), len(rep.MonthlyStats))
	}

	// Diff before backup
	diff, err := CompareBackupDiff(src, bak, ScopeAll)
	if err != nil || diff.NewFiles != 2 {
		t.Fatalf("expected 2 new files in diff, got %+v err=%v", diff, err)
	}
	if _, err := IncrementalBackup(context.Background(), src, bak, ScopeAll, nil); err != nil {
		t.Fatal(err)
	}
	// Verify clean backup passes
	vres, err := VerifyBackupIntegrity(context.Background(), bak, nil)
	if err != nil || vres.VerifiedFiles != 2 || vres.CorruptedFiles != 0 {
		t.Fatalf("expected clean verify, got %+v err=%v", vres, err)
	}
	// Tamper one byte in backup and confirm VerifyBackupIntegrity detects it
	tamper := filepath.Join(bak, "msg", "file", "2026-01", "huge.pdf")
	b, _ := os.ReadFile(tamper)
	b[0] ^= 0xFF
	_ = os.WriteFile(tamper, b, 0o644)
	vres2, err := VerifyBackupIntegrity(context.Background(), bak, nil)
	if err != nil || vres2.CorruptedFiles != 1 {
		t.Fatalf("expected 1 corrupted file, got %+v err=%v", vres2, err)
	}

	// MoveFilesToDir
	mres, err := MoveFilesToDir([]string{pBig}, dst)
	if err != nil || mres.Processed != 1 {
		t.Fatalf("MoveFilesToDir failed: %+v err=%v", mres, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "huge.pdf")); err != nil {
		t.Fatalf("expected moved file in dst: %v", err)
	}
}

func TestHashCacheAcceleratesSecondScanAndSkipsHardlinks(t *testing.T) {
	root := t.TempDir()
	cachePath := filepath.Join(t.TempDir(), "hashcache.gob")

	// Create a duplicate pair (>24KB to exercise 3-point partial hash)
	payload := bytes.Repeat([]byte("MsgArk-HashCache-Test-Data-0123456789ABCDEF"), 1200)
	dirA := filepath.Join(root, "msg", "file", "2026-01")
	dirB := filepath.Join(root, "msg", "file", "2026-02")
	_ = os.MkdirAll(dirA, 0o755)
	_ = os.MkdirAll(dirB, 0o755)
	dupA := filepath.Join(dirA, "dup.bin")
	dupB := filepath.Join(dirB, "dup.bin")
	if err := os.WriteFile(dupA, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dupB, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	// Create a hardlinked-only pair (should be skipped before Stage 3)
	hlPayload := bytes.Repeat([]byte("HARDLINK-ONLY-PAYLOAD-"), 2000)
	hlA := filepath.Join(dirA, "hl.bin")
	hlB := filepath.Join(dirB, "hl.bin")
	if err := os.WriteFile(hlA, hlPayload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(hlA, hlB); err != nil {
		t.Fatalf("os.Link failed: %v", err)
	}

	opts := ScanOptions{MinDupSize: 1024, CachePath: cachePath}
	rep1, err := ScanAccount(context.Background(), root, opts, nil)
	if err != nil {
		t.Fatalf("first scan failed: %v", err)
	}
	if len(rep1.DuplicateGroups) != 1 {
		t.Fatalf("expected 1 duplicate group (hardlinked pair excluded), got %d", len(rep1.DuplicateGroups))
	}
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("expected hash cache file created at %s: %v", cachePath, err)
	}

	// Second scan should hit cache for both partial and full digests
	rep2, err := ScanAccount(context.Background(), root, opts, nil)
	if err != nil {
		t.Fatalf("second scan failed: %v", err)
	}
	if rep2.CacheHits == 0 {
		t.Fatalf("expected CacheHits > 0 on second scan, got 0")
	}
	if len(rep2.DuplicateGroups) != 1 {
		t.Fatalf("expected 1 duplicate group on second scan, got %d", len(rep2.DuplicateGroups))
	}

	// Explicit per-file HardlinkDeduplicateTargets check on a separate pair
	tPayload := bytes.Repeat([]byte("TARGET-HARDLINK-PAYLOAD-"), 1500)
	tA := filepath.Join(root, "msg", "file", "2026-03", "target_keep.bin")
	tB := filepath.Join(root, "msg", "file", "2026-03", "target_link.bin")
	_ = os.MkdirAll(filepath.Dir(tA), 0o755)
	_ = os.WriteFile(tA, tPayload, 0o644)
	_ = os.WriteFile(tB, tPayload, 0o644)
	tres, err := HardlinkDeduplicateTargets([]HardlinkGroup{{KeepPath: tA, LinkPaths: []string{tB}}})
	if err != nil || tres.Processed != 1 {
		t.Fatalf("HardlinkDeduplicateTargets failed: %+v err=%v", tres, err)
	}
	tiA, _ := os.Stat(tA)
	tiB, _ := os.Stat(tB)
	if !os.SameFile(tiA, tiB) {
		t.Fatalf("expected tA and tB to be hardlinked")
	}

	// Modify dupB -> cache must invalidate and report 0 duplicate groups
	mod := append(append([]byte(nil), payload...), []byte("CHANGED")...)
	if err := os.WriteFile(dupB, mod, 0o644); err != nil {
		t.Fatal(err)
	}
	// third scan -> 0 duplicates
	rep3, err := ScanAccount(context.Background(), root, opts, nil)
	if err != nil {
		t.Fatalf("third scan failed: %v", err)
	}
	if len(rep3.DuplicateGroups) != 0 {
		t.Fatalf("expected 0 duplicate groups after modification, got %d", len(rep3.DuplicateGroups))
	}
}

func TestPruneReportExportCSVAndShellThumb(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	p1 := filepath.Join(src, "msg", "file", "2026-01", "a.bin")
	p2 := filepath.Join(src, "msg", "file", "2026-02", "b.bin")
	_ = os.MkdirAll(filepath.Dir(p1), 0o755)
	_ = os.MkdirAll(filepath.Dir(p2), 0o755)
	data := bytes.Repeat([]byte("PRUNE-DATA-"), 200)
	_ = os.WriteFile(p1, data, 0o644)
	_ = os.WriteFile(p2, data, 0o644)
	t1 := time.Date(2026, 1, 10, 12, 0, 0, 0, time.Local)
	_ = os.Chtimes(p1, t1, t1)

	rep, err := ScanAccount(context.Background(), src, ScanOptions{MinDupSize: 1024}, nil)
	if err != nil {
		t.Fatalf("ScanAccount failed: %v", err)
	}
	if len(rep.DuplicateGroups) != 1 || rep.TotalFiles != 2 {
		t.Fatalf("unexpected initial report: files=%d dups=%d", rep.TotalFiles, len(rep.DuplicateGroups))
	}

	// Export CSV report with UTF-8 BOM
	csvPath := filepath.Join(dst, "report.csv")
	if err := ExportScanReportCSV(rep, csvPath); err != nil {
		t.Fatalf("ExportScanReportCSV failed: %v", err)
	}
	rawCSV, err := os.ReadFile(csvPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(rawCSV) < 3 || rawCSV[0] != 0xEF || rawCSV[1] != 0xBB || rawCSV[2] != 0xBF {
		t.Fatalf("expected UTF-8 BOM in CSV report")
	}
	if !bytes.Contains(rawCSV, []byte("MsgArk")) || !bytes.Contains(rawCSV, []byte("2026-01")) {
		t.Fatalf("CSV report missing expected sections")
	}

	// PruneScanReport after removing p2
	PruneScanReport(rep, []string{p2}, nil)
	if rep.TotalFiles != 1 || len(rep.DuplicateGroups) != 0 || rep.DuplicateBytes != 0 {
		t.Fatalf("unexpected report after prune: total=%d dups=%d dupBytes=%d", rep.TotalFiles, len(rep.DuplicateGroups), rep.DuplicateBytes)
	}

	// MoveFilesToDirByMonth moves p1 into 2026-01/a.bin and returns SucceededPaths
	mres, err := MoveFilesToDirByMonth([]string{p1}, dst)
	if err != nil || mres.Processed != 1 || len(mres.SucceededPaths) != 1 {
		t.Fatalf("MoveFilesToDirByMonth failed: %+v err=%v", mres, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "2026-01", "a.bin")); err != nil {
		t.Fatalf("expected file moved into 2026-01 subdir: %v", err)
	}

	// DecodeImageBytes lossless check on XOR .dat
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	xored := make([]byte, pngBuf.Len())
	for i, b := range pngBuf.Bytes() {
		xored[i] = b ^ 0x33
	}
	datPath := filepath.Join(dst, "lossless.dat")
	_ = os.WriteFile(datPath, xored, 0o644)
	gotRaw, ext, tag, err := DecodeImageBytes(datPath)
	if err != nil || ext != ".png" || tag != "XOR-PNG" || !bytes.Equal(gotRaw, pngBuf.Bytes()) {
		t.Fatalf("DecodeImageBytes mismatch: ext=%q tag=%q err=%v", ext, tag, err)
	}

	// Smoke-test DecodeShellThumbnail on a real PNG (must never panic)
	pngPath := filepath.Join(dst, "shell.png")
	_ = os.WriteFile(pngPath, pngBuf.Bytes(), 0o644)
	_, _, _ = DecodeShellThumbnail(pngPath, 64)
}

func TestCleanerWithProgressAndCancel(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()

	// 1. MoveFilesToDirWithProgress on 3 files
	var movePaths []string
	for _, name := range []string{"a.bin", "b.bin", "c.bin"} {
		p := filepath.Join(src, name)
		if err := os.WriteFile(p, bytes.Repeat([]byte("MOVE-"), 64), 0o644); err != nil {
			t.Fatal(err)
		}
		movePaths = append(movePaths, p)
	}
	var moveEvents []CleanProgress
	mres, err := MoveFilesToDirWithProgress(context.Background(), movePaths, dst, func(p CleanProgress) {
		moveEvents = append(moveEvents, p)
	})
	if err != nil || mres.Processed != 3 {
		t.Fatalf("MoveFilesToDirWithProgress failed: %+v err=%v", mres, err)
	}
	if len(moveEvents) == 0 || moveEvents[len(moveEvents)-1].Total != 3 || moveEvents[len(moveEvents)-1].Done != 3 {
		t.Fatalf("unexpected move progress events: %+v", moveEvents)
	}

	// 2. HardlinkDeduplicateTargetsWithProgress
	hlDir := t.TempDir()
	keep := filepath.Join(hlDir, "keep.bin")
	dup1 := filepath.Join(hlDir, "dup1.bin")
	dup2 := filepath.Join(hlDir, "dup2.bin")
	payload := bytes.Repeat([]byte("HLPROG-"), 128)
	for _, p := range []string{keep, dup1, dup2} {
		if err := os.WriteFile(p, payload, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var hlEvents []CleanProgress
	hres, err := HardlinkDeduplicateTargetsWithProgress(
		context.Background(),
		[]HardlinkGroup{{KeepPath: keep, LinkPaths: []string{dup1, dup2}}},
		func(p CleanProgress) { hlEvents = append(hlEvents, p) },
	)
	if err != nil || hres.Processed != 2 {
		t.Fatalf("HardlinkDeduplicateTargetsWithProgress failed: %+v err=%v", hres, err)
	}
	if len(hlEvents) == 0 || hlEvents[len(hlEvents)-1].Total != 2 || hlEvents[len(hlEvents)-1].Done != 2 {
		t.Fatalf("unexpected hardlink progress events: %+v", hlEvents)
	}

	// 3. DeletePermanentlyWithProgress: normal progress & pre-canceled context
	delDir := t.TempDir()
	d1 := filepath.Join(delDir, "d1.bin")
	d2 := filepath.Join(delDir, "d2.bin")
	_ = os.WriteFile(d1, []byte("del1"), 0o644)
	_ = os.WriteFile(d2, []byte("del2"), 0o644)

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := DeletePermanentlyWithProgress(canceledCtx, []string{d1, d2}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled for pre-canceled delete, got %v", err)
	}
	if _, err := os.Stat(d1); err != nil {
		t.Fatalf("expected d1 preserved after canceled context: %v", err)
	}

	var delEvents []CleanProgress
	dres, err := DeletePermanentlyWithProgress(context.Background(), []string{d1, d2}, func(p CleanProgress) {
		delEvents = append(delEvents, p)
	})
	if err != nil || dres.Processed != 2 {
		t.Fatalf("DeletePermanentlyWithProgress failed: %+v err=%v", dres, err)
	}
	if len(delEvents) == 0 || delEvents[len(delEvents)-1].Total != 2 || delEvents[len(delEvents)-1].Done != 2 {
		t.Fatalf("unexpected delete progress events: %+v", delEvents)
	}
}

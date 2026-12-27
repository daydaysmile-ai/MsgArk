package storage

// PruneScanReport updates rep in place after files were removed/moved or
// hardlink-deduplicated, avoiding a full disk rescan.
func PruneScanReport(rep *ScanReport, removedPaths, hardlinkedPaths []string) {
	if rep == nil || (len(removedPaths) == 0 && len(hardlinkedPaths) == 0) {
		return
	}

	removedSet := make(map[string]struct{}, len(removedPaths))
	for _, p := range removedPaths {
		if p != "" {
			removedSet[normCacheKey(p)] = struct{}{}
		}
	}
	hardlinkedSet := make(map[string]struct{}, len(hardlinkedPaths))
	for _, p := range hardlinkedPaths {
		if p != "" {
			hardlinkedSet[normCacheKey(p)] = struct{}{}
		}
	}

	// Collect unique size+category metadata for removed paths before pruning
	// so TotalFiles, TotalBytes, and CategoryStats are decremented exactly once.
	type fileMeta struct {
		size int64
		cat  Category
	}
	removedInfo := make(map[string]fileMeta, len(removedSet))
	recordRemoved := func(fe FileEntry) {
		k := normCacheKey(fe.Path)
		if _, isRem := removedSet[k]; isRem {
			if _, seen := removedInfo[k]; !seen {
				removedInfo[k] = fileMeta{size: fe.Size, cat: fe.Category}
			}
		}
	}
	for _, fe := range rep.CacheFiles {
		recordRemoved(fe)
	}
	for _, item := range rep.LargeFiles {
		recordRemoved(item.Entry)
	}
	for _, ms := range rep.MonthlyStats {
		for _, fe := range ms.Files {
			recordRemoved(fe)
		}
	}
	for _, g := range rep.DuplicateGroups {
		for _, fe := range g.Files {
			recordRemoved(fe)
		}
	}

	catIdx := make(map[Category]int, len(rep.CategoryStats))
	for i, cs := range rep.CategoryStats {
		catIdx[cs.Category] = i
	}
	for _, meta := range removedInfo {
		if rep.TotalFiles > 0 {
			rep.TotalFiles--
		}
		rep.TotalBytes -= meta.size
		if rep.TotalBytes < 0 {
			rep.TotalBytes = 0
		}
		if idx, ok := catIdx[meta.cat]; ok {
			if rep.CategoryStats[idx].Count > 0 {
				rep.CategoryStats[idx].Count--
			}
			rep.CategoryStats[idx].Bytes -= meta.size
			if rep.CategoryStats[idx].Bytes < 0 {
				rep.CategoryStats[idx].Bytes = 0
			}
		}
	}

	// Prune CacheFiles
	if len(removedSet) > 0 && len(rep.CacheFiles) > 0 {
		kept := rep.CacheFiles[:0]
		var cacheBytes int64
		for _, fe := range rep.CacheFiles {
			if _, isRem := removedSet[normCacheKey(fe.Path)]; isRem {
				continue
			}
			kept = append(kept, fe)
			cacheBytes += fe.Size
		}
		rep.CacheFiles = kept
		rep.CacheBytes = cacheBytes
	}

	// Prune LargeFiles
	if len(removedSet) > 0 && len(rep.LargeFiles) > 0 {
		kept := rep.LargeFiles[:0]
		for _, item := range rep.LargeFiles {
			if _, isRem := removedSet[normCacheKey(item.Entry.Path)]; isRem {
				continue
			}
			kept = append(kept, item)
		}
		rep.LargeFiles = kept
	}

	// Prune MonthlyStats
	if len(removedSet) > 0 && len(rep.MonthlyStats) > 0 {
		keptMonths := rep.MonthlyStats[:0]
		for _, ms := range rep.MonthlyStats {
			keptFiles := ms.Files[:0]
			var bytes int64
			for _, fe := range ms.Files {
				if _, isRem := removedSet[normCacheKey(fe.Path)]; isRem {
					continue
				}
				keptFiles = append(keptFiles, fe)
				bytes += fe.Size
			}
			if len(keptFiles) == 0 {
				continue
			}
			ms.Files = keptFiles
			ms.Count = len(keptFiles)
			ms.Bytes = bytes
			keptMonths = append(keptMonths, ms)
		}
		rep.MonthlyStats = keptMonths
	}

	// Prune DuplicateGroups & account for freed physical bytes from hardlinks
	keptGroups := rep.DuplicateGroups[:0]
	var dupBytes int64
	for _, g := range rep.DuplicateGroups {
		hadHardlink := false
		hadRemoved := false
		if len(removedSet) > 0 || len(hardlinkedSet) > 0 {
			for _, fe := range g.Files {
				k := normCacheKey(fe.Path)
				if _, ok := removedSet[k]; ok {
					hadRemoved = true
				}
				if _, ok := hardlinkedSet[k]; ok {
					hadHardlink = true
				}
			}
		}
		if !hadRemoved && !hadHardlink {
			keptGroups = append(keptGroups, g)
			dupBytes += g.ReclaimableBytes
			continue
		}

		oldReclaim := g.ReclaimableBytes
		if hadRemoved {
			keptFiles := make([]FileEntry, 0, len(g.Files))
			for _, fe := range g.Files {
				if _, ok := removedSet[normCacheKey(fe.Path)]; ok {
					continue
				}
				keptFiles = append(keptFiles, fe)
			}
			g.Files = keptFiles
		}
		if len(g.Files) < 2 {
			if hadHardlink && !hadRemoved && oldReclaim > 0 {
				rep.TotalBytes -= oldReclaim
				if rep.TotalBytes < 0 {
					rep.TotalBytes = 0
				}
			}
			continue
		}
		uniqueInodes := len(g.Files)
		if hadHardlink {
			if counted := countUniqueFiles(g.Files); counted > 0 {
				uniqueInodes = counted
			} else {
				// All paths in a hardlinked group share the same physical file once linked.
				uniqueInodes = 1
			}
		}
		var newReclaim int64
		if uniqueInodes >= 2 {
			newReclaim = g.FileSize * int64(uniqueInodes-1)
		}
		if hadHardlink && oldReclaim > newReclaim {
			freed := oldReclaim - newReclaim
			rep.TotalBytes -= freed
			if rep.TotalBytes < 0 {
				rep.TotalBytes = 0
			}
			cat := g.Files[0].Category
			if idx, ok := catIdx[cat]; ok {
				rep.CategoryStats[idx].Bytes -= freed
				if rep.CategoryStats[idx].Bytes < 0 {
					rep.CategoryStats[idx].Bytes = 0
				}
			}
		}
		if uniqueInodes < 2 {
			continue
		}
		g.ReclaimableBytes = newReclaim
		if hadRemoved {
			g.KeepIndex = SmartKeepIndex(g.Files, false)
			g.LatestModTime = g.Files[0].ModTime
			for _, fe := range g.Files[1:] {
				if fe.ModTime.After(g.LatestModTime) {
					g.LatestModTime = fe.ModTime
				}
			}
			g.Explanation = ExplainGroup(g)
		}
		keptGroups = append(keptGroups, g)
		dupBytes += g.ReclaimableBytes
	}
	rep.DuplicateGroups = keptGroups
	rep.DuplicateBytes = dupBytes
}

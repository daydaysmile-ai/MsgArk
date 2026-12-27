package patcher

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

const Wildcard byte = 0x3F

var (
	ErrAlreadyInstalled = errors.New("补丁已安装")
	ErrPartialReplaced  = errors.New("部分特征已被替换")
	ErrMatchMismatch    = errors.New("特征码匹配数量不一致")
)

// longestLiteralSegment returns the longest contiguous non-wildcard slice of pattern
// and its offset within pattern.
func longestLiteralSegment(pattern []byte) (seg []byte, offset int, err error) {
	if len(pattern) == 0 {
		return nil, 0, errors.New("特征码不能为空")
	}
	bestStart, bestLen := 0, 0
	curStart := 0
	for i, b := range pattern {
		if b == Wildcard {
			curStart = i + 1
			continue
		}
		if l := i - curStart + 1; l > bestLen {
			bestStart = curStart
			bestLen = l
		}
	}
	if bestLen == 0 {
		return nil, 0, errors.New("特征码不能全部为通配符")
	}
	return pattern[bestStart : bestStart+bestLen], bestStart, nil
}

// boyerMooreFindAll finds all starting indices of needle in haystack within [lo, hi].
// Uses Horspool/Boyer-Moore bad-character skip table for high throughput on large DLLs.
func boyerMooreFindAll(haystack, needle []byte, lo, hi int, firstOnly bool) []int {
	m := len(needle)
	n := len(haystack)
	if m == 0 || n < m || lo > hi {
		return nil
	}
	if lo < 0 {
		lo = 0
	}
	if maxStart := n - m; hi > maxStart {
		hi = maxStart
	}
	if lo > hi {
		return nil
	}

	var shift [256]int
	for i := range shift {
		shift[i] = m
	}
	last := m - 1
	for i := 0; i < last; i++ {
		shift[needle[i]] = last - i
	}

	var out []int
	i := lo
	for i <= hi {
		j := last
		for j >= 0 && haystack[i+j] == needle[j] {
			j--
		}
		if j < 0 {
			out = append(out, i)
			if firstOnly {
				return out
			}
			i++
			continue
		}
		step := shift[haystack[i+last]]
		if step < 1 {
			step = 1
		}
		i += step
	}
	return out
}

// IsEqual checks whether content[start:start+len(pattern)] matches pattern with 0x3F wildcards.
func IsEqual(content []byte, start int, pattern []byte) bool {
	if start < 0 || start > len(content)-len(pattern) {
		return false
	}
	for i, b := range pattern {
		if b == Wildcard {
			continue
		}
		if content[start+i] != b {
			return false
		}
	}
	return true
}

// MatchAll returns all starting offsets matching pattern (supporting 0x3F wildcards).
func MatchAll(content, pattern []byte) ([]int, error) {
	if len(pattern) == 0 {
		return nil, errors.New("特征码不能为空")
	}
	if len(content) < len(pattern) {
		return nil, nil
	}
	seg, segOff, err := longestLiteralSegment(pattern)
	if err != nil {
		return nil, err
	}
	lastStart := len(content) - len(pattern)
	hits := boyerMooreFindAll(content, seg, segOff, lastStart+segOff, false)
	if len(hits) == 0 {
		return nil, nil
	}
	full := len(seg) == len(pattern)
	var out []int
	for _, h := range hits {
		idx := h - segOff
		if full || IsEqual(content, idx, pattern) {
			out = append(out, idx)
		}
	}
	return out, nil
}

// TryMatch reports whether pattern occurs at least once in content.
func TryMatch(content, pattern []byte) (int, bool, error) {
	if len(pattern) == 0 {
		return -1, false, errors.New("特征码不能为空")
	}
	if len(content) < len(pattern) {
		return -1, false, nil
	}
	seg, segOff, err := longestLiteralSegment(pattern)
	if err != nil {
		return -1, false, err
	}
	lastStart := len(content) - len(pattern)
	if len(seg) == len(pattern) {
		hits := boyerMooreFindAll(content, seg, segOff, lastStart+segOff, true)
		if len(hits) > 0 {
			return hits[0] - segOff, true, nil
		}
		return -1, false, nil
	}
	// Need to verify full pattern for each candidate anchor hit.
	lo := segOff
	hi := lastStart + segOff
	for lo <= hi {
		hits := boyerMooreFindAll(content, seg, lo, hi, true)
		if len(hits) == 0 {
			return -1, false, nil
		}
		idx := hits[0] - segOff
		if IsEqual(content, idx, pattern) {
			return idx, true, nil
		}
		lo = hits[0] + 1
	}
	return -1, false, nil
}

// FindReplacedFunctions returns the sorted list of feature categories that appear
// fully patched in content (search pattern absent, replace pattern present).
func FindReplacedFunctions(content []byte, patterns []ReplacePattern) []string {
	seen := make(map[string]struct{})
	for _, p := range patterns {
		if len(p.Search) == 0 || len(p.Replace) == 0 {
			continue
		}
		_, foundSearch, err := TryMatch(content, p.Search)
		if err != nil || foundSearch {
			continue
		}
		_, foundReplace, err := TryMatch(content, p.Replace)
		if err == nil && foundReplace && p.Category != "" {
			seen[p.Category] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// FindChanges computes binary patch changes from pattern rules against content.
func FindChanges(content []byte, patterns []ReplacePattern) ([]Change, error) {
	if len(patterns) == 0 {
		return nil, errors.New("未选择任何功能补丁")
	}
	var changes []Change
	searchFound := make([]bool, len(patterns))
	matchNum := 0

	for idx, p := range patterns {
		if len(p.Search) == 0 || len(p.Replace) == 0 {
			return nil, fmt.Errorf("功能「%s」特征码定义无效", p.Category)
		}
		if len(p.Search) != len(p.Replace) {
			return nil, fmt.Errorf("功能「%s」查找串与替换串长度不一致", p.Category)
		}
		hits, err := MatchAll(content, p.Search)
		if err != nil {
			return nil, err
		}
		searchFound[idx] = len(hits) > 0
		for _, pos := range hits {
			matchNum++
			if !IsEqual(content, pos, p.Replace) {
				cp := make(ByteArray, len(p.Replace))
				copy(cp, p.Replace)
				changes = append(changes, Change{
					Position: int64(pos),
					Content:  cp,
				})
			}
		}
	}

	if matchNum < len(patterns) {
		replacedCount := 0
		replacedSet := make(map[string]struct{})
		for idx, p := range patterns {
			if searchFound[idx] {
				continue
			}
			_, foundRep, err := TryMatch(content, p.Replace)
			if err == nil && foundRep {
				replacedCount++
				if p.Category != "" {
					replacedSet[p.Category] = struct{}{}
				}
			}
		}
		if replacedCount >= len(patterns) {
			return nil, fmt.Errorf("%w: 当前应用已安装所选功能补丁", ErrAlreadyInstalled)
		}
		if len(replacedSet) > 0 {
			names := make([]string, 0, len(replacedSet))
			for k := range replacedSet {
				names = append(names, k)
			}
			sort.Strings(names)
			return nil, fmt.Errorf("%w: 以下功能已安装，请取消勾选：%s", ErrMatchMismatch, strings.Join(names, "、"))
		}
		return nil, fmt.Errorf("%w: 实际匹配 %d 处，期望至少 %d 处（可能已打过其他补丁或当前版本特征变化）",
			ErrMatchMismatch, matchNum, len(patterns))
	}

	if matchNum != len(changes) {
		if len(changes) == 0 {
			return nil, fmt.Errorf("%w: 当前应用已安装所选功能补丁", ErrAlreadyInstalled)
		}
		return nil, fmt.Errorf("%w: 部分特征已被替换，请确认是否使用过其他补丁", ErrPartialReplaced)
	}
	return changes, nil
}

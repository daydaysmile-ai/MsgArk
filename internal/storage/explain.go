package storage

import (
	"path/filepath"
	"strings"
)

// RiskLevel classifies how safe it is to delete a file inside a WeChat data folder.
type RiskLevel uint8

const (
	RiskLow RiskLevel = iota
	RiskMedium
	RiskHigh
)

func (r RiskLevel) Label() string {
	switch r {
	case RiskLow:
		return "低风险"
	case RiskMedium:
		return "中风险"
	case RiskHigh:
		return "高风险"
	default:
		return "中风险"
	}
}

// FileExplanation describes a file's format/role inside WeChat and deletion impact.
type FileExplanation struct {
	TypeLabel        string
	Risk             RiskLevel
	Impact           string
	Advice           string
	IsEncryptedMedia bool
}

// ExplainFile inspects a path relative to the WeChat account root and returns
// its human-readable description, risk level, deletion impact, and recommendation.
func ExplainFile(relPath string) FileExplanation {
	norm := strings.ToLower(filepath.ToSlash(relPath))
	base := filepath.Base(norm)
	ext := filepath.Ext(base)

	// 1. Strictly high-risk WeChat internal/core data
	if ext == ".db" || ext == ".db-wal" || ext == ".db-shm" || ext == ".db-journal" ||
		containsAnySeg(norm, "db_storage", "msg/multi") {
		return FileExplanation{
			TypeLabel: "微信聊天数据库",
			Risk:      RiskHigh,
			Impact:    "存储聊天文字、联系人、群聊与索引的核心数据库，删除会导致聊天记录永久丢失或微信无法启动。",
			Advice:    "严禁清理（程序已自动隔离保护）",
		}
	}
	if containsAnySeg(norm, "business/migrate", "migrate") {
		return FileExplanation{
			TypeLabel: "迁移中转数据",
			Risk:      RiskHigh,
			Impact:    "微信 4.x 迁移/同步产生的内部临时副本，迁移未完成或被会话引用时删除可能导致文件缺失或异常。",
			Advice:    "不建议直接删除，如确认已完成迁移请优先使用「硬链接去重」",
		}
	}
	if containsAnySeg(norm, "config", "resource", "applet", "all_users", "all users", "business") ||
		ext == ".ini" || ext == ".cfg" || ext == ".key" || ext == ".dat_idx" {
		return FileExplanation{
			TypeLabel: "微信内部配置/资源",
			Risk:      RiskHigh,
			Impact:    "微信运行配置、小程序数据或索引资源文件，删除可能造成设置丢失、小程序异常或重新同步。",
			Advice:    "不建议清理",
		}
	}

	// 2. Low-risk disposable cache / temp / log / diagnostic files
	if containsAnySeg(norm, "apm_record", "cache", "temp", "log", "logs", "sns/cache") ||
		ext == ".tmp" || ext == ".temp" || ext == ".bak" || ext == ".log" {
		return FileExplanation{
			TypeLabel: "缓存 / 诊断日志",
			Risk:      RiskLow,
			Impact:    "临时缓存、缩略图缓存或运行诊断日志，删除后微信在需要时会自动重建，不影响聊天记录。",
			Advice:    "可安全移入回收站清理",
		}
	}

	// 3. WeChat encrypted media (.dat / _t.dat) under attach/image folders
	inMediaDir := containsAnySeg(norm, "msg/attach", "filestorage/msgattach", "filestorage/image", "img", "image")
	if ext == ".dat" && (inMediaDir || strings.HasSuffix(base, "_t.dat")) {
		if strings.HasSuffix(base, "_t.dat") {
			return FileExplanation{
				TypeLabel:        "微信缩略图 (_t.dat)",
				Risk:             RiskMedium,
				Impact:           "聊天中显示的图片缩略图（加密存储）。直接删除副本后，对应聊天记录里的图片会显示裂图或「已过期/已清理」。",
				Advice:           "强烈建议使用「硬链接去重」（释放空间且不裂图）",
				IsEncryptedMedia: true,
			}
		}
		return FileExplanation{
			TypeLabel:        "微信加密图片 (.dat)",
			Risk:             RiskMedium,
			Impact:           "聊天中接收的加密图片原图。不同会话收到同一张图会各存一份；直接删除副本会导致部分会话无法打开原图。",
			Advice:           "强烈建议使用「硬链接去重」（释放空间且不断链）",
			IsEncryptedMedia: true,
		}
	}

	// 4. Known user file formats
	if label, impact, ok := explainKnownExt(ext); ok {
		return FileExplanation{
			TypeLabel: label,
			Risk:      RiskMedium,
			Impact:    impact,
			Advice:    "建议使用「硬链接去重」保留所有聊天引用；仅保留一份时可移入回收站",
		}
	}

	return FileExplanation{
		TypeLabel: "未知格式文件",
		Risk:      RiskMedium,
		Impact:    "未识别的扩展名或内部数据文件，直接删除可能影响对应消息或功能。",
		Advice:    "建议先展开并点击「定位」查看具体内容后再决定",
	}
}

func explainKnownExt(ext string) (label, impact string, ok bool) {
	const fileMsg = "聊天接收的业务文件。直接删除副本仅保留一份，其他聊天窗口内点击将提示文件已删除或失效。"
	const mediaMsg = "聊天接收的媒体文件。直接删除副本会导致对应聊天窗口内无法直接播放或查看。"
	switch ext {
	case ".pdf":
		return "PDF 文档", fileMsg, true
	case ".doc", ".docx", ".rtf":
		return "Word 文档", fileMsg, true
	case ".xls", ".xlsx", ".csv":
		return "Excel 表格", fileMsg, true
	case ".ppt", ".pptx":
		return "PPT 演示文稿", fileMsg, true
	case ".wps", ".et", ".dps":
		return "WPS 办公文档", fileMsg, true
	case ".txt", ".md":
		return "纯文本 / Markdown", fileMsg, true
	case ".mp4", ".mov", ".avi", ".mkv", ".webm", ".flv":
		return "视频文件", mediaMsg, true
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".heic", ".svg":
		return "图片文件", mediaMsg, true
	case ".mp3", ".wav", ".m4a", ".flac", ".aac", ".silk", ".amr", ".ogg":
		return "音频 / 语音文件", mediaMsg, true
	case ".zip", ".rar", ".7z", ".tar", ".gz", ".bz2":
		return "压缩归档包", fileMsg, true
	case ".exe", ".msi", ".apk", ".dmg":
		return "安装包 / 可执行文件", "聊天接收的安装包文件，确认不再需要重装时可清理副本。", true
	case ".psd", ".ai", ".xd", ".sketch", ".fig":
		return "设计源文件", fileMsg, true
	case ".dwg", ".dxf":
		return "CAD 图纸", fileMsg, true
	case ".json", ".xml", ".yaml", ".yml", ".sql":
		return "结构化数据/脚本", fileMsg, true
	case ".ofd":
		return "OFD 电子发票/公文", fileMsg, true
	}
	return "", "", false
}

// ExplainGroup evaluates every copy in a duplicate group and returns the highest risk
// explanation so mixed groups (e.g. msg\file + business\migrate) are safely flagged.
func ExplainGroup(g DuplicateGroup) FileExplanation {
	if len(g.Files) == 0 {
		return FileExplanation{TypeLabel: "未知", Risk: RiskMedium}
	}
	best := ExplainFile(g.Files[0].RelPath)
	if g.KeepIndex >= 0 && g.KeepIndex < len(g.Files) {
		best = ExplainFile(g.Files[g.KeepIndex].RelPath)
	}
	for _, f := range g.Files {
		exp := ExplainFile(f.RelPath)
		if exp.Risk > best.Risk {
			best = exp
		}
		if exp.IsEncryptedMedia {
			best.IsEncryptedMedia = true
		}
	}
	return best
}

// SmartKeepIndex picks the safest default copy to keep:
// prefers primary msg/file or FileStorage/File locations over migrate/cache folders,
// breaking ties by newest (or oldest when keepOldest is true).
func SmartKeepIndex(files []FileEntry, keepOldest bool) int {
	if len(files) == 0 {
		return 0
	}
	score := func(fe FileEntry) int {
		norm := strings.ToLower(filepath.ToSlash(fe.RelPath))
		if containsAnySeg(norm, "msg/file", "filestorage/file") {
			return 30
		}
		if containsAnySeg(norm, "msg/video", "filestorage/video", "msg/attach", "filestorage/image", "filestorage/msgattach") {
			return 20
		}
		if containsAnySeg(norm, "business/migrate", "migrate", "cache", "temp", "apm_record") {
			return 0
		}
		return 10
	}
	bestIdx := 0
	bestScore := score(files[0])
	for i := 1; i < len(files); i++ {
		sc := score(files[i])
		if sc > bestScore {
			bestIdx = i
			bestScore = sc
			continue
		}
		if sc == bestScore {
			if keepOldest {
				if files[i].ModTime.Before(files[bestIdx].ModTime) {
					bestIdx = i
				}
			} else {
				if files[i].ModTime.After(files[bestIdx].ModTime) {
					bestIdx = i
				}
			}
		}
	}
	return bestIdx
}

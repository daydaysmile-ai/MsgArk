package uiapp

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"msgark/internal/storage"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

var nextPreviewBitmapID atomic.Uint64

func init() {
	nextPreviewBitmapID.Store(100)
}

type previewEntry struct {
	bmp    gfx.Bitmap
	hasBmp bool
	note   string
}

func nrgbaToPremulBGRA(img *image.NRGBA) gfx.Bitmap {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	bgra := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := y*img.Stride + x*4
			r := uint32(img.Pix[off+0])
			g := uint32(img.Pix[off+1])
			bl := uint32(img.Pix[off+2])
			a := uint32(img.Pix[off+3])
			dst := (y*w + x) * 4
			bgra[dst+0] = uint8((bl*a + 127) / 255)
			bgra[dst+1] = uint8((g*a + 127) / 255)
			bgra[dst+2] = uint8((r*a + 127) / 255)
			bgra[dst+3] = uint8(a)
		}
	}
	return gfx.Bitmap{
		Pix:     bgra,
		Width:   w,
		Height:  h,
		Stride:  w * 4,
		ID:      nextPreviewBitmapID.Add(1),
		Version: 1,
	}
}

func (m *Model) requestPreview(fullPath, relPath string) {
	isImg := storage.IsPreviewableImagePath(relPath)
	isShell := !isImg && storage.IsShellThumbCandidate(relPath)
	if fullPath == "" || (!isImg && !isShell) {
		return
	}
	if _, exists := m.previewCache[fullPath]; exists {
		return
	}
	if m.previewLoading[fullPath] {
		return
	}
	m.previewLoading[fullPath] = true
	go func() {
		var thumb *image.NRGBA
		var tag string
		var err error
		if isImg {
			thumb, tag, err = storage.DecodeThumbnail(fullPath, 144)
		} else {
			thumb, tag, err = storage.DecodeShellThumbnail(fullPath, 144)
		}
		var entry previewEntry
		if err != nil {
			if isImg {
				entry = previewEntry{note: err.Error()}
			} else {
				// Shell thumbnails are best-effort; avoid noisy error text on non-indexed files.
				entry = previewEntry{}
			}
		} else {
			entry = previewEntry{
				bmp:    nrgbaToPremulBGRA(thumb),
				hasBmp: true,
				note:   "预览格式: " + tag,
			}
		}
		m.post(func() {
			delete(m.previewLoading, fullPath)
			if len(m.previewCache) >= 24 {
				// Simple bounded reset to keep memory tiny
				m.previewCache = make(map[string]previewEntry)
			}
			m.previewCache[fullPath] = entry
		})
	}()
}

func isPreviewableTextPath(relPath string) bool {
	ext := strings.ToLower(filepath.Ext(relPath))
	switch ext {
	case ".txt", ".md", ".json", ".xml", ".csv", ".log", ".ini", ".cfg",
		".yaml", ".yml", ".html", ".htm", ".css", ".sql", ".py", ".go",
		".java", ".c", ".cpp", ".h", ".ts", ".sh", ".toml":
		return true
	}
	return false
}

func readTextSnippet(filePath string, maxBytes int) (string, string, error) {
	if maxBytes <= 0 {
		maxBytes = 8192
	}
	f, err := os.Open(filePath)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes+1)))
	if err != nil {
		return "", "", err
	}
	truncated := len(data) > maxBytes
	if truncated {
		data = data[:maxBytes]
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "", "", errors.New("检测到二进制内容，无法作为纯文本预览")
	}
	text := string(data)
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "?")
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	note := "文本预览"
	if truncated {
		note = "文本预览（前 8 KB）"
	}
	if strings.TrimSpace(text) == "" {
		return "（文件内容为空）", note, nil
	}
	return text, note, nil
}

func (m *Model) openFilePreview(fe storage.FileEntry, exp storage.FileExplanation) {
	m.previewModalOpen = true
	m.previewModalEntry = fe
	m.previewModalExp = exp
	m.previewModalBmp = gfx.Bitmap{}
	m.previewModalHasBmp = false
	m.previewModalText = ""
	m.previewModalNote = ""
	m.previewModalSeq++
	seq := m.previewModalSeq

	if storage.IsPreviewableImagePath(fe.RelPath) {
		m.previewModalLoading = true
		go func() {
			thumb, tag, err := storage.DecodeThumbnail(fe.Path, 560)
			var bmp gfx.Bitmap
			var hasBmp bool
			var note string
			if err != nil {
				note = err.Error()
			} else {
				bmp = nrgbaToPremulBGRA(thumb)
				hasBmp = true
				note = "预览格式：" + tag
			}
			m.post(func() {
				if m.previewModalSeq != seq {
					return
				}
				m.previewModalLoading = false
				m.previewModalBmp = bmp
				m.previewModalHasBmp = hasBmp
				m.previewModalNote = note
			})
		}()
		return
	}

	if isPreviewableTextPath(fe.RelPath) {
		m.previewModalLoading = true
		go func() {
			text, note, err := readTextSnippet(fe.Path, 8192)
			m.post(func() {
				if m.previewModalSeq != seq {
					return
				}
				m.previewModalLoading = false
				if err != nil {
					m.previewModalNote = err.Error()
				} else {
					m.previewModalText = text
					m.previewModalNote = note
				}
			})
		}()
		return
	}

	if storage.IsShellThumbCandidate(fe.RelPath) {
		m.previewModalLoading = true
		fallbackNote := "该格式（" + exp.TypeLabel + "）无可用系统缩略图，可点击下方「用系统程序打开」或「在资源管理器定位」查看。"
		go func() {
			thumb, _, err := storage.DecodeShellThumbnail(fe.Path, 520)
			var bmp gfx.Bitmap
			var hasBmp bool
			note := fallbackNote
			if err == nil && thumb != nil {
				bmp = nrgbaToPremulBGRA(thumb)
				hasBmp = true
				note = "系统缩略图预览（可点击下方「用系统程序打开」查看完整内容）"
			}
			m.post(func() {
				if m.previewModalSeq != seq {
					return
				}
				m.previewModalLoading = false
				m.previewModalBmp = bmp
				m.previewModalHasBmp = hasBmp
				m.previewModalNote = note
			})
		}()
		return
	}

	m.previewModalLoading = false
	m.previewModalNote = "该格式（" + exp.TypeLabel + "）不支持软件内直接渲染，可点击下方「用系统程序打开」或「在资源管理器定位」查看。"
}

func (m *Model) exportPreviewDatImage() {
	srcPath := m.previewModalEntry.Path
	srcName := m.previewModalEntry.Name
	if srcPath == "" {
		return
	}
	m.pickFolder("选择导出原图保存目录", func(dstDir string) {
		go func() {
			raw, ext, _, err := storage.DecodeImageBytes(srcPath)
			if err != nil {
				m.post(func() {
					m.toast("导出原图失败", err.Error(), ui.ToastError)
				})
				return
			}
			stem := strings.TrimSuffix(srcName, filepath.Ext(srcName))
			if stem == "" {
				stem = "wechat_image"
			}
			outPath := filepath.Join(dstDir, stem+ext)
			if _, statErr := os.Stat(outPath); statErr == nil {
				for i := 1; i < 10000; i++ {
					cand := filepath.Join(dstDir, fmt.Sprintf("%s_%d%s", stem, i, ext))
					if _, e := os.Stat(cand); os.IsNotExist(e) {
						outPath = cand
						break
					}
				}
			}
			if err := os.WriteFile(outPath, raw, 0o644); err != nil {
				m.post(func() {
					m.toast("导出原图失败", err.Error(), ui.ToastError)
				})
				return
			}
			m.post(func() {
				m.toast("已导出原图", outPath, ui.ToastSuccess)
			})
		}()
	})
}

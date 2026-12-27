package storage

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrEncryptedV4 is returned for WeChat 4.x V2 AES-encrypted .dat images
// that cannot be previewed without reading runtime process memory.
var ErrEncryptedV4 = errors.New("微信 4.x V2 加密图片，暂不支持无侵入预览")

const maxPreviewFileBytes = 16 * 1024 * 1024

// IsPreviewableImagePath reports whether relPath is a standard image or WeChat .dat image.
func IsPreviewableImagePath(relPath string) bool {
	lower := strings.ToLower(filepath.ToSlash(relPath))
	ext := filepath.Ext(lower)
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".bmp":
		return true
	case ".dat":
		return containsAnySeg(lower, "msg/attach", "filestorage/msgattach", "filestorage/image", "img", "image") ||
			strings.HasSuffix(lower, "_t.dat")
	}
	return false
}

// IsShellThumbCandidate reports whether relPath can be queried via the OS
// shell thumbnail provider (videos, PDFs, Office docs, WebP/HEIC, etc.).
func IsShellThumbCandidate(relPath string) bool {
	ext := strings.ToLower(filepath.Ext(relPath))
	switch ext {
	case ".mp4", ".mov", ".mkv", ".avi", ".wmv", ".webm",
		".pdf", ".docx", ".xlsx", ".pptx", ".webp", ".heic":
		return true
	}
	return false
}

// DecodeImageBytes returns the lossless decoded image bytes, lowercase file
// extension (.jpg/.png/.gif/.bmp), and format tag for a plain image or WeChat
// 3.x single-byte XOR .dat file.
func DecodeImageBytes(filePath string) (raw []byte, ext string, tag string, err error) {
	st, err := os.Stat(filePath)
	if err != nil {
		return nil, "", "", err
	}
	if st.Size() < 8 {
		return nil, "", "", errors.New("文件过小，无法识别为图片")
	}
	if st.Size() > maxPreviewFileBytes {
		return nil, "", "", errors.New("文件超过 16 MB，跳过内联缩略图预览")
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, "", "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPreviewFileBytes+1))
	if err != nil {
		return nil, "", "", err
	}
	if len(data) < 8 {
		return nil, "", "", errors.New("文件数据不足")
	}

	// Detect WeChat 4.x V2 magic header: 0x07 0x08 0x56 0x31 / 0x32
	if len(data) >= 6 && data[0] == 0x07 && data[1] == 0x08 && data[2] == 0x56 && (data[3] == 0x31 || data[3] == 0x32) {
		return nil, "", "WeChat-V2", ErrEncryptedV4
	}

	if isPlainImageMagic(data) {
		fmtName := plainImageFormat(data)
		return data, formatToExt(fmtName), fmtName, nil
	}
	if key, fmtName, ok := detectXORImageKey(data); ok {
		decoded := make([]byte, len(data))
		for i, b := range data {
			decoded[i] = b ^ key
		}
		return decoded, formatToExt(fmtName), "XOR-" + fmtName, nil
	}
	return nil, "", "", errors.New("未识别的图片编码格式（可能是新版本加密或非图片文件）")
}

func formatToExt(fmtName string) string {
	switch fmtName {
	case "PNG":
		return ".png"
	case "GIF":
		return ".gif"
	case "BMP":
		return ".bmp"
	default:
		return ".jpg"
	}
}

// DecodeThumbnail decodes a plain image or WeChat 3.x single-byte XOR .dat image
// into a resized NRGBA thumbnail fitting within maxSide x maxSide.
func DecodeThumbnail(filePath string, maxSide int) (*image.NRGBA, string, error) {
	if maxSide <= 0 {
		maxSide = 128
	}
	decoded, _, formatTag, err := DecodeImageBytes(filePath)
	if err != nil {
		return nil, formatTag, err
	}
	img, _, err := image.Decode(bytes.NewReader(decoded))
	if err != nil {
		return nil, formatTag, fmt.Errorf("图片解码失败: %w", err)
	}
	thumb := resizeFitNRGBA(img, maxSide)
	return thumb, formatTag, nil
}

func isPlainImageMagic(d []byte) bool {
	return (len(d) >= 3 && d[0] == 0xFF && d[1] == 0xD8 && d[2] == 0xFF) ||
		(len(d) >= 4 && d[0] == 0x89 && d[1] == 0x50 && d[2] == 0x4E && d[3] == 0x47) ||
		(len(d) >= 4 && d[0] == 0x47 && d[1] == 0x49 && d[2] == 0x46 && d[3] == 0x38) ||
		(len(d) >= 2 && d[0] == 0x42 && d[1] == 0x4D)
}

func plainImageFormat(d []byte) string {
	switch {
	case d[0] == 0xFF && d[1] == 0xD8:
		return "JPEG"
	case d[0] == 0x89 && d[1] == 0x50:
		return "PNG"
	case d[0] == 0x47 && d[1] == 0x49:
		return "GIF"
	default:
		return "BMP"
	}
}

func detectXORImageKey(d []byte) (byte, string, bool) {
	type sig struct {
		name  string
		magic []byte
	}
	sigs := []sig{
		{name: "JPEG", magic: []byte{0xFF, 0xD8, 0xFF}},
		{name: "PNG", magic: []byte{0x89, 0x50, 0x4E, 0x47}},
		{name: "GIF", magic: []byte{0x47, 0x49, 0x46, 0x38}},
	}
	for _, s := range sigs {
		if len(d) < len(s.magic) {
			continue
		}
		key := d[0] ^ s.magic[0]
		matched := true
		for i := 1; i < len(s.magic); i++ {
			if (d[i] ^ key) != s.magic[i] {
				matched = false
				break
			}
		}
		if matched {
			return key, s.name, true
		}
	}
	return 0, "", false
}

// resizeFitNRGBA downscales src cleanly to fit inside maxSide x maxSide while preserving aspect ratio.
func resizeFitNRGBA(src image.Image, maxSide int) *image.NRGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewNRGBA(image.Rect(0, 0, 1, 1))
	}
	dw, dh := sw, sh
	if sw > maxSide || sh > maxSide {
		if sw >= sh {
			dw = maxSide
			dh = int(float64(sh) * float64(maxSide) / float64(sw))
		} else {
			dh = maxSide
			dw = int(float64(sw) * float64(maxSide) / float64(sh))
		}
	}
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := b.Min.Y + int(float64(y)*float64(sh)/float64(dh))
		if sy >= b.Max.Y {
			sy = b.Max.Y - 1
		}
		for x := 0; x < dw; x++ {
			sx := b.Min.X + int(float64(x)*float64(sw)/float64(dw))
			if sx >= b.Max.X {
				sx = b.Max.X - 1
			}
			c := color.NRGBAModel.Convert(src.At(sx, sy)).(color.NRGBA)
			dst.SetNRGBA(x, y, c)
		}
	}
	return dst
}

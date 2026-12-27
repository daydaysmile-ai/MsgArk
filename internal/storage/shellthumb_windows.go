//go:build windows

package storage

import (
	"fmt"
	"image"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modOle32Thumb             = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeExThumb   = modOle32Thumb.NewProc("CoInitializeEx")
	procCoUninitializeThumb   = modOle32Thumb.NewProc("CoUninitialize")
	modShell32Thumb           = windows.NewLazySystemDLL("shell32.dll")
	procSHCreateItemFromName  = modShell32Thumb.NewProc("SHCreateItemFromParsingName")
	modGdi32Thumb             = windows.NewLazySystemDLL("gdi32.dll")
	procGetObjectWThumb       = modGdi32Thumb.NewProc("GetObjectW")
	procDeleteObjectThumb     = modGdi32Thumb.NewProc("DeleteObject")
	procCreateCompatibleDC    = modGdi32Thumb.NewProc("CreateCompatibleDC")
	procDeleteDCThumb         = modGdi32Thumb.NewProc("DeleteDC")
	procGetDIBitsThumb        = modGdi32Thumb.NewProc("GetDIBits")
	iidIShellItemImageFactory = windows.GUID{
		Data1: 0xbcc18b79,
		Data2: 0xba16,
		Data3: 0x442f,
		Data4: [8]byte{0x80, 0xc4, 0x8a, 0x59, 0xc3, 0x0c, 0x46, 0x3b},
	}
)

const (
	coinitApartmentThreaded = 0x2
	siigbfThumbnailOnly     = 0x00000008
	siigbfResizeToFit       = 0x00000000
	biRGB                   = 0
	dibRGBColors            = 0
)

type gdiBitmap struct {
	Type       int32
	Width      int32
	Height     int32
	WidthBytes int32
	Planes     uint16
	BitsPixel  uint16
	_          uint32
	Bits       uintptr
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type comVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	GetImage       uintptr
}

type comObj struct {
	vtbl *comVtbl
}

type shellThumbResult struct {
	img *image.NRGBA
	err error
}

// DecodeShellThumbnail extracts a file's Windows shell thumbnail (video frame,
// PDF cover, Office preview, etc.) on an isolated locked STA thread so COM
// shell extensions never touch or crash the UI thread.
func DecodeShellThumbnail(filePath string, maxSide int) (*image.NRGBA, string, error) {
	if maxSide <= 0 {
		maxSide = 144
	}
	absPath, err := filepath.Abs(filepath.Clean(filePath))
	if err != nil {
		return nil, "", err
	}
	ch := make(chan shellThumbResult, 1)
	go func() {
		var res shellThumbResult
		defer func() {
			if r := recover(); r != nil {
				res = shellThumbResult{err: fmt.Errorf("缩略图解码异常: %v", r)}
			}
			ch <- res
		}()
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hr, _, _ := procCoInitializeExThumb.Call(0, coinitApartmentThreaded)
		if hr == 0 || hr == 1 {
			defer procCoUninitializeThumb.Call()
		} else if uint32(hr) != 0x80010106 { // RPC_E_CHANGED_MODE is usable without Uninitialize
			res.err = fmt.Errorf("CoInitializeEx 失败 (0x%x)", uint32(hr))
			return
		}

		pathPtr, err := windows.UTF16PtrFromString(absPath)
		if err != nil {
			res.err = err
			return
		}
		var factory *comObj
		hr, _, _ = procSHCreateItemFromName.Call(
			uintptr(unsafe.Pointer(pathPtr)),
			0,
			uintptr(unsafe.Pointer(&iidIShellItemImageFactory)),
			uintptr(unsafe.Pointer(&factory)),
		)
		if hr != 0 || factory == nil {
			res.err = fmt.Errorf("SHCreateItemFromParsingName 失败 (0x%x)", uint32(hr))
			return
		}
		defer syscall.SyscallN(factory.vtbl.Release, uintptr(unsafe.Pointer(factory)))

		// SIZE {cx, cy} packed into one 64-bit register on Windows x64.
		packedSize := uintptr(uint32(maxSide)) | (uintptr(uint32(maxSide)) << 32)
		var hbm uintptr
		hr, _, _ = syscall.SyscallN(
			factory.vtbl.GetImage,
			uintptr(unsafe.Pointer(factory)),
			packedSize,
			siigbfResizeToFit|siigbfThumbnailOnly,
			uintptr(unsafe.Pointer(&hbm)),
		)
		if hr != 0 || hbm == 0 {
			res.err = fmt.Errorf("无可用系统缩略图 (0x%x)", uint32(hr))
			return
		}
		defer procDeleteObjectThumb.Call(hbm)

		img, err := hbitmapToNRGBA(hbm)
		if err != nil {
			res.err = err
			return
		}
		res.img = resizeFitNRGBA(img, maxSide)
	}()

	out := <-ch
	if out.err != nil {
		return nil, "", out.err
	}
	return out.img, "系统缩略图", nil
}

func hbitmapToNRGBA(hbm uintptr) (*image.NRGBA, error) {
	var bm gdiBitmap
	ret, _, _ := procGetObjectWThumb.Call(hbm, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm)))
	if ret == 0 || bm.Width <= 0 || bm.Height <= 0 {
		return nil, fmt.Errorf("读取缩略图尺寸失败")
	}
	w, h := int(bm.Width), int(bm.Height)
	hdc, _, _ := procCreateCompatibleDC.Call(0)
	if hdc == 0 {
		return nil, fmt.Errorf("创建兼容 DC 失败")
	}
	defer procDeleteDCThumb.Call(hdc)

	bih := bitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:       int32(w),
		Height:      -int32(h), // top-down DIB
		Planes:      1,
		BitCount:    32,
		Compression: biRGB,
	}
	buf := make([]byte, w*h*4)
	lines, _, _ := procGetDIBitsThumb.Call(
		hdc,
		hbm,
		0,
		uintptr(h),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&bih)),
		dibRGBColors,
	)
	if lines == 0 {
		return nil, fmt.Errorf("提取缩略图像素失败")
	}

	hasAlpha := false
	for i := 3; i < len(buf); i += 4 {
		if buf[i] != 0 {
			hasAlpha = true
			break
		}
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h*4; i += 4 {
		b := buf[i+0]
		g := buf[i+1]
		r := buf[i+2]
		a := buf[i+3]
		if !hasAlpha {
			a = 255
		}
		img.Pix[i+0] = r
		img.Pix[i+1] = g
		img.Pix[i+2] = b
		img.Pix[i+3] = a
	}
	return img, nil
}

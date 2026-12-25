package main

import (
	"math"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Confine GDI+ to vector edges. Text and flat fills stay on the native
// pixel grid. A failed startup leaves the original GDI path available.
var (
	gdiPlus   = windows.NewLazySystemDLL("gdiplus.dll")
	smoothing bool
)

//go:uintptrescapes
func gp(name string, args ...uintptr) bool {
	status, _, _ := proc(gdiPlus, name).Call(args...)
	return status == 0
}

func startSmoothing() func() {
	var input struct {
		Version            uint32
		Callback           uintptr
		NoThread, NoCodecs uint32
	}
	input.Version, input.NoCodecs = 1, 1
	var token uintptr
	smoothing = gdiPlus.Load() == nil && gp("GdiplusStartup", uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&input)), 0)
	return func() {
		if smoothing {
			smoothing = false
			gp("GdiplusShutdown", token)
		}
	}
}

// Release the Graphics object before any further GDI operations on the DC.
func (c canvas) graphics() uintptr {
	var g uintptr
	if !smoothing || !gp("GdipCreateFromHDC", c.dc, uintptr(unsafe.Pointer(&g))) {
		return 0
	}
	gp("GdipSetSmoothingMode", g, 4) // SmoothingModeAntiAlias
	return g
}

func realArg(n int) uintptr { return uintptr(math.Float32bits(float32(n))) }

func (c canvas) smoothRound(b rect, r, col, edge int) bool {
	g := c.graphics()
	if g == 0 {
		return false
	}
	defer gp("GdipDeleteGraphics", g)
	gp("GdipSetPixelOffsetMode", g, 4) // PixelOffsetModeHalf
	var path, brush uintptr
	if !gp("GdipCreatePath", 0, uintptr(unsafe.Pointer(&path))) {
		return false
	}
	defer gp("GdipDeletePath", path)
	if !gp("GdipCreateSolidFill", uintptr(edge|0xff000000), uintptr(unsafe.Pointer(&brush))) {
		return false
	}
	defer gp("GdipDeleteBrush", brush)
	// Fill nested contours instead of centering a pen across a pixel boundary.
	x, y, right, bottom := int(b.Left), int(b.Top), int(b.Right), int(b.Bottom)
	r = min(r, (right-x)/2, (bottom-y)/2)
	fill := func(inset int) bool {
		d := max(1, 2*(r-inset))
		left, top := x+inset, y+inset
		lastX, lastY := right-inset-d, bottom-inset-d
		for _, arc := range [4][3]int{{left, top, 180}, {lastX, top, 270}, {lastX, lastY, 0}, {left, lastY, 90}} {
			if !gp("GdipAddPathArcI", path, uintptr(arc[0]), uintptr(arc[1]), uintptr(d), uintptr(d), realArg(arc[2]), realArg(90)) {
				return false
			}
		}
		return gp("GdipClosePathFigure", path) && gp("GdipFillPath", g, brush, path)
	}
	if !fill(0) {
		return false
	}
	if col == edge {
		return true
	}
	return gp("GdipResetPath", path) && gp("GdipSetSolidFillColor", brush, uintptr(col|0xff000000)) && fill(px(1))
}

func (c canvas) smoothLine(x, y, x2, y2, w, col int) bool {
	g := c.graphics()
	if g == 0 {
		return false
	}
	defer gp("GdipDeleteGraphics", g)
	var pen uintptr
	if !gp("GdipCreatePen1", uintptr(col|0xff000000), realArg(w), 2, uintptr(unsafe.Pointer(&pen))) {
		return false
	}
	defer gp("GdipDeletePen", pen)
	if w%2 == 0 {
		gp("GdipSetPixelOffsetMode", g, 4)
	}
	return gp("GdipDrawLineI", g, pen, uintptr(x), uintptr(y), uintptr(x2), uintptr(y2))
}

// Grid-fit glyphs directly at the target DPI without RGB subpixel fringes.
// Keep the single-line clipping and ellipsis behavior of DrawTextW.
func (c canvas) smoothText(r rect, col int, s string, center bool) bool {
	if !smoothing {
		return false
	}
	var font, format, brush uintptr
	if !gp("GdipCreateFontFromDC", c.dc, uintptr(unsafe.Pointer(&font))) {
		return false
	}
	defer gp("GdipDeleteFont", font)
	g := c.graphics()
	if g == 0 {
		return false
	}
	defer gp("GdipDeleteGraphics", g)
	if !gp("GdipCreateStringFormat", 0x1004, 0, uintptr(unsafe.Pointer(&format))) {
		return false
	}
	defer gp("GdipDeleteStringFormat", format)
	gp("GdipSetStringFormatLineAlign", format, 1)
	if center {
		gp("GdipSetStringFormatAlign", format, 1)
	}
	gp("GdipSetStringFormatTrimming", format, 3)
	if !gp("GdipCreateSolidFill", uintptr(col|0xff000000), uintptr(unsafe.Pointer(&brush))) {
		return false
	}
	defer gp("GdipDeleteBrush", brush)
	bounds := [4]float32{float32(r.Left), float32(r.Top), float32(r.Right - r.Left), float32(r.Bottom - r.Top)}
	gp("GdipSetTextRenderingHint", g, 3)
	return gp("GdipDrawString", g, uintptr(unsafe.Pointer(u(s))), ^uintptr(0), font, uintptr(unsafe.Pointer(&bounds)), format, brush)
}

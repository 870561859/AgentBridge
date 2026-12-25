// Generate the geometric terminal logo at the native Windows icon sizes.
// Run from the repository root with go run ./tools/icon.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

func pixel(x, y float64) color.NRGBA {
	x -= 16
	y -= 16
	d := math.Hypot(max(0, math.Abs(x)-8), max(0, math.Abs(y)-8))
	if d > 7.8 {
		return color.NRGBA{}
	}
	if x >= -8 && x <= 1 && math.Abs(x+1+math.Abs(y)) < 1.65 || x >= 1 && x <= 9 && math.Abs(y-6) < 1.2 {
		return color.NRGBA{255, 255, 255, 255}
	}
	return color.NRGBA{33, 89, 213, 255}
}

// Render the tray glyphs at 4x resolution per axis for small taskbar sizes.
// Keep the stop, play and moving chevron shapes distinct without colour.
func trayPixel(x, y float64, frame int) color.NRGBA {
	x -= 16
	y -= 16
	if math.Hypot(max(0, math.Abs(x)-8), max(0, math.Abs(y)-8)) > 7.75 {
		return color.NRGBA{}
	}
	bg := color.NRGBA{36, 94, 224, 255}
	var glyph bool
	switch frame {
	case 0:
		bg = color.NRGBA{100, 116, 139, 255}
		glyph = math.Abs(x) < 6 && math.Abs(y) < 6
	case 1:
		bg = color.NRGBA{0, 151, 104, 255}
		glyph = x >= -5 && x <= 10 && math.Abs(y) < (10-x)*0.63
	default:
		x -= float64(frame-3) * 5
		glyph = math.Abs(y) <= 9 && math.Abs(x-4+0.9*math.Abs(y)) < 3.15
	}
	if glyph {
		return color.NRGBA{255, 255, 255, 255}
	}
	return bg
}

func sampleTray(x, y, size, frame int) color.NRGBA {
	var r, g, b, count int
	for sy := range 4 {
		for sx := range 4 {
			c := trayPixel((float64(x*4+sx)+0.5)*8/float64(size), (float64(y*4+sy)+0.5)*8/float64(size), frame)
			if c.A != 0 {
				r += int(c.R)
				g += int(c.G)
				b += int(c.B)
				count++
			}
		}
	}
	if count == 0 {
		return color.NRGBA{}
	}
	return color.NRGBA{uint8(r / count), uint8(g / count), uint8(b / count), uint8((255*count + 8) / 16)}
}

func writeIcon(path string, sizes []int, sample func(x, y, n int) color.NRGBA) {
	var dir, data bytes.Buffer
	binary.Write(&dir, binary.LittleEndian, []uint16{0, 1, uint16(len(sizes))})
	for _, n := range sizes {
		img := image.NewNRGBA(image.Rect(0, 0, n, n))
		for y := 0; y < n; y++ {
			for x := 0; x < n; x++ {
				img.SetNRGBA(x, y, sample(x, y, n))
			}
		}
		start := data.Len()
		if err := png.Encode(&data, img); err != nil {
			panic(err)
		}
		dir.Write([]byte{byte(n), byte(n), 0, 0, 1, 0, 32, 0})
		binary.Write(&dir, binary.LittleEndian, []uint32{uint32(data.Len() - start), uint32(6 + 16*len(sizes) + start)})
	}
	if err := os.WriteFile(path, append(dir.Bytes(), data.Bytes()...), 0644); err != nil {
		panic(err)
	}
}

func main() {
	writeIcon("assets/app.ico", []int{16, 24, 32, 48, 64, 128, 256}, func(x, y, n int) color.NRGBA {
		return pixel((float64(x)+0.5)*32/float64(n), (float64(y)+0.5)*32/float64(n))
	})
	for i, name := range []string{"stopped", "running", "left", "middle", "right"} {
		writeIcon("assets/tray-"+name+".ico", []int{16, 20, 24, 28, 32, 40, 48, 64}, func(x, y, n int) color.NRGBA {
			return sampleTray(x, y, n, i)
		})
	}
}

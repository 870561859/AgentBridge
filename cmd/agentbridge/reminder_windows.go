package main

import (
	"fmt"
	"unsafe"

	"agentbridge/internal/update"
)

func (c canvas) shadeWindow() {
	g := c.graphics()
	if g == 0 {
		return
	}
	defer gp("GdipDeleteGraphics", g)
	var brush uintptr
	if gp("GdipCreateSolidFill", 0x42102751, uintptr(unsafe.Pointer(&brush))) {
		defer gp("GdipDeleteBrush", brush)
		gp("GdipFillRectangleI", g, brush, 0, 0, dim(width), dim(heightNow()))
	}
}

func (c canvas) updateReminder() {
	r := a.updates.available
	c.shadeWindow()
	const w, h = 452, 310
	x, y := (width-w)/2, (heightNow()-h)/2
	c.round(x, y, w, h, 14, white, 0xc8d7ee)
	// Upload arrow in a square matching the application's header icon.
	c.round(x+24, y+24, 46, 46, 12, tint, tint)
	c.stroke(x+47, y+35, x+47, y+51, 2, blue)
	c.stroke(x+41, y+41, x+47, y+35, 2, blue)
	c.stroke(x+53, y+41, x+47, y+35, 2, blue)
	c.stroke(x+37, y+49, x+37, y+56, 2, blue)
	c.stroke(x+57, y+49, x+57, y+56, 2, blue)
	c.stroke(x+37, y+56, x+57, y+56, 2, blue)
	c.t(x+83, y+18, 306, 32, -20, ink, "发现新版本 "+r.Tag)
	meta := fmt.Sprintf("当前版本 %s   ·   下载大小 %.1f MB", update.Current, float64(r.Size)/(1<<20))
	c.t(x+83, y+49, 335, 24, 13, sub, meta)
	c.mid(x+w-53, y+17, 34, 34, 21, sub, "×")
	button(x+w-53, y+17, 34, 34, a.dismissUpdate)
	notes := r.Notes
	if notes[0] == "" {
		notes[0] = "可在 GitHub 发布页查看本次更新内容。"
	}
	for i, note := range notes {
		if note == "" {
			continue
		}
		c.round(x+27, y+99+29*i, 5, 5, 3, blue, blue)
		c.t(x+42, y+87+29*i, w-66, 28, 14, ink, note)
	}
	busy := a.server != nil || a.check != nil
	head, tail, action := "安装后会自动重启，固定密码和本地配置会保留。", "临时密码会在重启后更换。", "立即更新"
	if busy {
		head, tail = "服务正在运行或正在检查防火墙。", "请等待远程操作完成，停止服务或结束检查后再更新。"
	} else if !r.Signed {
		head, tail, action = "此版本缺少更新签名，无法在程序内安装。", "可前往 GitHub 查看发布详情。", "查看发布页"
	}
	c.round(x+24, y+159, w-48, 68, 8, bg, bg)
	c.t(x+37, y+168, w-74, 25, 13, sub, head)
	c.t(x+37, y+192, w-74, 25, 13, sub, tail)
	by := y + h - 56
	c.t(x+25, by, 110, 38, 14, sub, "跳过此版本")
	button(x+20, by, 90, 38, a.skipUpdate)
	c.round(x+w-222, by, 92, 38, 7, white, line)
	c.mid(x+w-222, by, 92, 38, 14, sub, "稍后再说")
	button(x+w-222, by, 92, 38, a.dismissUpdate)
	col := blue
	if busy {
		col = gray
	} else {
		button(x+w-120, by, 96, 38, a.acceptUpdate)
	}
	c.round(x+w-120, by, 96, 38, 7, col, col)
	c.mid(x+w-120, by, 96, 38, -14, white, action)
}

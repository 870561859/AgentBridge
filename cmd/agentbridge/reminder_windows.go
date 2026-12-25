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
	s := &a.updates
	title := "发现新版本 " + r.Tag
	switch {
	case s.installing:
		title = "正在安装 " + r.Tag
	case s.downloading():
		title = "正在下载 " + r.Tag
	case len(s.image) > 0:
		title = "准备安装 " + r.Tag
	case s.failure != "":
		title = "更新失败"
	}
	c.t(x+83, y+18, 306, 32, -20, ink, title)
	meta := fmt.Sprintf("当前版本 %s   ·   下载大小 %.1f MB", update.Current, float64(r.Size)/(1<<20))
	c.t(x+83, y+49, 335, 24, 13, sub, meta)
	if !s.installing {
		c.mid(x+w-53, y+17, 34, 34, 21, sub, "×")
		button(x+w-53, y+17, 34, 34, a.dismissUpdate)
	}
	by := y + h - 56
	ready := len(s.image) > 0
	head, tail, action := "安装后会自动重启，固定密码和本地配置会保留。", "临时密码会在重启后更换。", "立即更新"
	if a.server != nil {
		head, tail, action = "下载和校验期间，服务继续运行。", "校验完成后，再由你确认停服并断开远程连接。", "下载更新"
	}
	if ready || s.downloading() {
		n, speed := r.Size, 0.0
		if s.downloading() {
			n = min(s.job.received.Load(), r.Size)
			speed = s.job.speed
		}
		total := max(r.Size, 1)
		percent := n * 100 / total
		label := fmt.Sprintf("%.1f / %.1f MB     ·     %.1f MB/s", float64(n)/(1<<20), float64(total)/(1<<20), speed/(1<<20))
		switch {
		case ready:
			label = "下载完成，签名和文件校验通过"
		case n == 0:
			label = "正在连接 GitHub 并验证更新签名…"
		case n == total:
			label = "正在校验更新文件…"
		}
		c.t(x+24, y+89, w-112, 28, 14, ink, label)
		c.mid(x+w-85, y+89, 64, 28, -16, blue, fmt.Sprintf("%d%%", percent))
		c.round(x+24, y+126, w-48, 10, 5, tint, tint)
		if n > 0 {
			c.round(x+24, y+126, max(10, int(n*(w-48)/total)), 10, 5, blue, blue)
		}
		switch {
		case s.installing:
			head, tail = "正在安装更新，请勿退出程序。", "安装完成后将自动重启。"
		case !ready:
			head, tail = "下载期间可以继续使用当前版本。", "关闭弹窗可在后台下载，完成后请点顶部入口安装。"
		case a.server != nil:
			head, tail, action = "安装将停止服务并断开所有远程连接。", "请先确认远程任务已完成。重启后服务默认停止。", "停止服务并更新"
		default:
			action = "安装并重启"
		}
	} else {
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
		if s.failure != "" {
			head, tail, action = s.failure, "可重试下载，或稍后再更新。", "重新下载"
		}
		if !r.Signed {
			head, tail, action = "此版本缺少更新签名，无法在程序内安装。", "可前往 GitHub 查看发布详情。", "查看发布页"
		}
		c.t(x+25, by, 110, 38, 14, sub, "跳过此版本")
		button(x+20, by, 90, 38, a.skipUpdate)
	}
	blocked := a.check != nil && !s.downloading() && !s.installing
	if blocked {
		head, tail, action = "正在检查防火墙。", "检查结束后可继续更新。", "请稍候"
	}
	c.round(x+24, y+159, w-48, 68, 8, bg, bg)
	c.t(x+37, y+168, w-74, 25, 13, sub, head)
	c.t(x+37, y+192, w-74, 25, 13, sub, tail)
	if s.installing {
		return
	}
	later, fn := "稍后再说", a.acceptUpdate
	if s.downloading() {
		later, action, fn = "后台下载", "取消更新", a.cancelDownload
	}
	c.round(x+w-252, by, 92, 38, 7, white, line)
	c.mid(x+w-252, by, 92, 38, 14, sub, later)
	button(x+w-252, by, 92, 38, a.dismissUpdate)
	col := blue
	if blocked {
		col = gray
	} else {
		button(x+w-150, by, 126, 38, fn)
	}
	c.round(x+w-150, by, 126, 38, 7, col, col)
	c.mid(x+w-150, by, 126, 38, -14, white, action)
}

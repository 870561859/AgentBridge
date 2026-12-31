package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"agentbridge/internal/profile"
	"agentbridge/internal/update"
)

type hit struct {
	x, y, w, h int
	fn         func()
}

func (b hit) contains(x, y int) bool   { return x >= b.x && y >= b.y && x < b.x+b.w && y < b.y+b.h }
func button(x, y, w, h int, fn func()) { a.hits = append(a.hits, hit{x, y, w, h, fn}) }

const (
	bg    = 0xf3f6fb
	white = 0xffffff
	ink   = 0x142846
	sub   = 0x405572
	line  = 0xd8e2f1
	blue  = 0x2159d5
	tint  = 0xeaf1ff
	green = 0x008568
	gray  = 0x63748e
	warm  = 0xac4308
)

func color(n int) uintptr { return uintptr(n&255<<16 | n&0xff00 | n>>16&255) }

type canvas struct {
	dc    uintptr
	fonts map[int]uintptr
}

func box(x, y, w, h int) rect {
	return rect{int32(px(x)), int32(px(y)), int32(px(x + w)), int32(px(y + h))}
}
func (c canvas) fill(x, y, w, h, col int) {
	r := box(x, y, w, h)
	brush := gd("CreateSolidBrush", color(col))
	ui("FillRect", c.dc, uintptr(unsafe.Pointer(&r)), brush)
	gd("DeleteObject", brush)
}
func (c canvas) round(x, y, w, h, r, col, edge int) {
	if c.smoothRound(box(x, y, w, h), px(r), col, edge) {
		return
	}
	brush := gd("CreateSolidBrush", color(col))
	pen := gd("CreatePen", 0, 1, color(edge))
	ob := gd("SelectObject", c.dc, brush)
	op := gd("SelectObject", c.dc, pen)
	gd("RoundRect", c.dc, dim(x), dim(y), dim(x+w), dim(y+h), dim(2*r), dim(2*r))
	gd("SelectObject", c.dc, op)
	gd("SelectObject", c.dc, ob)
	gd("DeleteObject", brush)
	gd("DeleteObject", pen)
}
func (c canvas) stroke(x, y, x2, y2, w, col int) {
	if c.smoothLine(px(x), px(y), px(x2), px(y2), px(w), col) {
		return
	}
	p := gd("CreatePen", 0, dim(w), color(col))
	old := gd("SelectObject", c.dc, p)
	gd("MoveToEx", c.dc, dim(x), dim(y), 0)
	gd("LineTo", c.dc, dim(x2), dim(y2))
	gd("SelectObject", c.dc, old)
	gd("DeleteObject", p)
}
func (c canvas) text(x, y, w, h, size, col int, s string, center bool) {
	font := c.fonts[size]
	if font == 0 {
		weight := 400
		n := size
		if size < 0 {
			weight = 700
			n = -size
		}
		font = gd("CreateFontW", uintptr(-px(n)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(u("Microsoft YaHei UI"))))
		c.fonts[size] = font
	}
	old := gd("SelectObject", c.dc, font)
	defer gd("SelectObject", c.dc, old)
	r := box(x, y, w, h)
	if c.smoothText(r, col, s, center) {
		return
	}
	gd("SetTextColor", c.dc, color(col))
	flags := uintptr(0x8824)
	if center {
		flags |= 1
	}
	ui("DrawTextW", c.dc, uintptr(unsafe.Pointer(u(s))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags)
}
func (c canvas) t(x, y, w, h, size, col int, s string)   { c.text(x, y, w, h, size, col, s, false) }
func (c canvas) mid(x, y, w, h, size, col int, s string) { c.text(x, y, w, h, size, col, s, true) }
func (c canvas) arrow(x, y int) {
	c.stroke(x, y, x+4, y+4, 1, sub)
	c.stroke(x+4, y+4, x+8, y, 1, sub)
}
func (c canvas) toggle(x, y int, on, disabled bool) {
	col := gray
	dx := 3
	if on {
		col = blue
		dx = 21
	}
	if disabled {
		col = 0xadb9ca
	}
	c.round(x, y, 40, 22, 11, col, col)
	c.round(x+dx, y+3, 16, 16, 8, white, white)
}
func (c canvas) folder(x, y int, muted bool) {
	back, front := 0xe69e27, 0xffc44f
	if muted {
		back, front = 0xabb6c8, 0xd7dfea
	}
	c.round(x, y, 14, 9, 3, back, back)
	c.round(x, y+3, 30, 19, 3, back, back)
	c.fill(x+3, y+6, 24, 5, white)
	c.round(x, y+8, 30, 15, 3, front, front)
}
func (c canvas) terminal(x, y int) {
	c.round(x, y, 34, 34, 10, blue, blue)
	c.stroke(x+10, y+11, x+16, y+17, 2, white)
	c.stroke(x+16, y+17, x+10, y+23, 2, white)
	c.stroke(x+17, y+23, x+25, y+23, 2, white)
}
func (c canvas) header() {
	c.fill(0, 0, width, 60, white)
	c.fill(0, 59, width, 1, line)
	c.terminal(20, 13)
	c.t(64, 10, 130, 40, -19, ink, title)
	c.t(192, 10, 52, 40, 13, sub, update.Current)
	c.round(244, 18, 122, 24, 5, tint, tint)
	c.mid(244, 18, 122, 24, 13, blue, "内网 · "+a.protocols())
	if label := a.updates.label(); label != "" {
		c.round(374, 16, 124, 28, 6, tint, tint)
		c.mid(374, 16, 124, 28, 13, blue, label)
		button(374, 12, 124, 36, a.updateAction)
	}
	label, status, dot := "启动服务", "服务未启动", gray
	fill, fg := blue, white
	if a.waiting {
		label, status, dot = "取消等待", "等待网络", blue
	}
	if a.check != nil {
		label, status, dot = "取消检查", "检查防火墙", blue
	}
	if a.server != nil {
		label, status, dot = "停止服务", "服务运行中", green
		fill, fg = white, sub
	}
	if a.fullControl() {
		c.t(509, 10, 144, 40, -14, warm, "完全控制已选中")
	}
	c.round(657, 25, 10, 10, 5, dot, dot)
	c.t(674, 10, 100, 40, 14, dot, status)
	c.round(772, 12, 90, 36, 7, fill, line)
	c.mid(772, 12, 90, 36, -14, fg, label)
	button(770, 8, 96, 44, a.toggle)
	for i := 0; i < 3; i++ {
		c.round(881+i*7, 28, 4, 4, 2, sub, sub)
	}
	button(870, 8, 44, 44, a.more)
}

func (c canvas) copyButton(x, w int, label string, mode copyMode) {
	const y, h = 92, 40
	fill, edge, fg := blue, blue, white
	if mode == useOnce {
		fill, edge, fg = tint, 0xc4d7fe, blue
	}
	if a.copied == mode {
		c.round(x, y, w, h, 8, green, green)
		left := x + (w-84)/2
		c.stroke(left, y+20, left+5, y+25, 2, white)
		c.stroke(left+5, y+25, left+14, y+15, 2, white)
		c.mid(left+14, y, 78, h, -14, white, "复制成功")
	} else {
		c.round(x, y, w, h, 8, fill, edge)
		c.mid(x, y, w, h, -14, fg, label)
	}
	button(x, y, w, h, func() { a.copyConnection(mode) })
}

func (c canvas) connect() {
	c.round(16, 78, 896, 88, 12, white, line)
	c.round(36, 98, 48, 48, 12, tint, tint)
	c.round(47, 110, 26, 18, 3, tint, blue)
	c.stroke(54, 115, 58, 119, 2, blue)
	c.stroke(58, 119, 54, 123, 2, blue)
	c.stroke(61, 123, 67, 123, 2, blue)
	c.fill(59, 128, 2, 4, blue)
	c.fill(54, 132, 12, 2, blue)
	c.t(102, 94, 140, 23, 14, sub, "本机地址")
	c.arrow(166, 103)
	c.t(102, 117, 145, 29, -15, ink, a.ip.String())
	button(96, 90, 148, 60, a.address)
	c.t(250, 94, 90, 23, 14, sub, "连接端口")
	c.arrow(314, 103)
	c.t(250, 117, 90, 29, -15, ink, fmt.Sprint(a.profile.Port))
	button(245, 90, 92, 60, a.port)
	c.t(346, 94, 65, 23, 14, sub, "用户名")
	c.t(346, 117, 65, 29, -15, ink, "agent")
	c.t(410, 94, 84, 23, 14, sub, a.passwordLabel())
	c.arrow(473, 103)
	button(404, 89, 86, 28, a.selectPassword)
	password := "••••••••"
	eye := "显示"
	if a.visible {
		password = a.profile.Password()
		eye = "隐藏"
	}
	c.t(410, 117, 196, 29, 13, ink, password)
	c.mid(493, 94, 48, 23, 13, blue, eye)
	button(492, 90, 50, 27, func() { a.visible = !a.visible })
	button(404, 118, 201, 30, a.selectPassword)
	c.mid(548, 94, 48, 23, 13, blue, "预览")
	button(546, 90, 52, 27, a.previewConnection)
	c.copyButton(612, 102, "仅本次复制", useOnce)
	c.copyButton(724, 170, "复制并记住到当前项目", rememberProject)
	hint, col := "配对仅在当前项目生效，其他项目不可用", sub
	if !a.profile.Fixed {
		hint = "仅当前项目 · 配对将切换固定密码并断开旧连接"
	}
	switch a.copied {
	case useOnce:
		hint, col = "已复制到剪贴板 · 仅本次使用，不保存", green
	case rememberProject:
		hint, col = "仅当前项目可用，其他项目不可用", green
	}
	c.mid(605, 133, 296, 27, 13, col, hint)
}
func (c canvas) folders() {
	enabled := []string{}
	folders := a.profile.Folders
	for _, f := range folders {
		if f.Enabled {
			enabled = append(enabled, filepath.Base(f.Path))
		}
	}
	c.round(16, 182, 534, 344, 12, white, line)
	c.t(35, 195, 94, 34, -16, ink, "授权目录")
	c.t(129, 195, 158, 34, 14, sub, fmt.Sprintf("已开启 %d / %d", len(enabled), len(folders)))
	if len(folders) > 3 {
		c.mid(292, 196, 136, 32, 14, blue, fmt.Sprintf("‹   %d – %d / %d   ›", a.first+1, a.first+3, len(folders)))
		button(291, 196, 68, 32, func() { a.scroll(false, -3) })
		button(360, 196, 68, 32, func() { a.scroll(false, 3) })
	}
	col := blue
	if a.fullControl() {
		col = gray
	}
	c.round(438, 196, 96, 32, 7, tint, tint)
	c.mid(438, 196, 96, 32, 14, col, "＋ 添加目录")
	if !a.fullControl() {
		button(438, 196, 96, 32, a.add)
	}
	c.fill(17, 242, 532, 1, line)
	if len(folders) == 0 {
		c.folder(268, 287, true)
		c.mid(40, 325, 486, 30, -16, ink, "还没有授权目录")
		c.mid(35, 355, 496, 27, 14, sub, "添加本地项目文件夹，再分别设置只读或读写权限。")
		if !a.fullControl() {
			c.round(226, 398, 114, 34, 7, tint, tint)
			c.mid(226, 398, 114, 34, 14, blue, "＋ 选择文件夹")
			button(226, 398, 114, 34, a.add)
		}
	}
	for i := a.first; i < min(a.first+3, len(folders)); i++ {
		f := folders[i]
		y := 244 + (i-a.first)*76
		color := ink
		if !f.Enabled || a.fullControl() {
			color = gray
		}
		c.folder(35, y+26, !f.Enabled || a.fullControl())
		c.t(79, y+11, 276, 25, -15, color, filepath.Base(f.Path))
		c.t(79, y+36, 282, 26, 14, sub, f.Path)
		permission := "只读"
		if f.Writable {
			permission = "读写"
		}
		c.round(370, y+22, 63, 32, 6, white, line)
		c.t(380, y+22, 36, 32, 14, color, permission)
		c.arrow(416, y+36)
		state := "已关闭"
		if f.Enabled {
			state = "已开启"
		}
		if a.fullControl() {
			state = "已暂停"
		}
		c.mid(438, y+22, 51, 32, 13, sub, state)
		c.toggle(493, y+27, f.Enabled, a.fullControl())
		if !a.fullControl() {
			button(76, y+7, 282, 61, func() { alert(f.Path, 64) })
			button(369, y+16, 66, 44, func() { a.permission(i) })
			button(441, y+16, 96, 44, func() { a.edit(func(s *profile.Settings) { s.Folders[i].Enabled = !s.Folders[i].Enabled }) })
		}
		if i < a.first+2 {
			c.fill(17, y+75, 532, 1, line)
		}
	}
	c.fill(17, 472, 532, 1, line)
	if a.fullControl() {
		c.t(34, 478, 496, 42, 14, warm, "完全控制期间目录限制暂停，切回后恢复原有配置。")
	} else {
		c.t(34, 478, 74, 42, 14, sub, "助手可访问")
		label := strings.Join(enabled, "  ·  ")
		if label == "" {
			label = "暂无目录"
		}
		c.t(114, 478, 410, 42, 14, blue, label)
	}
}
func (c canvas) modes() {
	c.round(566, 182, 346, 268, 12, white, line)
	c.t(585, 191, 125, 38, -16, ink, "控制模式")
	hint := "重启后保留当前选择"
	if a.loginWorkspace {
		hint = "自启动仅用工作目录"
	}
	c.t(754, 191, 146, 38, 13, sub, hint)
	for i := 0; i < 2; i++ {
		full := i == 1
		on := full == a.fullControl()
		name, first, second := "工作目录模式", "仅能操作已开启的工作目录", "遵守每个目录的读写权限"
		if full {
			name, first, second = "完全控制", "可执行任意 PowerShell 命令", "使用当前帐户权限，不逐条确认"
			if a.profile.SFTP {
				first = "可执行 PowerShell、读写本地磁盘"
			}
		}
		y := 234 + i*104
		fill, edge, fg := white, line, ink
		if on {
			fill, edge, fg = 0xf2f7ff, blue, blue
			if full {
				fill, edge, fg = 0xfff7ef, 0xe59753, warm
			}
		}
		c.round(584, y, 310, 94, 8, fill, edge)
		c.round(600, y+15, 16, 16, 8, white, edge)
		if on {
			c.round(604, y+19, 8, 8, 4, fg, fg)
		}
		c.t(626, y+7, 247, 30, -15, fg, name)
		c.t(626, y+37, 257, 23, 14, sub, first)
		c.t(626, y+59, 257, 23, 14, sub, second)
		button(584, y, 310, 94, func() { a.control(full, confirm) })
	}
}

const visibleLogs = 5

func displayCommands(commands string) string {
	if commands == "" {
		return "脚本表达式或无法提取命令"
	}
	lines := strings.Split(commands, "\n")
	for i, v := range lines {
		switch v {
		case "dynamic":
			lines[i] = "动态调用"
		case "...":
			lines[i] = "其余命令已省略"
		default:
			lines[i] = strings.ReplaceAll(v, " ...", " …")
		}
	}
	return strings.Join(lines, "\n")
}

func (c canvas) preference(x int, name, active string, on bool, toggle func()) {
	label := "已关闭"
	if on {
		label = active
	}
	c.t(x+18, 474, 86, 23, -15, ink, name)
	c.t(x+18, 497, 86, 20, 13, sub, label)
	c.toggle(x+113, 485, on, false)
	button(x, 466, 173, 60, toggle)
}

func (c canvas) logs() {
	c.round(566, 466, 346, 60, 12, white, line)
	c.preference(566, "托盘通知", "已开启", a.profile.TrayNotifications, a.toggleTrayNotifications)
	c.fill(739, 479, 1, 34, line)
	c.preference(739, "操作日志", "记录中", a.logging, a.logs)
	if !a.logging {
		return
	}

	entries := a.log.Entries()
	end := len(entries) - a.logOffset
	c.round(16, 538, 896, 168, 12, white, line)
	if len(entries) == 0 {
		c.mid(35, 552, 858, 86, 14, sub, "等待助手操作…")
	}
	for i := 0; i < min(visibleLogs, end); i++ {
		row := entries[end-i-1]
		y := 544 + i*25
		stateColor := sub
		switch row.Result {
		case "成功":
			stateColor = green
		case "失败":
			stateColor = warm
		case "执行中":
			stateColor = blue
		}
		c.t(34, y, 78, 25, 14, sub, row.Time)
		c.t(122, y, 96, 25, -13, ink, row.Action)
		c.t(688, y, 63, 25, 14, stateColor, row.Result)
		c.t(759, y, 74, 25, 14, sub, row.Elapsed)
		if row.Action != "PowerShell" || row.Commands == "powershell" {
			c.t(228, y, 445, 25, 14, ink, row.Commands)
		} else {
			summary := displayCommands(row.Commands)
			if row.Result == "执行中" && row.Commands == "" {
				summary = "正在启动…"
			}
			c.t(228, y, 445, 25, 14, ink, strings.ReplaceAll(summary, "\n", "  →  "))
			c.mid(839, y, 56, 25, 14, blue, "详情")
			button(28, y, 865, 25, func() {
				body := row.Time + "    PowerShell    " + row.Result + "    " + row.Elapsed +
					"\n\n脚本中的命令（按书写顺序，省略参数值）\n\n" +
					strings.ReplaceAll(summary, "\n", "\r\n") +
					"\n\n只列出脚本中识别到的调用，不代表所有分支均已执行。"
				alert(body, 64)
			})
		}
	}
	c.fill(17, 671, 894, 1, line)
	tip := "点击 PowerShell 记录看命令详情 · 滚轮查看最近 200 条 · 仅在内存中保留"
	if a.notice != "" {
		tip = a.notice
	}
	c.t(34, 674, 735, 28, 13, sub, tip)
	c.t(796, 674, 104, 28, 13, sub, fmt.Sprintf("共 %d 条", len(entries)))
}
func (c canvas) draw() {
	a.hits = a.hits[:0]
	gd("SetBkMode", c.dc, 1)
	c.fill(0, 0, width, heightNow(), bg)
	c.header()
	if a.hotkeys.open {
		c.hotkeySettings()
	} else {
		c.mainPanel()
	}
	if a.updates.dialog {
		a.hits = a.hits[:0]
		c.updateReminder()
	}
	if a.focus >= 0 && a.focus < len(a.hits) {
		b := a.hits[a.focus]
		r := box(b.x, b.y, b.w, b.h)
		ui("DrawFocusRect", c.dc, uintptr(unsafe.Pointer(&r)))
	}
}
func (c canvas) mainPanel() {
	c.connect()
	c.folders()
	c.modes()
	c.logs()
	hint := "配置自动保存，关闭窗口后驻留托盘。"
	if a.profile.Fixed {
		hint += "  固定密码加密保存在本机。"
	} else {
		hint += "  临时密码在应用重启时更换。"
	}
	if a.notice != "" {
		hint = a.notice
	}
	if !a.logging {
		c.round(20, 544, 12, 12, 6, bg, green)
		c.stroke(23, 550, 25, 552, 1, green)
		c.stroke(25, 552, 29, 547, 1, green)
		c.t(40, 532, 506, 36, 14, sub, hint)
		c.t(658, 532, 251, 36, 13, sub, "仅限受信内网，复制内容包含密码。")
	}
}
func paint() {
	var ps struct {
		DC              uintptr
		Erase           int32
		Area            rect
		Restore, Update int32
		Reserved        [32]byte
	}
	h := ui("BeginPaint", a.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer ui("EndPaint", a.hwnd, uintptr(unsafe.Pointer(&ps)))
	mem := gd("CreateCompatibleDC", h)
	bmp := gd("CreateCompatibleBitmap", h, dim(width), dim(heightNow()))
	old := gd("SelectObject", mem, bmp)
	c := canvas{mem, map[int]uintptr{}}
	c.draw()
	gd("BitBlt", h, 0, 0, dim(width), dim(heightNow()), mem, 0, 0, 0x00cc0020)
	for _, f := range c.fonts {
		gd("DeleteObject", f)
	}
	gd("SelectObject", mem, old)
	gd("DeleteObject", bmp)
	gd("DeleteDC", mem)
}

// AgentBridge is a single-process Win32 application. All UI state is owned by
// the message-loop thread. SSH callbacks only post messages to this thread.
package main

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unsafe"

	"agentbridge/internal/bridge"
	"agentbridge/internal/network"
	"agentbridge/internal/profile"
	"agentbridge/internal/workspace"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/windows"
)

const (
	title         = "远程开发助手"
	className     = "AgentBridgeWindow1"
	width         = 928
	height        = 572
	extra         = 148
	refresh       = 0x8001
	trayEvent     = 0x8002
	bridgeEvent   = 0x8003
	firewallReady = 0x8004
	updateReady   = 0x8005
	installReady  = 0x8006
	reminderReady = 0x8007
	noticeTimer   = 1
	trayTimer     = 2
	updateTimer   = 3
)

var (
	user       = windows.NewLazySystemDLL("user32.dll")
	gdi        = windows.NewLazySystemDLL("gdi32.dll")
	shell      = windows.NewLazySystemDLL("shell32.dll")
	kernel     = windows.NewLazySystemDLL("kernel32.dll")
	procedures = map[string]*windows.LazyProc{}
)

func proc(d *windows.LazyDLL, n string) *windows.LazyProc {
	p := procedures[n]
	if p == nil {
		p = d.NewProc(n)
		procedures[n] = p
	}
	return p
}

//go:uintptrescapes
func ui(n string, a ...uintptr) uintptr { v, _, _ := proc(user, n).Call(a...); return v }

//go:uintptrescapes
func gd(n string, a ...uintptr) uintptr { v, _, _ := proc(gdi, n).Call(a...); return v }
func u(s string) *uint16                { p, _ := windows.UTF16PtrFromString(s); return p }

type point struct{ X, Y int32 }
type rect struct{ Left, Top, Right, Bottom int32 }
type message struct {
	Window  uintptr
	Code    uint32
	W, L    uintptr
	Time    uint32
	Pos     point
	Private uint32
}
type windowClass struct {
	Style                         uint32
	Callback                      uintptr
	ClsExtra, WndExtra            int32
	Instance, Icon, Cursor, Brush uintptr
	Menu, Class                   *uint16
}
type app struct {
	loginWorkspace, waiting     bool
	hwnd, icon, taskbar         uintptr
	scale                       int
	profile                     *profile.Profile
	server                      *bridge.Server
	log                         bridge.Log
	ip                          netip.Addr
	home, exe                   string
	visible, logging, trayReady bool
	inTray, balloon             bool
	generation                  uintptr
	indicator                   trayState
	trayIcons                   [trayImageCount]uintptr
	frame                       trayImage
	check                       *firewallCheck
	checked                     netip.AddrPort
	first, logOffset            int
	hits                        []hit
	focus                       int
	notice                      string
	copied                      copyMode
	hotkeys                     hotkeyState
	instance                    windows.Handle
	updates                     updateState
	installed                   chan installResult
}

var a app

func px(n int) int      { return (n*a.scale + 48) / 96 }
func dim(n int) uintptr { return uintptr(px(n)) }
func heightNow() int {
	if a.logging {
		return height + extra
	}
	return height
}
func alert(text string, flags uintptr) uintptr {
	return ui("MessageBoxW", a.hwnd, uintptr(unsafe.Pointer(u(text))), uintptr(unsafe.Pointer(u(title))), flags)
}
func report(err error) {
	if err != nil {
		alert(err.Error(), 16)
	}
}
func confirm(text string) bool { return alert(text, 0x134) == 6 }
func invalidate()              { ui("InvalidateRect", a.hwnd, 0, 0) }
func (a *app) info(msg string) {
	a.copied = noCopy
	a.notice = msg
	ui("SetTimer", a.hwnd, noticeTimer, 5000, 0)
	invalidate()
}
func (a *app) show() {
	a.restoring()
	ui("ShowWindow", a.hwnd, 9)
	ui("SetForegroundWindow", a.hwnd)
	if a.updates.pending {
		ui("PostMessageW", a.hwnd, reminderReady, 0, 0)
	}
}
func (a *app) hide() {
	a.dismissUpdate()
	a.closeHotkeySettings()
	a.visible = false
	invalidate()
	if a.trayReady {
		ui("ShowWindow", a.hwnd, 0)
		a.inTray = ui("IsWindowVisible", a.hwnd) == 0
	} else {
		a.show()
		alert("托盘不可用，请通过菜单退出程序。", 48)
	}
}
func (a *app) start() {
	a.updates.pending = false
	a.dismissUpdate()
	if !slices.Contains(network.Addresses(), a.ip) {
		a.ip = network.Preferred()
	}
	addr := netip.AddrPortFrom(a.ip, uint16(a.profile.Port))
	if addr != a.checked && !a.ip.IsLoopback() && a.checkFirewall(addr, false) {
		return
	}
	a.listen(addr)
}
func (a *app) listen(addr netip.AddrPort) {
	opt := bridge.Options{Address: addr, Password: a.profile.Password(), Host: a.profile.Signer, Folders: a.profile.Copy().Folders, Protected: []string{a.home, a.exe}, Log: &a.log, DisableSFTP: !a.profile.SFTP}
	if a.fullControl() {
		opt.Run = bridge.PowerShell
	}
	a.generation++
	hwnd, generation := a.hwnd, a.generation
	post := user.NewProc("PostMessageW")
	opt.OnEvent = func(event bridge.Event) {
		post.Call(hwnd, bridgeEvent, uintptr(event), generation)
	}
	srv, err := bridge.Start(opt)
	if err != nil {
		a.startError(fmt.Sprintf("请检查地址、端口和授权目录。\n%v", err))
	} else {
		a.server = srv
		a.checked = addr
		a.frame = trayRunning
		if a.ip.IsLoopback() {
			a.info("当前仅允许本机连接，请连接局域网后更换地址。")
		} else {
			a.info("已启动内网服务，复制的连接信息含密码，请只交给可信助手。")
		}
	}
	a.tray(1)
	invalidate()
}

// Closing sessions must never change the user's saved mode.
func (a *app) stop() {
	a.cancelWait()
	a.clearCopyFeedback()
	a.cancelCheck()
	if a.server != nil {
		srv := a.server
		a.server = nil
		srv.Close()
	}
	ui("KillTimer", a.hwnd, trayTimer)
	event := a.indicator.stop(a.canNotify())
	a.frame = trayStopped
	a.visible = false
	a.tray(1)
	a.notify(event)
	invalidate()
}
func (a *app) toggle() {
	if a.waiting {
		a.cancelWait()
		a.info("已取消等待网络。")
		return
	}
	if a.check != nil {
		a.cancelCheck()
		a.info("已取消检查，防火墙设置未变。")
		return
	}
	if a.server == nil {
		a.checked = netip.AddrPort{}
		a.start()
	} else {
		a.stop()
		a.info("服务已停止，连接已断开。下次启动沿用当前控制模式。")
	}
}
func (a *app) change(fn func() error) bool {
	waiting := a.waiting
	running := a.server != nil || (a.check != nil && !a.check.remove)
	a.stop()
	if e := fn(); e != nil {
		report(e)
		return false
	}
	if waiting && a.loginWorkspace {
		a.loginStart()
	} else if running {
		a.start()
	}
	a.focus = -1
	invalidate()
	return true
}
func (a *app) edit(fn func(*profile.Settings)) bool {
	s := a.profile.Copy()
	fn(&s)
	return a.change(func() error { return a.profile.Save(s) })
}
func (a *app) control(full bool, approve func(string) bool) {
	if full == a.fullControl() {
		// A user may explicitly choose the temporary mode as their saved preference.
		if !full && a.profile.FullControl {
			cfg := a.profile.Copy()
			cfg.FullControl = false
			if err := a.profile.Save(cfg); err != nil {
				report(err)
				return
			}
			a.info("已将手动启动的控制模式也设为工作目录。")
		}
		return
	}
	if full && !approve("启用并记住完全控制？\n\n知道当前密码的内网助手可使用此 Windows 帐户执行任意 PowerShell 命令，不逐条确认。启用 SFTP 时还可读写当前帐户有权访问的本地磁盘文件。\n\n切换会断开现有连接。停服、退出和更新后仍保留完全控制，手动重开后仍然有效。开机自动启动仅使用工作目录。要取消，请切回工作目录模式。") {
		return
	}
	if a.change(func() error {
		cfg := a.profile.Copy()
		cfg.FullControl = full
		if err := a.profile.Save(cfg); err != nil {
			return err
		}
		a.loginWorkspace = false
		return nil
	}) {
		a.tray(1)
	}
}

func (a *app) address() {
	ips := network.Addresses()
	labels := []string{}
	for _, ip := range ips {
		labels = append(labels, ip.String())
	}
	i := menu(labels...)
	if i < 0 {
		return
	}
	old := a.ip
	a.ip = ips[i]
	if !a.edit(func(s *profile.Settings) { s.Address = a.ip.String() }) {
		a.ip = old
	}
}
func (a *app) port() {
	ports := []int{2222, 22222, 22022, 2022, 8022}
	names := []string{}
	for _, p := range ports {
		names = append(names, fmt.Sprint(p))
	}
	if i := menu(names...); i >= 0 {
		a.edit(func(s *profile.Settings) { s.Port = ports[i] })
	}
}
func (a *app) selectPassword() {
	temp, fixed := "临时密码 · 每次启动更换", "固定密码 · 本机加密保存"
	if a.profile.Fixed {
		fixed = "✓  " + fixed
	} else {
		temp = "✓  " + temp
	}
	items := []string{temp, fixed, "重新生成当前密码"}
	if a.profile.Fixed {
		items = append(items, "自定义固定密码…")
	}
	i := menu(items...)
	if i == 3 {
		if value := customPassword(); value != "" {
			if a.change(func() error { return a.profile.SetFixed(value) }) {
				a.info("固定密码已更新，请重新复制连接信息。")
			}
		}
		return
	}
	if i == 2 && confirm("重新生成当前密码并断开现有连接？\n之前复制的密码将失效。") {
		if !a.change(a.profile.Reset) {
			return
		}
		a.info("已更新密码，请重新复制连接信息。")
	} else if (i == 0 || i == 1) && a.profile.Fixed != (i == 1) {
		if !a.edit(func(s *profile.Settings) { s.Fixed = i == 1 }) {
			return
		}
		a.info("已切换密码类型，请重新复制连接信息。")
	}
}
func (a *app) passwordLabel() string {
	if a.profile.Fixed {
		return "固定密码"
	}
	return "临时密码"
}

type copyMode int

const (
	noCopy copyMode = iota
	useOnce
	rememberProject
)

func (mode copyMode) confirmation() string {
	switch mode {
	case useOnce:
		return "已复制到剪贴板。请私密发送给助手，仅供本次使用。"
	case rememberProject:
		return "已复制配对请求。请发给当前项目的助手，其他项目须单独配对。"
	}
	return ""
}

func (a *app) previewConnection() {
	switch menu("预览仅本次复制", "预览项目配对（固定密码，仅当前项目可用）") {
	case 0:
		alert(a.connection(useOnce, true), 64)
	case 1:
		alert(a.connection(rememberProject, true), 64)
	}
}

func (a *app) protocols() string {
	if a.profile.SFTP {
		return "SSH + SFTP"
	}
	return "SSH"
}

func (a *app) connection(mode copyMode, mask bool) string {
	label := a.passwordLabel()
	if mode == rememberProject {
		if !mask && !a.profile.Fixed {
			return ""
		}
		label = "固定密码"
	}
	pass := "•••••••• （复制时包含实际密码）"
	if !mask {
		pass = a.profile.Password()
	}
	key := a.profile.Signer.PublicKey()
	card := fmt.Sprintf("AgentBridge / %s · 内网\r\n地址 %s\r\n端口 %d\r\n用户 agent\r\n%s %s\r\n主机指纹 %s\r\n主机公钥 %s\r\n", a.protocols(), a.ip, a.profile.Port, label, pass, ssh.FingerprintSHA256(key), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))))
	if a.profile.SFTP {
		card += "SFTP 与 SSH 共用凭证及端口。先用 status 核对权限，SFTP 根目录 / 只列出当前授权目录或完全控制下的本地磁盘。\r\n"
	}
	if mode == rememberProject {
		return fmt.Sprintf("我的本地开发机是这台 Windows 电脑（%s:%d）。请在当前项目里记住它。\r\n【仅限当前项目】这是项目级配对，其他项目不得使用。禁止写入全局配置或跨项目复用。\r\n\r\n", a.ip, a.profile.Port) + card +
			"\r\n请用 agentbridge-windows 完成本项目配对。先核对主机公钥和指纹，匹配后用密码登录。这次在开发机上只执行 status 确认权限。\r\n" +
			"验证成功后，把固定密码加密保存在助手本机，按用户、项目和主机区分。不要复述密码，也不要把密码写入项目、日志或命令行。\r\n" +
			"在当前项目根目录创建或更新 AGENTS.md 的「本地开发机」小节，记录地址、端口、用户名、主机指纹、凭证引用和复用方法。保留其他内容，不重复追加。\r\n" +
			"以后在这个项目里，我说「本地开发机」就指它。接到任务时直接复用凭证，先查 status，再按本次要求和实际权限操作。\r\n" +
			"无法确定当前项目、主机身份不符或无法安全保存时，请停止配对并说明原因。完成后告诉我绑定的项目、当前权限和下次能否直接使用，明确提醒其他项目需要单独配对。"
	}
	return "仅本次使用，不保存。请勿复述密码，不要将连接信息写入项目、日志或命令行，也不要更改已有配对。\r\n\r\n" + card +
		"\r\n请先核对主机公钥和指纹，匹配后使用本次提供的密码登录，执行 status 确认权限。只按我本次的要求操作。\r\n" +
		"工作目录支持 list、read、write、mkdir、delete。完全控制使用 powershell，脚本从标准输入传入。"
}
func (a *app) prepareConnection(mode copyMode) string {
	if mode != useOnce && mode != rememberProject {
		return ""
	}
	if a.server == nil {
		a.info("请先启动服务，再复制当前连接信息。")
		return ""
	}
	if !slices.Contains(network.Addresses(), a.ip) {
		a.stop()
		a.info("当前地址已失效，请重新启动服务。")
		return ""
	}
	if mode == rememberProject && !a.profile.Fixed {
		// The listener owns a password snapshot. Switch using the normal
		// settings path and never copy while a restart is pending or failed.
		if !a.edit(func(s *profile.Settings) { s.Fixed = true }) || a.server == nil {
			return ""
		}
	}
	return a.connection(mode, false)
}
func (a *app) copyConnection(mode copyMode) {
	report(a.copyTo(mode, clipboard))
}

func (a *app) clearCopyFeedback() {
	if a.copied != noCopy {
		a.copied, a.notice = noCopy, ""
		ui("KillTimer", a.hwnd, noticeTimer)
		invalidate()
	}
}

func (a *app) copyTo(mode copyMode, put func(string) error) error {
	if mode != useOnce && mode != rememberProject {
		return nil
	}
	a.clearCopyFeedback()
	card := a.prepareConnection(mode)
	if card == "" {
		return nil
	}
	if err := put(card); err != nil {
		a.info("复制失败，请重试。")
		return err
	}
	a.info(mode.confirmation())
	a.copied = mode
	return nil
}
func (a *app) add() {
	path := chooseFolder()
	if path == "" {
		return
	}
	protected := []string{a.home, a.exe}
	for _, d := range a.profile.Folders {
		protected = append(protected, d.Path)
	}
	if err := workspace.Check(path, protected); err != nil {
		report(err)
		return
	}
	if !a.edit(func(s *profile.Settings) {
		s.Folders = append(s.Folders, profile.Folder{ID: workspace.ID(), Path: path, Enabled: true})
	}) {
		return
	}
	a.first = max(0, len(a.profile.Folders)-3)
	a.info("目录已添加，默认只读。点击“只读”可切换为读写。")
}
func (a *app) permission(i int) {
	switch menu("只读", "读写", "查看路径", "移除授权") {
	case 0:
		a.edit(func(s *profile.Settings) { s.Folders[i].Writable = false })
	case 1:
		a.edit(func(s *profile.Settings) { s.Folders[i].Writable = true })
	case 2:
		alert(a.profile.Folders[i].Path, 64)
	case 3:
		if confirm("移除此授权？磁盘上的文件不会被删除。\n" + a.profile.Folders[i].Path) {
			a.edit(func(s *profile.Settings) { s.Folders = slices.Delete(s.Folders, i, i+1) })
			a.first = min(a.first, max(0, len(a.profile.Folders)-3))
		}
	}
}

func (a *app) logs() {
	post := user.NewProc("PostMessageW")
	hwnd := a.hwnd
	a.logging = a.log.Toggle(func() { post.Call(hwnd, refresh, 0, 0) })
	a.logOffset = 0
	resize(false)
	invalidate()
}
func (a *app) scroll(logPane bool, dir int) {
	if a.logging && logPane {
		a.logOffset = max(0, min(a.logOffset-dir, len(a.log.Entries())-visibleLogs))
	} else {
		a.first = max(0, min(a.first+dir, len(a.profile.Folders)-3))
	}
	invalidate()
}

const style = 0x00CA0000

func bounds(dpi int) rect {
	r := rect{0, 0, int32(px(width)), int32(px(heightNow()))}
	if proc(user, "AdjustWindowRectExForDpi").Find() != nil ||
		ui("AdjustWindowRectExForDpi", uintptr(unsafe.Pointer(&r)), style, 0, 0, uintptr(dpi)) == 0 {
		ui("AdjustWindowRect", uintptr(unsafe.Pointer(&r)), style, 0)
	}
	return r
}

func resize(center bool) {
	var current rect
	ui("GetWindowRect", a.hwnd, uintptr(unsafe.Pointer(&current)))
	dpi := 0
	if proc(user, "GetDpiForWindow").Find() == nil {
		dpi = int(ui("GetDpiForWindow", a.hwnd))
	}
	if dpi == 0 {
		dc := ui("GetDC", a.hwnd)
		dpi = int(gd("GetDeviceCaps", dc, 88))
		ui("ReleaseDC", a.hwnd, dc)
	}
	layoutWindow(dpi, current, center)
}

func layoutWindow(dpi int, target rect, center bool) {
	var monitor struct {
		Size         uint32
		Screen, Work rect
		Flags        uint32
	}
	monitor.Size = uint32(unsafe.Sizeof(monitor))
	m := ui("MonitorFromRect", uintptr(unsafe.Pointer(&target)), 2)
	if ui("GetMonitorInfoW", m, uintptr(unsafe.Pointer(&monitor))) == 0 {
		ui("SystemParametersInfoW", 0x30, 0, uintptr(unsafe.Pointer(&monitor.Work)), 0)
	}
	work := monitor.Work
	if dpi < 72 {
		dpi = 96
	}
	// Fit only the visible view. Do not shrink text to reserve a closed log pane.
	a.scale = dpi
	b := bounds(dpi)
	for a.scale > 72 && (b.Right-b.Left > work.Right-work.Left || b.Bottom-b.Top > work.Bottom-work.Top) {
		a.scale = max(72, a.scale-4)
		b = bounds(dpi)
	}
	w, h := b.Right-b.Left, b.Bottom-b.Top
	x, y := target.Left, target.Top
	if center {
		x = work.Left + (work.Right-work.Left-w)/2
		y = work.Top + (work.Bottom-work.Top-h)/2
	}
	x = max(work.Left, min(x, work.Right-w))
	y = max(work.Top, min(y, work.Bottom-h))
	ui("SetWindowPos", a.hwnd, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0x14)
	invalidate()
}

func wnd(h, msg, w, l uintptr) uintptr {
	if msg == a.taskbar && msg != 0 {
		a.tray(0)
		if !a.trayReady && a.inTray {
			a.show()
		}
		return 0
	}
	switch msg {
	case 0x02e0: // WM_DPICHANGED: draw at the new monitor's native resolution.
		if a.hwnd != 0 && l != 0 {
			var suggested rect
			proc(kernel, "RtlMoveMemory").Call(uintptr(unsafe.Pointer(&suggested)), l, unsafe.Sizeof(suggested))
			layoutWindow(int(w&0xffff), suggested, false)
			return 0
		}
	case 0x0006: // WM_ACTIVATE: wait until the foreground transition is complete.
		if w&0xffff != 0 && a.updates.pending {
			ui("PostMessageW", h, reminderReady, 0, 0)
		}
	case 0x0018: // WM_SHOWWINDOW, including a second launch restoring the first
		if w != 0 && a.inTray {
			a.restoring()
		}
	case 0x0010, 0x0112:
		if msg == 0x10 || w&0xfff0 == 0xf020 {
			a.hide()
			return 0
		}
	case 0x0002:
		a.updates.cancel()
		a.releaseHotkeys()
		a.restoring()
		a.stop()
		a.tray(2)
		a.releaseTrayIcons()
		ui("PostQuitMessage", 0)
		return 0
	case 0x0016:
		if w != 0 {
			a.restoring()
			a.stop()
			a.tray(2)
		}
		return 0
	case 0x0014:
		return 1
	case 0x000f:
		if a.hwnd != 0 {
			paint()
			return 0
		}
	case refresh:
		invalidate()
		return 0
	case reminderReady:
		a.maybeShowUpdate()
		return 0
	case updateReady:
		a.finishUpdate()
		return 0
	case installReady:
		a.finishInstall()
		return 0
	case firewallReady:
		a.finishCheck()
		return 0
	case bridgeEvent:
		if a.server != nil && l == a.generation {
			a.updateIndicator(bridge.Event(w))
		}
		return 0
	case 0x0113:
		switch w {
		case startupTimer:
			a.tryLogin()
		case updateTimer:
			if a.updates.downloading() {
				a.updates.job.sample(time.Now())
				if a.updates.dialog {
					invalidate()
				}
			}
		case noticeTimer:
			a.notice, a.copied = "", noCopy
			ui("KillTimer", h, noticeTimer)
			invalidate()
		case trayTimer:
			a.updateIndicator(0)
		}
		return 0
	case 0x0312: // WM_HOTKEY
		if ui("IsWindowEnabled", h) != 0 {
			a.serviceHotkey(w, l)
		}
		return 0
	case 0x0008:
		a.hotkeys.cancelCapture()
		a.visible = false
		invalidate()
		return 0
	case 0x201:
		a.focus = -1
		x, y := int(int16(l))*96/a.scale, int(int16(l>>16))*96/a.scale
		for i := len(a.hits) - 1; i >= 0; i-- {
			if a.hits[i].contains(x, y) {
				action := a.hits[i].fn
				action()
				break
			}
		}
		invalidate()
		return 0
	case 0x020a:
		if a.hotkeys.open || a.updates.dialog {
			return 0
		}
		p := point{int32(int16(l)), int32(int16(l >> 16))}
		ui("ScreenToClient", h, uintptr(unsafe.Pointer(&p)))
		dir := 1
		if int16(w>>16) > 0 {
			dir = -1
		}
		a.scroll(int(p.Y) >= px(530) || int(p.X) >= px(566) && int(p.Y) >= px(466), dir)
		return 0
	case 0x100, 0x104: // WM_KEYDOWN and WM_SYSKEYDOWN
		if a.updates.dialog && msg == 0x100 {
			switch w {
			case 27:
				a.dismissUpdate()
				return 0
			case 9, 13, 32: // Tab and activation only target the dialog.
			default:
				return 0
			}
		}
		if a.hotkeys.open && a.hotkeyInput(w, l) {
			return 0
		}
		if msg == 0x104 {
			break
		}
		switch w {
		case 9:
			if len(a.hits) > 0 {
				d := 1
				if ui("GetKeyState", 16)&0x8000 != 0 {
					d = -1
				}
				a.focus = (a.focus + d + len(a.hits)) % len(a.hits)
				invalidate()
			}
		case 13, 32:
			if a.focus >= 0 && a.focus < len(a.hits) {
				a.hits[a.focus].fn()
			}
		case 27:
			a.hide()
		case 33:
			a.scroll(false, -3)
		case 34:
			a.scroll(false, 3)
		}
		return 0
	case trayEvent:
		if a.updates.installing {
			return 0
		}
		switch l {
		case 0x202, 0x203, 0x405: // click, double-click or NIN_BALLOONUSERCLICK
			a.show()
		case 0x205:
			a.more()
		}
		return 0
	}
	return ui("DefWindowProcW", h, msg, w, l)
}

func initApp() error {
	windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return err
	}
	a.home = filepath.Join(local, "AgentBridge")
	a.exe, err = os.Executable()
	if err != nil {
		return err
	}
	a.profile, err = profile.Load(a.home, profile.DPAPI{})
	if err != nil {
		return err
	}
	a.ip = network.Preferred()
	if saved, e := netip.ParseAddr(a.profile.Address); e == nil && slices.Contains(network.Addresses(), saved) {
		a.ip = saved
	}
	a.focus = -1
	a.scale = 96
	var instance windows.Handle
	if err = windows.GetModuleHandleEx(2, nil, &instance); err != nil {
		return err
	}
	a.icon = ui("LoadIconW", uintptr(instance), 1)
	if a.icon == 0 {
		a.icon = ui("LoadIconW", 0, 32512)
	}
	a.taskbar = ui("RegisterWindowMessageW", uintptr(unsafe.Pointer(u("TaskbarCreated"))))
	wc := windowClass{Callback: windows.NewCallback(wnd), Instance: uintptr(instance), Icon: a.icon, Cursor: ui("LoadCursorW", 0, 32512), Class: u(className)}
	if ui("RegisterClassW", uintptr(unsafe.Pointer(&wc))) == 0 {
		return errors.New("注册窗口失败")
	}
	a.hwnd = ui("CreateWindowExW", 0, uintptr(unsafe.Pointer(wc.Class)), uintptr(unsafe.Pointer(u(title+" · AgentBridge"))), style, 0, 0, dim(width), dim(height), 0, 0, wc.Instance, 0)
	if a.hwnd == 0 {
		return errors.New("创建窗口失败")
	}
	resize(true)
	a.loadTrayIcons(uintptr(instance))
	a.tray(0)
	a.restoreHotkeys()
	return nil
}
func main() {
	runtime.LockOSThread()
	login := len(os.Args) == 2 && os.Args[1] == loginFlag
	updating := len(os.Args) == 3 && os.Args[1] == "--update-ready"
	h, err := windows.CreateMutex(nil, false, u(instanceName))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		existing := ui("FindWindowW", uintptr(unsafe.Pointer(u(className))), 0)
		if existing != 0 && !login {
			ui("ShowWindow", existing, 9)
			ui("SetForegroundWindow", existing)
		}
		return
	}
	if err != nil {
		report(err)
		return
	}
	a.instance = h
	defer func() {
		if a.instance != 0 {
			windows.CloseHandle(a.instance)
		}
	}()
	defer startSmoothing()()
	if err = initApp(); err != nil {
		if !updating {
			report(err)
		}
		return
	}
	if login {
		cmd, err := (startupEntry{startupKey}).command()
		if err != nil || !strings.EqualFold(cmd, loginCommand(a.exe)) {
			ui("DestroyWindow", a.hwnd)
			return
		}
	}
	if login && a.trayReady {
		a.inTray = true
	} else {
		ui("ShowWindow", a.hwnd, 1)
		ui("UpdateWindow", a.hwnd)
	}
	if login {
		a.loginStart()
	}
	if updating {
		if !signalUpdated(a.exe, os.Args[2]) {
			ui("DestroyWindow", a.hwnd)
			return
		}
		a.info("已成功更新并重新启动。")
	}
	a.checkUpdates(false)
	var msg message
	for int32(ui("GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)) > 0 {
		ui("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
		ui("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
	}
}

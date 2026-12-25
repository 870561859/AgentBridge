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
	noticeTimer   = 1
	trayTimer     = 2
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
	hwnd, icon, taskbar               uintptr
	scale                             int
	profile                           *profile.Profile
	server                            *bridge.Server
	log                               bridge.Log
	ip                                netip.Addr
	home, exe                         string
	full, visible, logging, trayReady bool
	inTray, balloon                   bool
	generation                        uintptr
	indicator                         trayState
	trayIcons                         [trayImageCount]uintptr
	frame                             trayImage
	check                             *firewallCheck
	checked                           netip.AddrPort
	first, logOffset                  int
	hits                              []hit
	focus                             int
	notice                            string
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
	a.notice = msg
	ui("SetTimer", a.hwnd, noticeTimer, 5000, 0)
	invalidate()
}
func (a *app) show() {
	a.restoring()
	ui("ShowWindow", a.hwnd, 9)
	ui("SetForegroundWindow", a.hwnd)
}
func (a *app) hide() {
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
	opt := bridge.Options{Address: addr, Password: a.profile.Password(), Host: a.profile.Signer, Folders: a.profile.Copy().Folders, Protected: []string{a.home, a.exe}, Log: &a.log}
	if a.full {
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
		a.full = false
		report(fmt.Errorf("启动失败，请检查地址、端口和授权目录。\n%w", err))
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
func (a *app) stop() {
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
	a.full = false
	a.tray(1)
	a.notify(event)
	invalidate()
}
func (a *app) toggle() {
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
		a.info("服务已停止，旧连接已断开，已恢复工作目录模式。")
	}
}
func (a *app) change(fn func() error) bool {
	running, full := a.server != nil || (a.check != nil && !a.check.remove), a.full
	a.stop()
	if e := fn(); e != nil {
		report(e)
		return false
	}
	a.full = full
	if running {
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
func (a *app) control(full bool) {
	if full == a.full {
		return
	}
	if full && !confirm("启用完全控制？\n\n知道当前密码的内网助手可使用此 Windows 帐户运行任意 PowerShell 命令，访问目录外的数据。命令不会逐条确认。仅在信任对方时开启。\n\n切换会断开现有连接。") {
		return
	}
	running := a.server != nil || (a.check != nil && !a.check.remove)
	a.stop()
	a.full = full
	if running {
		a.start()
	}
	a.tray(1)
	invalidate()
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
func (a *app) connection(mask bool) string {
	pass := a.profile.Password()
	if mask {
		pass = "•••••••• （复制时包含实际密码）"
	}
	return fmt.Sprintf("AgentBridge / SSH · 内网\r\n地址 %s\r\n端口 %d\r\n用户 agent\r\n%s %s\r\n主机指纹 %s\r\n主机公钥 %s\r\n先核验主机身份，使用密码认证。执行 status 获取实际权限，勿复述密码。工作目录支持 list、read、write、mkdir、delete。完全控制使用 powershell，脚本从标准输入传入。", a.ip, a.profile.Port, a.passwordLabel(), pass, ssh.FingerprintSHA256(a.profile.Signer.PublicKey()), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(a.profile.Signer.PublicKey()))))
}
func (a *app) copy() {
	if a.server == nil {
		a.info("请先启动服务，再复制当前连接信息。")
		return
	}
	if !slices.Contains(network.Addresses(), a.ip) {
		a.stop()
		a.info("当前地址已失效，请重新启动服务。")
		return
	}
	if e := clipboard(a.connection(false)); e != nil {
		report(e)
		return
	}
	a.info("已复制连接信息和密码，请仅粘贴到可信的私密会话。")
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
		case noticeTimer:
			a.notice = ""
			ui("KillTimer", h, noticeTimer)
			invalidate()
		case trayTimer:
			a.updateIndicator(0)
		}
		return 0
	case 0x0008:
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
		p := point{int32(int16(l)), int32(int16(l >> 16))}
		ui("ScreenToClient", h, uintptr(unsafe.Pointer(&p)))
		dir := 1
		if int16(w>>16) > 0 {
			dir = -1
		}
		a.scroll(int(p.Y) >= px(530) || int(p.X) >= px(566) && int(p.Y) >= px(466), dir)
		return 0
	case 0x100:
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
	ui("ShowWindow", a.hwnd, 1)
	ui("UpdateWindow", a.hwnd)
	return nil
}
func main() {
	runtime.LockOSThread()
	h, err := windows.CreateMutex(nil, false, u(`Local\AgentBridge-v1`))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		existing := ui("FindWindowW", uintptr(unsafe.Pointer(u(className))), 0)
		if existing != 0 {
			ui("ShowWindow", existing, 9)
			ui("SetForegroundWindow", existing)
		}
		return
	}
	if err != nil {
		report(err)
		return
	}
	defer windows.CloseHandle(h)
	defer startSmoothing()()
	if err = initApp(); err != nil {
		report(err)
		return
	}
	var msg message
	for int32(ui("GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)) > 0 {
		ui("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
		ui("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
	}
}

package main

import (
	"errors"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"agentbridge/internal/bridge"
	"golang.org/x/sys/windows"
)

var shellNotifyIcon = shell.NewProc("Shell_NotifyIconW")

const (
	nifMessage           = 0x01
	nifIcon              = 0x02
	nifTip               = 0x04
	nifInfo              = 0x10
	nifRealtime          = 0x40
	niifInfo             = 0x01
	niifNoSound          = 0x10
	niifRespectQuietTime = 0x80
)

type notifyData struct {
	Size                uint32
	Hwnd                uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, Mask         uint32
	Info                [256]uint16
	Version             uint32
	Title               [64]uint16
	InfoFlags           uint32
	GUID                windows.GUID
	BalloonIcon         uintptr
}

var sendTrayData = func(action uintptr, data *notifyData) bool {
	data.Size = uint32(unsafe.Sizeof(*data))
	ok, _, _ := shellNotifyIcon.Call(action, uintptr(unsafe.Pointer(data)))
	return ok != 0
}

func (a *app) loadTrayIcons(instance uintptr) {
	size := ui("GetSystemMetrics", 49) // SM_CXSMICON
	for i := range a.trayIcons {
		a.trayIcons[i] = ui("LoadImageW", instance, uintptr(2+i), 1, size, size, 0)
	}
}

func (a *app) releaseTrayIcons() {
	for i, icon := range a.trayIcons {
		if icon != 0 {
			ui("DestroyIcon", icon)
			a.trayIcons[i] = 0
		}
	}
}

func (a *app) tray(action uintptr) {
	if a.hwnd == 0 {
		return
	}
	tip := "内网服务已停止"
	if a.fullControl() {
		tip = "服务已停止 · 下次启动仍为完全控制"
	}
	if a.server != nil {
		tip = "内网 · 工作目录模式"
		if a.fullControl() {
			tip = "内网 · 完全控制已开启"
		}
	}
	if a.waiting {
		tip = "等待内网连接 · 工作目录模式"
	}
	icon := a.trayIcons[a.frame]
	if icon == 0 {
		icon = a.icon
	}
	data := notifyData{Hwnd: a.hwnd, ID: 1, Flags: nifMessage | nifIcon | nifTip, Callback: trayEvent, Icon: icon}
	text, _ := windows.UTF16FromString(title + " · " + tip)
	copy(data.Tip[:], text)
	ok := sendTrayData(action, &data)
	if action == 0 || action == 2 {
		a.trayReady = action == 0 && ok
	}
}

func (a *app) canNotify() bool {
	return a.profile.TrayNotifications && a.inTray && a.trayReady && ui("IsWindowVisible", a.hwnd) == 0
}

func (a *app) setTrayNotifications(enabled bool) error {
	// This is a UI preference. Using edit would stop the running SSH server.
	s := a.profile.Copy()
	s.TrayNotifications = enabled
	if err := a.profile.Save(s); err != nil {
		return err
	}
	// Never replay an old disconnect or merge a new login into a muted burst.
	a.indicator.disconnectAt = time.Time{}
	a.indicator.notifyOnDisconnect = false
	if !enabled {
		a.dismissBalloon()
	}
	return nil
}

func (a *app) toggleTrayNotifications() {
	if err := a.setTrayNotifications(!a.profile.TrayNotifications); err != nil {
		report(err)
		return
	}
	invalidate()
}

func (a *app) dismissBalloon() {
	if a.balloon {
		a.balloon = false
		// NIF_INFO with an empty body withdraws our previous notification.
		data := notifyData{Hwnd: a.hwnd, ID: 1, Flags: nifInfo}
		sendTrayData(1, &data)
	}
}

func (a *app) restoring() {
	a.inTray = false
	a.indicator.restored()
	a.dismissBalloon()
}

func (a *app) notify(event bridge.Event) {
	if event == 0 || !a.canNotify() {
		return
	}
	var heading, body string
	switch event {
	case bridge.Connected:
		heading, body = "助手已连接", "当前使用工作目录模式。"
		if a.fullControl() {
			body = "当前已开启完全控制。"
		}
	case bridge.Disconnected:
		heading, body = "助手已断开", "当前没有远程连接，内网服务仍在运行。"
		if a.server == nil {
			body = "内网服务已停止，远程连接已关闭。"
		}
	default:
		return
	}
	a.showBalloon(heading, body)
}
func (a *app) showBalloon(heading, body string) {
	a.dismissBalloon()
	data := notifyData{Hwnd: a.hwnd, ID: 1, Flags: nifInfo | nifRealtime,
		InfoFlags: niifInfo | niifNoSound | niifRespectQuietTime}
	t, _ := windows.UTF16FromString(heading)
	b, _ := windows.UTF16FromString(body)
	copy(data.Title[:], t)
	copy(data.Info[:], b)
	a.balloon = sendTrayData(1, &data)
}

func (a *app) updateIndicator(event bridge.Event) {
	now, canNotify := time.Now(), a.canNotify()
	var notice bridge.Event
	if event == 0 {
		notice = a.indicator.tick(now, canNotify)
	} else {
		notice = a.indicator.handle(event, now, canNotify)
	}
	frame, delay := a.indicator.image(now, a.server != nil)
	if delay > 0 {
		ms := (delay + time.Millisecond - 1) / time.Millisecond
		ui("SetTimer", a.hwnd, trayTimer, uintptr(ms), 0)
	} else {
		ui("KillTimer", a.hwnd, trayTimer)
	}
	if a.frame != frame {
		a.frame = frame
		a.tray(1)
	}
	a.notify(notice)
}

func menu(labels ...string) int {
	var pos point
	ui("GetCursorPos", uintptr(unsafe.Pointer(&pos)))
	return menuAt(pos, labels...)
}
func menuAt(pos point, labels ...string) int {
	m := ui("CreatePopupMenu")
	if m == 0 {
		return -1
	}
	defer ui("DestroyMenu", m)
	for i, text := range labels {
		flags := uintptr(0)
		if name, checked := strings.CutPrefix(text, "✓ "); checked {
			flags = 8 // MF_CHECKED
			text = name
		}
		ui("AppendMenuW", m, flags, uintptr(i+1), uintptr(unsafe.Pointer(u(text))))
	}
	ui("SetForegroundWindow", a.hwnd)
	idx := ui("TrackPopupMenu", m, 0x102, uintptr(pos.X), uintptr(pos.Y), 0, a.hwnd, 0)
	ui("PostMessageW", a.hwnd, 0, 0, 0)
	return int(idx) - 1
}
func (a *app) toggleSFTP() {
	settings := a.profile.Copy()
	settings.SFTP = !settings.SFTP
	if err := a.profile.Save(settings); err != nil {
		report(err)
		return
	}
	if a.server != nil {
		a.server.SetSFTP(settings.SFTP)
	}
	if settings.SFTP {
		a.info("已开启 SFTP，与 SSH 共用地址、端口和密码。")
	} else {
		a.info("已关闭 SFTP，现有 SFTP 连接已断开，SSH 命令不受影响。")
	}
}
func (a *app) more() {
	label := "启动服务"
	if a.server != nil {
		label = "停止服务"
	} else if a.waiting {
		label = "取消等待"
	} else if a.check != nil {
		label = "取消检查"
	}
	notificationLabel := "开启托盘通知"
	if a.profile.TrayNotifications {
		notificationLabel = "关闭托盘通知"
	}
	entry := startupEntry{startupKey}
	cmd, readErr := entry.command()
	startupLabel := "开机自动启动"
	if strings.EqualFold(cmd, loginCommand(a.exe)) {
		startupLabel = "✓ 开机自动启动"
	} else if cmd != "" {
		startupLabel = "开机自动启动（检查路径）"
	}
	toggleStartup := func() {
		if readErr != nil {
			report(readErr)
			return
		}
		if err := entry.change(a.exe, cmd, confirm); err != nil {
			report(err)
			return
		}
		now, err := entry.command()
		if err != nil {
			report(err)
			return
		}
		if now == cmd {
			return
		}
		if now == "" {
			a.info("已关闭开机自动启动，当前服务状态不变。")
		} else {
			a.info("已开启，下次登录 Windows 后自动启动工作目录服务。")
		}
	}
	items := []string{"打开主窗口", label, startupLabel, "服务快捷键…", notificationLabel}
	actions := []func(){func() { a.closeHotkeySettings(); a.show() }, a.toggle, toggleStartup, a.openHotkeySettings, a.toggleTrayNotifications}
	add := func(text string, fn func()) {
		items = append(items, text)
		actions = append(actions, fn)
	}
	if a.profile.SFTP {
		add("关闭 SFTP 文件传输", a.toggleSFTP)
	} else {
		add("开启 SFTP 文件传输", a.toggleSFTP)
	}
	if text := a.updates.label(); text != "" {
		add(text, a.updateAction)
	}
	if a.updates.label() == "" || a.updates.job == nil && len(a.updates.image) == 0 {
		add("检查更新…", func() { a.checkUpdates(true) })
	}
	if a.server == nil && !a.waiting && a.check == nil {
		add("撤销防火墙放行…", a.removeFirewallRules)
	}
	add("退出程序并停止服务", func() { ui("DestroyWindow", a.hwnd) })
	if i := menu(items...); i >= 0 && i < len(actions) && !a.updates.installing {
		a.dismissUpdate()
		actions[i]()
	}
}
func chooseFolder() string {
	var name [260]uint16
	b := struct {
		Owner, Root     uintptr
		Buffer, Title   *uint16
		Flags           uint32
		Callback, Param uintptr
		Image           int32
	}{Owner: a.hwnd, Buffer: &name[0], Title: u("选择授权工作目录"), Flags: 0x51}
	id, _, _ := shell.NewProc("SHBrowseForFolderW").Call(uintptr(unsafe.Pointer(&b)))
	if id == 0 {
		return ""
	}
	defer windows.NewLazySystemDLL("ole32.dll").NewProc("CoTaskMemFree").Call(id)
	var path [32768]uint16
	ok, _, _ := shell.NewProc("SHGetPathFromIDListEx").Call(id, uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)), 0)
	if ok == 0 {
		alert("无法解析此本地目录。", 48)
		return ""
	}
	return windows.UTF16ToString(path[:])
}

func clipboard(text string) error {
	words, e := windows.UTF16FromString(text)
	if e != nil {
		return e
	}
	if ui("OpenClipboard", a.hwnd) == 0 {
		return errors.New("剪贴板正被占用，请稍后重试")
	}
	defer ui("CloseClipboard")
	if ui("EmptyClipboard") == 0 {
		return errors.New("无法清空剪贴板")
	}
	// Ask Windows to exclude sensitive data from history and cloud sync.
	flag := ui("RegisterClipboardFormatW", uintptr(unsafe.Pointer(u("ExcludeClipboardContentFromMonitorProcessing"))))
	if flag != 0 {
		setClip(flag, []uint16{0, 0})
	}
	if !setClip(13, words) {
		return errors.New("复制失败")
	}
	return nil
}
func setClip(format uintptr, data []uint16) bool {
	n := uintptr(len(data) * 2)
	h, _, _ := proc(kernel, "GlobalAlloc").Call(2, n)
	if h == 0 {
		return false
	}
	p, _, _ := proc(kernel, "GlobalLock").Call(h)
	if p != 0 {
		proc(kernel, "RtlMoveMemory").Call(p, uintptr(unsafe.Pointer(&data[0])), n)
		runtime.KeepAlive(data)
		proc(kernel, "GlobalUnlock").Call(h)
		if ui("SetClipboardData", format, h) != 0 {
			return true
		}
	}
	proc(kernel, "GlobalFree").Call(h)
	return false
}

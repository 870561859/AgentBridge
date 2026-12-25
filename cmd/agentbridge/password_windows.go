package main

import (
	"agentbridge/internal/profile"
	"golang.org/x/sys/windows"
	"unsafe"
)

type passwordDialog struct {
	hwnd, first, second uintptr
	value               string
	done                bool
}

var dialog passwordDialog
var passwordClass bool

func passProc(h, msg, w, l uintptr) uintptr {
	switch msg {
	case 0x111:
		switch w & 65535 {
		case 1:
			read := func(edit uintptr) string {
				var b [66]uint16
				defer clear(b[:])
				ui("GetWindowTextW", edit, 66, uintptr(unsafe.Pointer(&b[0])))
				return windows.UTF16ToString(b[:])
			}
			first := read(dialog.first)
			if first != read(dialog.second) || !profile.ValidPassword(first) {
				ui("MessageBoxW", h, uintptr(unsafe.Pointer(u("请两次输入相同密码，限 20–64 个可见 ASCII 字符，不含空格。"))), uintptr(unsafe.Pointer(u(title))), 48)
				return 0
			}
			dialog.value = first
			dialog.done = true
		case 2:
			dialog.done = true
		}
		return 0
	case 0x10:
		dialog.done = true
		return 0
	}
	return ui("DefWindowProcW", h, msg, w, l)
}
func customPassword() string {
	var inst windows.Handle
	if windows.GetModuleHandleEx(2, nil, &inst) != nil {
		return ""
	}
	name := u("AgentBridgePassword")
	if !passwordClass {
		wc := windowClass{Instance: uintptr(inst), Callback: windows.NewCallback(passProc), Cursor: ui("LoadCursorW", 0, 32512), Brush: 16, Class: name}
		passwordClass = ui("RegisterClassW", uintptr(unsafe.Pointer(&wc))) != 0
		if !passwordClass {
			return ""
		}
	}
	var r rect
	ui("GetWindowRect", a.hwnd, uintptr(unsafe.Pointer(&r)))
	h := ui("CreateWindowExW", 1, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(u("设置固定密码"))), 0x80c80000, uintptr(r.Left)+dim(220), uintptr(r.Top)+dim(145), dim(480), dim(268), a.hwnd, 0, uintptr(inst), 0)
	if h == 0 {
		return ""
	}
	dialog = passwordDialog{hwnd: h}
	font := gd("CreateFontW", uintptr(-px(14)), 0, 0, 0, 400, 0, 0, 0, 134, 0, 0, 5, 0, uintptr(unsafe.Pointer(u("Microsoft YaHei UI"))))
	defer gd("DeleteObject", font)
	add := func(cls, label string, id, style uintptr, x, y, w, height int) uintptr {
		ex := uintptr(0)
		if cls == "EDIT" {
			ex = 512
		}
		handle := ui("CreateWindowExW", ex, uintptr(unsafe.Pointer(u(cls))), uintptr(unsafe.Pointer(u(label))), 0x50000000|style, dim(x), dim(y), dim(w), dim(height), h, id, uintptr(inst), 0)
		ui("SendMessageW", handle, 0x30, font, 1)
		if cls == "EDIT" {
			ui("SendMessageW", handle, 0xc5, 64, 0)
		}
		return handle
	}
	add("STATIC", "使用专用密码，20–64 位可见英文字符、数字或符号。", 0, 0, 20, 16, 440, 32)
	add("STATIC", "新密码", 0, 0, 22, 63, 98, 30)
	add("STATIC", "再次输入", 0, 0, 22, 110, 98, 30)
	dialog.first = add("EDIT", "", 3, 0x100a0, 110, 58, 332, 32)
	dialog.second = add("EDIT", "", 4, 0x100a0, 110, 105, 332, 32)
	add("BUTTON", "保存并断开旧连接", 1, 0x10001, 175, 166, 160, 34)
	add("BUTTON", "取消", 2, 0x10000, 345, 166, 96, 34)
	ui("EnableWindow", a.hwnd, 0)
	ui("ShowWindow", h, 1)
	ui("SetFocus", dialog.first)
	var msg message
	for !dialog.done {
		if int32(ui("GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)) <= 0 {
			ui("PostQuitMessage", 0)
			break
		}
		if msg.Code == 0x100 {
			if msg.W == 27 {
				break
			}
			if msg.W == 13 {
				if ui("GetFocus") == dialog.first {
					ui("SetFocus", dialog.second)
				} else {
					ui("SendMessageW", h, 0x111, 1, 0)
				}
				continue
			}
		}
		if ui("IsDialogMessageW", h, uintptr(unsafe.Pointer(&msg))) == 0 {
			ui("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
			ui("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
		}
	}
	ui("EnableWindow", a.hwnd, 1)
	ui("DestroyWindow", h)
	a.show()
	value := dialog.value
	dialog = passwordDialog{}
	return value
}

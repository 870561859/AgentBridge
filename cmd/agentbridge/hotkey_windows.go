package main

import "errors"

const noRepeat = 0x4000

type hotkeyState struct {
	active    [hotkeyCount]hotkey
	open      bool
	recording int // action + 1, or zero when idle
	message   string
	warning   bool
}

func (s *hotkeyState) cancelCapture() {
	if s.recording != 0 {
		s.recording, s.message, s.warning = 0, "", false
	}
}

// Use a distinct ID for each combination so the old registration can stay
// alive until the new one has been registered and the profile write succeeds.
func (k hotkey) id() uintptr { return 0x2000 | k.mods<<8 | k.key }

func (a *app) registerKey(k hotkey) bool {
	return k.String() != "" && ui("RegisterHotKey", a.hwnd, k.id(), k.mods|noRepeat, k.key) != 0
}

func (a *app) unregisterKey(k hotkey) {
	if k.key != 0 {
		ui("UnregisterHotKey", a.hwnd, k.id())
	}
}

func (a *app) restoreHotkeys() {
	for i, field := range hotkeyFields(&a.profile.ServiceHotkeys) {
		if *field == "" {
			continue
		}
		key := parseHotkey(*field)
		if a.registerKey(key) {
			a.hotkeys.active[i] = key
		} else {
			a.info("部分服务快捷键不可用，请在「…」中的「服务快捷键」检查。")
		}
	}
}

func (a *app) releaseHotkeys() {
	for i, key := range a.hotkeys.active {
		a.unregisterKey(key)
		a.hotkeys.active[i] = hotkey{}
	}
}

func (a *app) setHotkey(action int, key hotkey) error {
	old := a.hotkeys.active[action]
	if key != (hotkey{}) {
		if key.String() == "" {
			return errors.New("请按 Ctrl 或 Alt 加字母、数字或 F1–F11，可同时按 Shift。")
		}
		for i, field := range hotkeyFields(&a.profile.ServiceHotkeys) {
			if i != action && *field == key.String() {
				return errors.New("这个组合已用于「" + hotkeyNames[i] + "」，请换一个。")
			}
		}
		if key == old {
			return nil
		}
		if !a.registerKey(key) {
			return errors.New("该快捷键已被占用或由系统保留，请换一个。")
		}
	}
	settings := a.profile.Copy()
	*hotkeyFields(&settings.ServiceHotkeys)[action] = key.String()
	if err := a.profile.Save(settings); err != nil {
		a.unregisterKey(key)
		return errors.New("快捷键保存失败，已保留原设置。请检查配置目录的写入权限。")
	}
	a.unregisterKey(old)
	a.hotkeys.active[action] = key
	return nil
}

func (a *app) editHotkey(action int, key hotkey) {
	s := &a.hotkeys
	s.recording = 0
	if err := a.setHotkey(action, key); err != nil {
		s.message, s.warning = err.Error(), true
	} else {
		s.message, s.warning = "已保存「"+hotkeyNames[action]+"」快捷键。重启程序后仍有效。", false
		if key.key == 0 {
			s.message = "已清除「" + hotkeyNames[action] + "」快捷键。"
		}
	}
	invalidate()
}

func (a *app) openHotkeySettings() {
	a.show()
	a.visible, a.focus = false, -1
	a.hotkeys.open = true
	a.hotkeys.recording, a.hotkeys.message, a.hotkeys.warning = 0, "", false
	invalidate()
}

func (a *app) closeHotkeySettings() {
	if !a.hotkeys.open {
		return
	}
	a.hotkeys.open = false
	a.hotkeys.cancelCapture()
	a.focus = -1
	invalidate()
}

func (a *app) hotkeyInput(vk, flags uintptr) bool {
	s := &a.hotkeys
	if vk == 27 {
		if s.recording != 0 {
			s.cancelCapture()
			invalidate()
		} else {
			a.closeHotkeySettings()
		}
		return true
	}
	if s.recording == 0 {
		return false
	}
	if vk == 9 {
		s.cancelCapture()
		return false
	}
	if flags&(1<<30) != 0 || vk == 16 || vk == 17 || vk == 18 {
		return true
	}
	if vk == 8 || vk == 46 {
		a.editHotkey(s.recording-1, hotkey{})
		return true
	}
	var mods uintptr
	if ui("GetKeyState", 17)&0x8000 != 0 {
		mods |= modCtrl
	}
	if ui("GetKeyState", 18)&0x8000 != 0 {
		mods |= modAlt
	}
	if ui("GetKeyState", 16)&0x8000 != 0 {
		mods |= modShift
	}
	if mods == modAlt && vk == keyF1+3 {
		return false
	}
	a.editHotkey(s.recording-1, hotkey{mods, vk})
	return true
}

func (a *app) serviceHotkey(id, event uintptr) {
	for action, k := range a.hotkeys.active {
		if k.key == 0 || k.id() != id || k.key != event>>16 || k.mods != event&0xffff&^noRepeat {
			continue
		}
		if a.hotkeys.recording != 0 {
			// Already registered chords produce WM_HOTKEY, not WM_KEYDOWN.
			a.editHotkey(a.hotkeys.recording-1, k)
			return
		}
		if a.check != nil && a.check.remove {
			return
		}
		running := a.server != nil || a.check != nil
		if action == toggleService || (action == startService && !running) || (action == stopService && running) {
			if a.server != nil {
				a.stopListener()
				a.info("服务已停止，连接已断开。下次启动沿用当前控制模式。")
			} else {
				a.toggle() // Start service or cancel a pending firewall check.
			}
		}
		return
	}
}

func (c canvas) hotkeySettings() {
	s := &a.hotkeys
	y := 84 + (heightNow()-height)/2
	c.round(88, y, 752, 462, 14, white, line)
	c.t(120, y+21, 420, 32, -21, ink, "服务快捷键")
	c.t(120, y+56, 660, 26, 14, sub, "快捷键在托盘中也能使用。快捷键启停会保留当前控制模式，包括完全控制。")
	c.fill(120, y+97, 688, 1, line)
	desc := [hotkeyCount]string{"服务已运行时保持不变", "停止服务并断开现有连接", "按一次启动，再按一次停止"}
	for i, field := range hotkeyFields(&a.profile.ServiceHotkeys) {
		top := y + 105 + i*83
		c.t(120, top+9, 240, 27, -16, ink, hotkeyNames[i])
		c.t(120, top+37, 298, 24, 13, sub, desc[i])
		fill, edge, col, label := white, line, ink, *field
		switch {
		case s.recording == i+1:
			fill, edge, col, label = tint, blue, blue, "请按下组合键…"
		case label == "":
			col, label = blue, "点击设置"
		case s.active[i].key == 0:
			col, label = warm, label+"（不可用）"
		}
		c.round(432, top+15, 276, 42, 7, fill, edge)
		c.mid(432, top+15, 276, 42, -14, col, label)
		button(432, top+15, 276, 42, func() {
			s.recording, s.message, s.warning = i+1, "", false
			invalidate()
		})
		clearCol := gray
		if *field != "" {
			clearCol = blue
			button(732, top+15, 76, 42, func() { a.editHotkey(i, hotkey{}) })
		}
		c.mid(732, top+15, 76, 42, 14, clearCol, "清除")
		if i+1 < hotkeyCount {
			c.fill(120, top+77, 688, 1, line)
		}
	}
	c.fill(120, y+357, 688, 1, line)
	msg, col := s.message, green
	if s.warning {
		col = warm
	}
	if msg == "" {
		msg, col = "设置后自动保存。按 Esc 取消录入。", sub
	}
	c.t(120, y+374, 570, 26, 14, col, msg)
	c.t(120, y+402, 570, 26, 13, sub, "Ctrl 或 Alt + 字母、数字或 F1–F11，可加 Shift。")
	c.round(710, y+381, 98, 40, 7, blue, blue)
	c.mid(710, y+381, 98, 40, -14, white, "完成")
	button(710, y+381, 98, 40, a.closeHotkeySettings)
}

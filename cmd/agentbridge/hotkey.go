package main

import (
	"strconv"
	"strings"

	"agentbridge/internal/profile"
)

// Values match the Win32 MOD_* flags and virtual-key numbers.
const (
	modAlt   = 1
	modCtrl  = 2
	modShift = 4
	keyF1    = 0x70
)

type hotkey struct {
	mods, key uintptr
}

func (k hotkey) String() string {
	if k.mods & ^uintptr(modAlt|modCtrl|modShift) != 0 || k.mods&(modAlt|modCtrl) == 0 {
		return ""
	}
	var name string
	switch {
	case k.key >= 'A' && k.key <= 'Z', k.key >= '0' && k.key <= '9':
		name = string(rune(k.key))
	case k.key >= keyF1 && k.key < keyF1+11:
		if k.key == keyF1+3 && k.mods == modAlt {
			return "" // Preserve Alt+F4.
		}
		name = "F" + strconv.Itoa(int(k.key-keyF1+1))
	default:
		return ""
	}
	var prefix string
	if k.mods&modCtrl != 0 {
		prefix += "Ctrl+"
	}
	if k.mods&modAlt != 0 {
		prefix += "Alt+"
	}
	if k.mods&modShift != 0 {
		prefix += "Shift+"
	}
	return prefix + name
}

func parseHotkey(s string) hotkey {
	var k hotkey
	parts := strings.Split(s, "+")
	for _, part := range parts[:len(parts)-1] {
		switch part {
		case "Ctrl":
			k.mods |= modCtrl
		case "Alt":
			k.mods |= modAlt
		case "Shift":
			k.mods |= modShift
		default:
			return hotkey{}
		}
	}
	key := parts[len(parts)-1]
	if len(key) == 1 {
		k.key = uintptr(key[0])
	} else if n, err := strconv.Atoi(strings.TrimPrefix(key, "F")); err == nil && n >= 1 && n <= 11 {
		k.key = uintptr(keyF1 + n - 1)
	}
	if k.key == 0 || k.String() != s {
		return hotkey{}
	}
	return k
}

const (
	startService = iota
	stopService
	toggleService
	hotkeyCount
)

var hotkeyNames = [hotkeyCount]string{"启动服务", "停止服务", "切换服务"}

func hotkeyFields(s *profile.ServiceHotkeys) [hotkeyCount]*string {
	return [hotkeyCount]*string{&s.Start, &s.Stop, &s.Toggle}
}

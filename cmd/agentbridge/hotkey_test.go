package main

import "testing"

func TestHotkeyNames(t *testing.T) {
	for _, name := range []string{"Ctrl+Alt+S", "Ctrl+Shift+F11", "Alt+1", "Ctrl+Alt+Shift+X", "Alt+F1"} {
		if got := parseHotkey(name).String(); got != name {
			t.Errorf("shortcut %q parsed as %q", name, got)
		}
	}
	for _, name := range []string{"", "Ctrl+", "S", "Shift+X", "F1", "Alt+F4", "Ctrl+F12", "Win+R", "Ctrl+Alt+Del", "Ctrl+Ctrl+A", "Ctrl+0x61", "Ctrl+2+3"} {
		if got := parseHotkey(name); got != (hotkey{}) {
			t.Errorf("invalid shortcut %q accepted", name)
		}
	}
}

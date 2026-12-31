package main

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"unicode/utf16"

	"agentbridge/internal/network"
	"golang.org/x/sys/windows/registry"
)

const (
	startupKey   = "Software\\Microsoft\\Windows\\CurrentVersion\\Run"
	startupName  = "AgentBridge"
	loginFlag    = "--login-workspace"
	startupTimer = 4
)

// Only the current user's visible startup entry records consent.
type startupEntry struct{ key string }

func (e startupEntry) command() (string, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, e.key, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer k.Close()
	cmd, _, err := k.GetStringValue(startupName)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	return cmd, err
}

func loginCommand(exe string) string { return "\"" + exe + "\" " + loginFlag }

func (e startupEntry) change(exe, previous string, approve func(string) bool) error {
	enabled := strings.EqualFold(previous, loginCommand(exe))
	if !enabled {
		prompt := "开启开机自动启动？\n\n当前用户登录 Windows 后，程序将驻留托盘并启动内网服务。仅开放已启用的工作目录，保留各目录读写权限。完全控制需在本机另行确认。\n\n使用临时密码时，登录后需重新复制连接信息。"
		if previous != "" {
			if !strings.HasSuffix(previous, "\" "+loginFlag) || !strings.HasPrefix(previous, "\"") {
				return errors.New("同名启动项已被占用，未修改")
			}
			prompt += "\n\n将替换旧路径的 AgentBridge 启动项。"
		}
		if len(utf16.Encode([]rune(loginCommand(exe)))) >= 260 {
			return errors.New("启动路径过长，请将程序移到较短的路径")
		}
		if !approve(prompt) {
			return nil
		}
	}
	current, err := e.command()
	if err != nil {
		return err
	}
	if previous != current {
		return errors.New("启动项已变化，请重新打开菜单")
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, e.key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if enabled {
		return k.DeleteValue(startupName)
	}
	return k.SetStringValue(startupName, loginCommand(exe))
}

func (a *app) fullControl() bool { return !a.loginWorkspace && a.profile.FullControl }

func (a *app) cancelWait() {
	if a.waiting {
		a.waiting = false
		ui("KillTimer", a.hwnd, startupTimer)
		a.tray(1)
		invalidate()
	}
}

func (a *app) loginStart() {
	a.loginWorkspace = true
	a.waiting = true
	a.tray(1)
	if ui("SetTimer", a.hwnd, startupTimer, 3000, 0) == 0 {
		a.cancelWait()
		a.startError("无法等待网络，请手动启动服务。")
		return
	}
	a.tryLogin()
}

func (a *app) tryLogin() {
	if !a.waiting || a.server != nil || a.check != nil || a.updates.installing {
		return
	}
	ips := network.Addresses()
	ip, err := netip.ParseAddr(a.profile.Address)
	if err != nil {
		ip = network.Preferred()
		if ip.IsLoopback() {
			for _, candidate := range ips {
				if !candidate.IsLoopback() {
					ip = candidate
					break
				}
			}
		}
		if ip.IsLoopback() {
			return
		}
	}
	// Never switch a manually selected address to another interface at logon.
	if !slices.Contains(ips, ip) {
		return
	}
	a.cancelWait()
	a.ip = ip
	// Keep the existing Windows firewall policy; do not request elevation at login.
	a.listen(netip.AddrPortFrom(ip, uint16(a.profile.Port)))
}

func (a *app) startError(msg string) {
	if a.canNotify() {
		a.showBalloon("服务启动失败", msg)
	}
	if a.inTray {
		a.info(msg)
		return
	}
	report(errors.New(msg))
}

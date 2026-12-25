package main

import (
	"errors"
	"fmt"

	"agentbridge/internal/update"
	"golang.org/x/sys/windows"
)

func (a *app) updateNotifier() func() {
	post, hwnd := user.NewProc("PostMessageW"), a.hwnd
	return func() { post.Call(hwnd, updateReady, 0, 0) }
}

func (a *app) checkUpdates(manual bool) {
	if manual {
		a.dismissUpdate()
		a.show()
		a.focus = -1
	}
	a.updates.check(manual, update.Check, a.updateNotifier())
	invalidate()
}

func (a *app) updateAction() {
	s := &a.updates
	switch {
	case s.installing:
		return
	case s.job != nil && s.job.download:
		s.cancel()
		a.info("已取消下载，当前版本不变。")
	case s.job != nil || s.available.Tag == "":
		a.checkUpdates(true)
	default:
		a.show()
		a.offerUpdate()
	}
}

func (a *app) finishUpdate() {
	before := a.updates.label()
	show, err := a.updates.finish(a.profile.SkippedUpdate)
	if before != a.updates.label() {
		a.focus = -1
	}
	invalidate()
	if !show {
		a.maybeShowUpdate()
		return
	}
	if a.inTray || ui("IsWindowEnabled", a.hwnd) == 0 {
		return
	}
	switch {
	case errors.Is(err, update.ErrIntegrity):
		alert("更新文件的签名或内容校验失败，已取消更新。", 48)
	case err != nil:
		alert("未能从 GitHub 获取更新，请检查网络后重试。\n当前版本 "+update.Current+" 可以继续使用。", 48)
	case a.updates.available.Tag == "":
		alert("当前已是最新版本。\nAgentBridge "+update.Current, 64)
	case len(a.updates.image) > 0:
		// The user may have started a service or left the window during download.
		if a.server == nil && a.check == nil && !a.hotkeys.open && ui("GetForegroundWindow") == a.hwnd {
			a.installUpdate()
		}
	default:
		a.offerUpdate()
	}
}

func (a *app) maybeShowUpdate() {
	if !a.updates.pending {
		return
	}
	foreground := !a.inTray && ui("IsWindowVisible", a.hwnd) != 0 && ui("GetForegroundWindow") == a.hwnd
	busy := a.server != nil || a.check != nil || a.hotkeys.open || ui("IsWindowEnabled", a.hwnd) == 0
	if a.updates.takeReminder(foreground, busy) {
		a.offerUpdate()
	}
}

// The reminder is drawn by the main window. Clear the previous hit targets
// immediately so input queued before the next paint cannot click through.
func (a *app) offerUpdate() {
	s := &a.updates
	if s.available.Tag == "" || s.installing || s.job != nil {
		return
	}
	s.pending = false
	if len(s.image) > 0 {
		if a.server != nil || a.check != nil {
			alert("请先停止服务或结束防火墙检查，再安装更新。", 64)
			return
		}
		if confirm(fmt.Sprintf("AgentBridge  %s  →  %s\n\n更新包已校验。现在安装并重新启动程序吗？", update.Current, s.available.Tag)) {
			a.installUpdate()
		}
		return
	}
	a.closeHotkeySettings()
	s.dialog = true
	a.visible, a.focus, a.hits = false, -1, nil
	invalidate()
}

func (a *app) dismissUpdate() {
	if !a.updates.dialog {
		return
	}
	a.updates.dialog = false
	a.focus, a.hits = -1, nil
	invalidate()
}

func (a *app) skipUpdate() {
	if !a.updates.dialog {
		return
	}
	cfg := a.profile.Copy()
	cfg.SkippedUpdate = a.updates.available.Tag
	if err := a.profile.Save(cfg); err != nil {
		report(err)
		return
	}
	a.dismissUpdate()
	a.updates.available = update.Release{}
	a.info("已跳过 " + cfg.SkippedUpdate + "。仍可在「…」中手动检查更新。")
}

func (a *app) acceptUpdate() {
	s := &a.updates
	if !s.dialog || s.installing || s.job != nil || a.server != nil || a.check != nil {
		return
	}
	a.dismissUpdate()
	if !s.available.Signed {
		report(windows.ShellExecute(windows.Handle(a.hwnd), u("open"), u(s.available.Page()), nil, nil, 1))
		return
	}
	s.download(a.updateNotifier())
	invalidate()
}

type installResult struct {
	instance windows.Handle
	err      error
}

func (a *app) installUpdate() {
	s := &a.updates
	if s.installing || a.server != nil || a.check != nil || len(s.image) == 0 {
		return
	}
	s.installing = true
	a.releaseHotkeys()
	ui("EnableWindow", a.hwnd, 0)
	invalidate()
	exe, image, instance := a.exe, s.image, a.instance
	a.instance = 0 // The installation worker owns the mutex until finishInstall.
	hwnd, post := a.hwnd, user.NewProc("PostMessageW")
	done := make(chan installResult, 1)
	a.installed = done
	go func() {
		err := installImage(exe, image, func(path, id string) error {
			if err := windows.CloseHandle(instance); err != nil {
				return err
			}
			instance = 0
			return launchAndWait(path, id)
		})
		if err != nil && instance == 0 {
			h, lockErr := windows.CreateMutex(nil, false, u(instanceName))
			if lockErr == nil {
				instance = h
			} else if h != 0 {
				windows.CloseHandle(h)
			}
		}
		done <- installResult{instance, err}
		post.Call(hwnd, installReady, 0, 0)
	}()
}

func (a *app) finishInstall() {
	if a.installed == nil {
		return
	}
	select {
	case result := <-a.installed:
		a.instance = result.instance
		err := result.err
		a.installed = nil
		if err == nil {
			ui("DestroyWindow", a.hwnd)
			return
		}
		if result.instance == 0 {
			report(err)
			ui("DestroyWindow", a.hwnd)
			return
		}
		a.updates.installing = false
		a.updates.image = nil
		ui("EnableWindow", a.hwnd, 1)
		a.restoreHotkeys()
		invalidate()
		report(err)
	default:
	}
}

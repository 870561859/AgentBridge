package main

import (
	"context"
	"errors"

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
	case s.downloading():
		a.show()
		a.offerUpdate()
	case s.job != nil || s.available.Tag == "":
		a.checkUpdates(true)
	default:
		a.show()
		a.offerUpdate()
	}
}

func (a *app) finishUpdate() {
	downloading := a.updates.downloading()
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
	if downloading {
		ui("KillTimer", a.hwnd, updateTimer)
		a.focus, a.hits = -1, nil
		s := &a.updates
		switch {
		case errors.Is(err, update.ErrIntegrity):
			s.failure = "签名或文件校验失败，已拒绝安装。"
		case errors.Is(err, context.DeadlineExceeded):
			s.failure = "下载超时，请检查网络后重试。"
		case err != nil:
			s.failure = "无法下载更新，请检查 GitHub 连接后重试。"
		case s.dialog && !a.inTray && a.server == nil && a.check == nil && ui("IsWindowEnabled", a.hwnd) != 0 && ui("GetForegroundWindow") == a.hwnd:
			a.installUpdate()
		}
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
	default:
		a.offerUpdate()
	}
}

func (a *app) maybeShowUpdate() {
	if !a.updates.pending {
		return
	}
	foreground := !a.inTray && ui("IsWindowVisible", a.hwnd) != 0 && ui("GetForegroundWindow") == a.hwnd
	busy := a.waiting || a.server != nil || a.check != nil || a.hotkeys.open || ui("IsWindowEnabled", a.hwnd) == 0
	if a.updates.takeReminder(foreground, busy) {
		a.offerUpdate()
	}
}

// The reminder is drawn by the main window. Clear the previous hit targets
// immediately so input queued before the next paint cannot click through.
func (a *app) offerUpdate() {
	s := &a.updates
	if s.available.Tag == "" || s.installing || (s.job != nil && !s.downloading()) {
		return
	}
	s.pending = false
	a.closeHotkeySettings()
	s.dialog = true
	a.visible, a.focus, a.hits = false, -1, nil
	invalidate()
}

func (a *app) dismissUpdate() {
	if !a.updates.dialog || a.updates.installing {
		return
	}
	a.updates.dialog = false
	a.focus, a.hits = -1, nil
	invalidate()
}

func (a *app) skipUpdate() {
	if !a.updates.dialog || a.updates.job != nil || a.updates.installing || len(a.updates.image) > 0 {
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

func (a *app) cancelDownload() {
	if !a.updates.downloading() {
		return
	}
	a.updates.cancel()
	ui("KillTimer", a.hwnd, updateTimer)
	a.dismissUpdate()
	a.info("已取消下载，当前版本不变。")
}

func (a *app) acceptUpdate() {
	s := &a.updates
	if !s.dialog || s.installing || s.job != nil || a.check != nil {
		return
	}
	if !s.available.Signed {
		a.dismissUpdate()
		report(windows.ShellExecute(windows.Handle(a.hwnd), u("open"), u(s.available.Page()), nil, nil, 1))
		return
	}
	if len(s.image) > 0 {
		// The ready dialog explicitly warns before disconnecting any sessions.
		if a.server != nil {
			if !confirm("停止服务并更新？\n\n更新包已校验。继续将断开所有远程连接并重启程序。重启后服务默认停止。") {
				return
			}
			a.stop()
		}
		a.installUpdate()
		return
	}
	a.beginDownload(s.available.DownloadProgress)
}

func (a *app) beginDownload(get func(context.Context, func(int64)) ([]byte, error)) {
	a.focus, a.hits = -1, nil
	a.updates.download(a.updateNotifier(), get)
	ui("SetTimer", a.hwnd, updateTimer, 200, 0)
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
	a.cancelWait()
	s.installing = true
	a.focus, a.hits = -1, nil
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
		a.updates.failure = "安装失败，请查看错误提示后重试。"
		ui("EnableWindow", a.hwnd, 1)
		a.restoreHotkeys()
		invalidate()
		report(err)
	default:
	}
}

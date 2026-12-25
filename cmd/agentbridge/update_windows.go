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
	show, err := a.updates.finish()
	if before != a.updates.label() {
		a.focus = -1
	}
	invalidate()
	if !show || a.inTray || ui("IsWindowEnabled", a.hwnd) == 0 {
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

func (a *app) offerUpdate() {
	s := &a.updates
	r := s.available
	version := fmt.Sprintf("AgentBridge  %s  →  %s\n\n", update.Current, r.Tag)
	if !r.Signed {
		if confirm(version + "此版本缺少更新签名，无法在程序内安装。\n是否打开 GitHub 发布页查看详情？") {
			report(windows.ShellExecute(windows.Handle(a.hwnd), u("open"), u(r.Page()), nil, nil, 1))
		}
		return
	}
	if a.server != nil || a.check != nil {
		alert(version+"为避免中断连接，请先停止服务或结束防火墙检查，再点击顶部更新提示。", 64)
		return
	}
	if len(s.image) > 0 {
		if confirm(version + "更新包已校验。现在安装并重新启动程序吗？") {
			a.installUpdate()
		}
		return
	}
	prompt := fmt.Sprintf("从 GitHub 下载 %.1f MB，校验通过后安装并重启。\n固定密码和本地设置会保留，临时密码会更换。\n\n现在更新吗？", float64(r.Size)/(1<<20))
	if confirm(version + prompt) {
		s.download(a.updateNotifier())
		invalidate()
	}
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

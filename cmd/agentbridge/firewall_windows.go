package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"agentbridge/internal/firewall"
	"agentbridge/internal/network"
	"golang.org/x/sys/windows"
)

type firewallCheck struct {
	addr   netip.AddrPort
	rule   firewall.Rule
	remove bool
	cancel context.CancelFunc
	result chan firewall.Result
}

// Querying the selected adapter can take a few seconds. Keep the UI responsive
// and return only data to the window thread. A cancelled query cannot start SSH.
func (a *app) checkFirewall(addr netip.AddrPort, remove bool) bool {
	rule, ok := firewall.New(a.exe, addr)
	if !ok {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan firewall.Result, 1)
	a.check = &firewallCheck{addr, rule, remove, cancel, result}
	post, hwnd := user.NewProc("PostMessageW"), a.hwnd
	go func() {
		state := rule.Check(ctx)
		if ctx.Err() == nil {
			result <- state
			post.Call(hwnd, firewallReady, 0, 0)
		}
	}()
	invalidate()
	return true
}

func (a *app) cancelCheck() {
	if a.check != nil {
		a.check.cancel()
		a.check = nil
		invalidate()
	}
}

func (a *app) removeFirewallRules() {
	a.show()
	if a.check != nil || a.server != nil {
		return
	}
	if !a.checkFirewall(netip.AddrPort{}, true) {
		alert("此程序路径不支持自动管理防火墙规则。", 48)
	}
}

func (a *app) finishCheck() {
	job := a.check
	if job == nil {
		return
	}
	var result firewall.Result
	select {
	case result = <-job.result:
	default:
		return // a previous query completed after cancellation
	}
	a.cancelCheck()
	if job.remove {
		switch {
		case result.Status == firewall.Unknown:
			alert("未能查询防火墙，未作更改。", 48)
		case !result.HasRules:
			a.info("当前程序没有需要撤销的专用规则。")
		case confirm("撤销此程序创建的全部内网放行规则？\n\n" + a.exe + "\n\n其他程序和防火墙设置保持不变。"):
			if a.applyRule(job, result) {
				a.info("已撤销当前程序的内网放行规则。")
			}
		}
		return
	}
	if !slices.Contains(network.Addresses(), job.addr.Addr()) {
		a.info("本机地址已变化，请重新启动服务。")
		return
	}
	var message string
	switch result.Status {
	case firewall.Domain, firewall.Private:
		profile := "专用网络"
		if result.Status == firewall.Domain {
			profile = "域网络"
		}
		if a.inTray {
			a.show()
		}
		prompt := fmt.Sprintf("Windows 防火墙已开启。是否只放行远程开发助手？\n\n%s · 仅本地子网 · TCP %s\n%s\n\n选择“是”将申请管理员授权，规则会保留。停止服务后可从“…”撤销。\n选择“否”保留现有设置并启动服务。选择“取消”不启动。", profile, job.addr, a.exe)
		switch alert(prompt, 0x123) { // Yes / No / Cancel, default No
		case 6:
			if !a.applyRule(job, result) {
				return
			}
			message = "已添加本程序的内网放行规则，防火墙保持开启。"
		case 7:
			message = "按现有防火墙设置启动，内网连接可能受限。"
		default:
			a.info("已取消启动，防火墙设置未变。")
			return
		}
	case firewall.Restricted:
		message = "网络策略限制放行，未修改规则，内网连接可能受限。"
	case firewall.Public:
		message = "公用网络不自动放行，内网连接可能受限。"
	case firewall.Unknown:
		message = "未能检测防火墙，已按现有设置启动。"
	case firewall.Off:
		message = "已启动内网服务，当前网络的 Windows 防火墙未开启。"
	}
	a.listen(job.addr)
	if a.server != nil && message != "" {
		a.info(message)
	}
}

func (a *app) applyRule(job *firewallCheck, result firewall.Result) bool {
	if err := job.rule.Apply(a.hwnd, result, job.remove); err != nil {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			a.info("已取消管理员授权，防火墙设置未变。")
		} else {
			report(err)
		}
		return false
	}
	return true
}

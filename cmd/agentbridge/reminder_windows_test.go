package main

import (
	"context"
	"runtime"
	"testing"
	"unsafe"

	"agentbridge/internal/bridge"
	"agentbridge/internal/profile"
	"agentbridge/internal/update"
)

// Exercise the actual window actions without taking focus, contacting GitHub,
// or using the user's settings. A temporary profile uses the real DPAPI path.
func TestReminderActions(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h := ui("CreateWindowExW", 0, uintptr(unsafe.Pointer(u("STATIC"))), 0, 0, 0, 0, 1, 1, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal("hidden window unavailable")
	}
	defer ui("DestroyWindow", h)
	defer func() { a = app{} }()
	dir := t.TempDir()
	load := func() *profile.Profile {
		t.Helper()
		p, err := profile.Load(dir, profile.DPAPI{})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	a = app{hwnd: h, scale: 96, profile: load(), inTray: true}
	r := update.Release{Tag: "v1.1.2", Signed: true, Size: 8 << 20}
	finish := func(manual bool) {
		t.Helper()
		done := make(chan updateResult, 1)
		done <- updateResult{release: r}
		a.updates = updateState{manual: manual, job: &updateJob{done: done, cancel: func() {}}}
		a.finishUpdate()
	}
	finish(false)
	if a.updates.dialog || !a.updates.pending {
		t.Fatal("tray must defer without stealing focus")
	}
	a.inTray = false
	a.visible = true
	button(0, 0, width, height, func() { t.Fatal("stale target activated") })
	a.offerUpdate()
	if !a.updates.dialog || a.updates.pending || a.visible || len(a.hits) != 0 {
		t.Fatal("unsafe dialog state")
	}
	wnd(h, 0x201, 0, 100<<16|100)
	wnd(h, 0x100, 27, 0)
	if a.inTray || a.updates.dialog || a.updates.label() == "" || load().SkippedUpdate != "" {
		t.Fatal("Esc should mean later")
	}
	a.offerUpdate()
	a.skipUpdate()
	if a.updates.dialog || a.updates.label() != "" || load().SkippedUpdate != r.Tag {
		t.Fatal("skip not persisted")
	}
	a.profile = load()
	finish(false)
	if a.updates.dialog || a.updates.pending || a.updates.label() != "" {
		t.Fatal("skip was lost at restart")
	}
	finish(true)
	if !a.updates.dialog || a.updates.available.Tag != r.Tag {
		t.Fatal("manual check must show skipped version")
	}
	a.server = &bridge.Server{}
	srv := a.server
	a.beginDownload(func(ctx context.Context, report func(int64)) ([]byte, error) {
		report(123)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	if !a.updates.downloading() || !a.updates.dialog || a.server != srv {
		t.Fatal("download interrupted service")
	}
	a.dismissUpdate()
	a.offerUpdate()
	if !a.updates.dialog || !a.updates.downloading() {
		t.Fatal("background progress lost")
	}
	a.cancelDownload()
	if a.updates.job != nil || a.server != srv || a.updates.dialog {
		t.Fatal("cancel interrupted service")
	}
	a.dismissUpdate()
	for _, failure := range []error{update.ErrIntegrity, context.DeadlineExceeded, nil} {
		done := make(chan updateResult, 1)
		result := updateResult{release: r, err: failure}
		if failure == nil {
			result.image = []byte("verified")
		}
		done <- result
		a.updates = updateState{dialog: true, available: r, job: &updateJob{download: true, done: done, cancel: func() {}}}
		a.finishUpdate()
		if a.server != srv || a.updates.installing || a.updates.downloading() || !a.updates.dialog {
			t.Fatal("service interrupted before confirmation")
		}
		if (a.updates.failure != "") != (failure != nil) || (len(a.updates.image) > 0) != (failure == nil) {
			t.Fatal("incorrect download result")
		}
	}
	a.dismissUpdate()
	r.Tag = "v1.1.3"
	finish(false)
	if a.updates.pending || a.updates.dialog || a.updates.label() == "" {
		t.Fatal("running service should show only the header")
	}
	a.server = nil
	a.check = &firewallCheck{}
	finish(false)
	if a.updates.pending || a.updates.dialog || a.updates.label() == "" {
		t.Fatal("interrupted firewall check")
	}
	a.check = nil
	a.offerUpdate()
	a.trayReady = true
	a.hide()
	if !a.inTray || a.updates.dialog || a.updates.pending || a.updates.label() == "" {
		t.Fatal("hiding an open reminder should count as later")
	}
}

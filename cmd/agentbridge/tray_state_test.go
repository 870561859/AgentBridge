package main

import (
	"testing"
	"time"

	"agentbridge/internal/bridge"
)

func TestOnlyNotifyWhileInTray(t *testing.T) {
	now := time.Unix(100, 0)
	for _, tc := range []struct {
		name                                      string
		startHidden, endHidden, restored, whenDue bool
		wantStart, wantEnd                        bridge.Event
	}{
		{"window open", false, false, false, false, 0, 0},
		{"minimized", true, true, false, true, bridge.Connected, bridge.Disconnected},
		{"hide after disconnect", false, false, false, true, 0, 0},
		{"hide during session", false, true, false, true, 0, bridge.Disconnected},
		{"restore during session", true, false, false, false, bridge.Connected, 0},
		{"restore after disconnect", true, true, false, false, bridge.Connected, 0},
		{"restore then hide", true, true, true, true, bridge.Connected, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s trayState
			if got := s.handle(bridge.Connected, now, tc.startHidden); got != tc.wantStart {
				t.Fatalf("login notification %v", got)
			}
			if got := s.handle(bridge.Disconnected, now, tc.endHidden); got != 0 {
				t.Fatal("premature notification")
			}
			if tc.restored {
				s.restored()
			}
			if got := s.tick(now.Add(disconnectDelay), tc.whenDue); got != tc.wantEnd {
				t.Fatalf("disconnect notification %v", got)
			}
			if s.tick(now.Add(2*disconnectDelay), true) != 0 {
				t.Fatal("disconnect repeated")
			}
		})
	}
}

func TestParallelAndShortConnections(t *testing.T) {
	var s trayState
	now := time.Unix(100, 0)
	for i, event := range []bridge.Event{bridge.Connected, bridge.Connected, bridge.Activity, bridge.Disconnected} {
		got := s.handle(event, now, true)
		if (i == 0 && got != bridge.Connected) || (i > 0 && got != 0) {
			t.Fatalf("event %d: unexpected alert %v", i, got)
		}
	}
	now = now.Add(time.Minute)
	if s.tick(now, true) != 0 || s.sessions != 1 {
		t.Fatal("another session is still active")
	}
	s.handle(bridge.Disconnected, now, true)
	pending := now.Add(disconnectDelay)
	if s.tick(pending.Add(-time.Millisecond), true) != 0 {
		t.Fatal("disconnect too soon")
	}
	if s.handle(bridge.Connected, pending.Add(-time.Millisecond), true) != 0 {
		t.Fatal("duplicate login in a burst")
	}
	if s.tick(pending, true) != 0 {
		t.Fatal("stale timer")
	}
	s.handle(bridge.Disconnected, pending, true)
	if s.tick(pending.Add(disconnectDelay), true) != bridge.Disconnected {
		t.Fatal("missing disconnect")
	}
	if s.handle(bridge.Connected, pending.Add(2*disconnectDelay), true) != bridge.Connected {
		t.Fatal("missed next burst")
	}
}

func TestTrayFramesAndStop(t *testing.T) {
	var s trayState
	now := time.Unix(100, 0)
	if image, delay := s.image(now, false); image != trayStopped || delay != 0 {
		t.Fatal("idle stopped")
	}
	s.handle(bridge.Connected, now, true)
	if image, delay := s.image(now, true); image != trayRunning || delay != 0 {
		t.Fatal("idle running")
	}
	s.handle(bridge.Activity, now, true)
	for i, want := range []trayImage{trayLeft, trayMiddle, trayRight, trayMiddle, trayLeft} {
		if got, delay := s.image(now.Add(time.Duration(i)*frameTime), true); got != want || delay != frameTime {
			t.Fatalf("frame %d: %v / %v", i, got, delay)
		}
	}
	repeat := now.Add(pulseDuration - frameTime)
	s.handle(bridge.Activity, repeat, true)
	if image, _ := s.image(now.Add(pulseDuration), true); image == trayRunning {
		t.Fatal("lost repeated action")
	}
	if image, delay := s.image(repeat.Add(pulseDuration), true); image != trayRunning || delay != 0 {
		t.Fatal("animation did not stop")
	}
	s.handle(bridge.Activity, repeat.Add(2*pulseDuration), true)
	if s.stop(true) != bridge.Disconnected || s != (trayState{}) || s.stop(true) != 0 {
		t.Fatal("stop should clear all activity and notify once")
	}
	s.handle(bridge.Connected, now, true)
	s.handle(bridge.Disconnected, now, true)
	if s.stop(false) != 0 || s.tick(now.Add(disconnectDelay), true) != 0 {
		t.Fatal("window visible or stale timer after restart")
	}
}

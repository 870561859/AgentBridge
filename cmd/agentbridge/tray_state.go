package main

import (
	"time"

	"agentbridge/internal/bridge"
)

type trayImage int

// This order matches icon groups 2 through 6 in assets/app.rc.
const (
	trayStopped trayImage = iota
	trayRunning
	trayLeft
	trayMiddle
	trayRight
	trayImageCount
)

const (
	disconnectDelay = 4 * time.Second
	frameTime       = 180 * time.Millisecond
	pulseDuration   = 8 * frameTime
)

// Only the window thread owns this state. Each command opens a new SSH
// connection, so a burst of requests should produce just one pair of alerts.
type trayState struct {
	sessions             int
	disconnectAt         time.Time
	notifyOnDisconnect   bool
	pulseStart, pulseEnd time.Time
}

func (s *trayState) handle(event bridge.Event, now time.Time, hidden bool) bridge.Event {
	switch event {
	case bridge.Connected:
		first := s.sessions == 0 && s.disconnectAt.IsZero()
		s.sessions++
		s.disconnectAt = time.Time{}
		s.notifyOnDisconnect = false
		if first && hidden {
			return bridge.Connected
		}
	case bridge.Activity:
		if s.sessions > 0 {
			if !now.Before(s.pulseEnd) {
				s.pulseStart = now
			}
			s.pulseEnd = now.Add(pulseDuration)
		}
	case bridge.Disconnected:
		if s.sessions > 0 {
			s.sessions--
			if s.sessions == 0 {
				s.disconnectAt = now.Add(disconnectDelay)
				s.notifyOnDisconnect = hidden
			}
		}
	}
	return 0
}

// Restoring the main window also cancels any delayed notification. Hiding it
// again must never replay a disconnect that occurred while it was visible.
func (s *trayState) restored() {
	s.notifyOnDisconnect = false
}

func (s *trayState) tick(now time.Time, hidden bool) bridge.Event {
	if !s.disconnectAt.IsZero() && !now.Before(s.disconnectAt) {
		s.disconnectAt = time.Time{}
		notify := s.notifyOnDisconnect && hidden
		s.notifyOnDisconnect = false
		if notify {
			return bridge.Disconnected
		}
	}
	return 0
}

func (s *trayState) stop(hidden bool) bridge.Event {
	notify := hidden && (s.sessions > 0 || s.notifyOnDisconnect)
	*s = trayState{}
	if notify {
		return bridge.Disconnected
	}
	return 0
}

// The second result is the time to the next change. Zero means no timer.
func (s *trayState) image(now time.Time, running bool) (trayImage, time.Duration) {
	if !running {
		return trayStopped, 0
	}
	if now.Before(s.pulseEnd) {
		elapsed := now.Sub(s.pulseStart)
		frames := [...]trayImage{trayLeft, trayMiddle, trayRight, trayMiddle}
		frame := frames[int(elapsed/frameTime)%len(frames)]
		return frame, min(frameTime-elapsed%frameTime, s.pulseEnd.Sub(now))
	}
	if !s.disconnectAt.IsZero() {
		return trayRunning, max(time.Millisecond, s.disconnectAt.Sub(now))
	}
	return trayRunning, 0
}

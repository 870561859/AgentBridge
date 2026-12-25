package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentbridge/internal/update"
)

func TestStartupUpdate(t *testing.T) {
	for _, test := range []struct {
		name   string
		result update.Release
		err    error
		manual bool
	}{
		{"offline", update.Release{}, errors.New("network unavailable"), false},
		{"timeout", update.Release{}, context.DeadlineExceeded, false},
		{"current", update.Release{}, nil, false},
		{"new", update.Release{Tag: "v1.2.0"}, nil, false},
		{"manual offline", update.Release{}, errors.New("offline"), true},
		{"manual current", update.Release{}, nil, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := new(updateState)
			wait := make(chan struct{})
			done := make(chan struct{}, 2)
			notify := func() { done <- struct{}{} }
			query := func(ctx context.Context) (update.Release, error) {
				select {
				case <-wait:
					return test.result, test.err
				case <-ctx.Done():
					return update.Release{}, ctx.Err()
				case <-time.After(time.Second):
					t.Error("startup blocked the UI thread")
					return update.Release{}, nil
				}
			}
			s.check(false, query, notify)
			job := s.job
			if job == nil || s.label() != "" {
				t.Fatal("startup not silent")
			}
			s.check(test.manual, query, notify)
			if s.job != job {
				t.Fatal("duplicated in-flight check")
			}
			close(wait)
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("no result")
			}
			show, err := s.finish("")
			if show != test.manual || !errors.Is(err, test.err) || s.available != test.result || s.pending != (!test.manual && test.result.Tag != "") || (s.label() != "") != (test.result.Tag != "") {
				t.Fatalf("feedback %v %v %q", show, err, s.label())
			}
			s.check(false, query, notify)
			if s.job != nil {
				t.Fatal("repeated automatic check")
			}
			s.check(true, query, notify)
			if s.job == nil || !s.manual {
				t.Fatal("manual retry did not start")
			}
			s.cancel()
		})
	}
}

func TestCancelUpdate(t *testing.T) {
	var s updateState
	stopped := make(chan struct{})
	s.check(false, func(ctx context.Context) (update.Release, error) {
		<-ctx.Done()
		close(stopped)
		return update.Release{}, ctx.Err()
	}, func() { t.Error("notification after cancellation") })
	s.cancel()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("worker not cancelled")
	}
	if show, _ := s.finish(""); show || s.label() != "" {
		t.Fatal("stale feedback")
	}
}

func TestStartupReminder(t *testing.T) {
	check := func(tag, skipped string, manual bool) updateState {
		t.Helper()
		var s updateState
		done := make(chan struct{})
		s.check(manual, func(context.Context) (update.Release, error) {
			return update.Release{Tag: tag, Signed: true}, nil
		}, func() { close(done) })
		<-done
		show, err := s.finish(skipped)
		if err != nil || show != manual {
			t.Fatal(show, err)
		}
		return s
	}
	const current = "v1.1.2"
	s := check(current, "", false)
	if s.takeReminder(false, false) || !s.pending {
		t.Fatal("background window consumed the reminder")
	}
	if !s.takeReminder(true, false) || s.takeReminder(true, false) || s.label() == "" {
		t.Fatal("expected one offer and a persistent header action")
	}
	for _, foreground := range []bool{true, false} {
		s := check(current, "", false)
		if s.takeReminder(foreground, true) || s.takeReminder(true, false) || s.label() == "" {
			t.Fatal("service activity should keep just the header action")
		}
	}
	s = check(current, current, false)
	if s.takeReminder(true, false) || s.label() != "" {
		t.Fatal("skipped version offered automatically")
	}
	s = check(current, current, true)
	if s.available.Tag != current || s.pending {
		t.Fatal("manual check must be able to show skipped version exactly once")
	}
	s = check("v1.2.0", current, false)
	if !s.takeReminder(true, false) {
		t.Fatal("next release suppressed by skip")
	}
	s = check(current, "", false)
	if !s.takeReminder(true, false) {
		t.Fatal("later must not survive restart")
	}
}

func TestManualCheckJoinsSkippedStartup(t *testing.T) {
	var s updateState
	done := make(chan struct{})
	const tag = "v1.2.0"
	s.check(false, func(context.Context) (update.Release, error) { return update.Release{Tag: tag}, nil }, func() { close(done) })
	<-done
	s.check(true, nil, nil)
	if show, err := s.finish(tag); !show || err != nil || s.available.Tag != tag || s.pending {
		t.Fatal("manual check lost to startup skip")
	}
}

func TestDownloadProgressRetry(t *testing.T) {
	s := updateState{available: update.Release{Tag: "v9.0.0", Size: 1024, Signed: true}}
	done := make(chan struct{}, 1)
	notify := func() { done <- struct{}{} }
	s.download(notify, func(_ context.Context, report func(int64)) ([]byte, error) {
		report(1024)
		return nil, update.ErrIntegrity
	})
	<-done
	j := s.job
	j.sample(j.lastTick.Add(time.Second))
	if j.speed != 1024 {
		t.Fatal(j.speed)
	}
	j.sample(j.lastTick.Add(time.Second))
	if j.speed != 0 {
		t.Fatal("speed remained nonzero during stall")
	}
	if show, err := s.finish(""); !show || !errors.Is(err, update.ErrIntegrity) || len(s.image) > 0 || s.available.Tag == "" {
		t.Fatal("byte count must not authorize installation")
	}
	s.download(notify, func(_ context.Context, report func(int64)) ([]byte, error) {
		report(256)
		return nil, context.Canceled
	})
	<-done
	j.received.Store(512)
	if s.job.received.Load() != 256 {
		t.Fatal("stale progress from previous job")
	}
	s.cancel()
	if show, _ := s.finish(""); show || s.job != nil || len(s.image) > 0 {
		t.Fatal("cancelled download delivered result")
	}
}

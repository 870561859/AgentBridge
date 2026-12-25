package main

import (
	"context"
	"sync/atomic"
	"time"

	"agentbridge/internal/update"
)

// Only the window thread changes the state. Workers own their result until
// they post the completion message, even if the user hides or closes the UI.
type updateState struct {
	started, manual bool
	pending, dialog bool
	available       update.Release
	image           []byte
	job             *updateJob
	installing      bool
	failure         string
}

type updateJob struct {
	cancel    context.CancelFunc
	download  bool
	done      chan updateResult
	received  atomic.Int64
	lastBytes int64
	lastTick  time.Time
	speed     float64
}

type updateResult struct {
	release update.Release
	image   []byte
	err     error
}

func (s *updateState) check(manual bool, query func(context.Context) (update.Release, error), notify func()) {
	if s.installing || len(s.image) > 0 || !manual && s.started {
		return
	}
	s.started = true
	if s.job != nil {
		// A manual check can join the single automatic startup request.
		if manual && !s.job.download {
			s.manual = true
		}
		return
	}
	s.pending = false
	s.manual = manual
	s.failure = ""
	s.run(false, func(ctx context.Context, _ *updateJob) updateResult {
		r, err := query(ctx)
		return updateResult{release: r, err: err}
	}, notify)
}

func (s *updateState) download(notify func(), get func(context.Context, func(int64)) ([]byte, error)) {
	if s.job != nil || s.installing || len(s.image) > 0 {
		return
	}
	s.failure = ""
	r := s.available
	s.run(true, func(ctx context.Context, j *updateJob) updateResult {
		image, err := get(ctx, j.received.Store)
		return updateResult{release: r, image: image, err: err}
	}, notify)
}

func (s *updateState) run(download bool, work func(context.Context, *updateJob) updateResult, notify func()) {
	ctx, cancel := context.WithCancel(context.Background())
	job := &updateJob{cancel: cancel, download: download, done: make(chan updateResult, 1), lastTick: time.Now()}
	s.job = job
	go func() {
		result := work(ctx, job)
		if ctx.Err() == nil {
			job.done <- result
			notify()
		}
	}()
}

func (s *updateState) cancel() {
	if s.job != nil {
		s.job.cancel()
		s.job = nil
	}
	s.manual = false
}

// A stale message after cancellation must never block the UI thread.
func (s *updateState) finish(skipped string) (show bool, err error) {
	if s.job == nil {
		return false, nil
	}
	select {
	case result := <-s.job.done:
		show = s.manual || s.job.download
		s.cancel()
		if result.err == nil {
			s.available = result.release
			s.image = result.image
			// Skipping applies only to the automatic check for this exact
			// release. A manual check, even one joining this job, still wins.
			if !show && s.available.Tag == skipped {
				s.available = update.Release{}
			}
			s.pending = !show && s.available.Tag != ""
		}
		return show, result.err
	default:
		return false, nil
	}
}

// A hidden window may defer the first offer until the user comes back.
// Once service activity starts, leave only the normal header action.
func (s *updateState) takeReminder(foreground, busy bool) bool {
	if !s.pending {
		return false
	}
	if busy {
		s.pending = false
		return false
	}
	if !foreground {
		return false
	}
	s.pending = false
	return true
}

func (s *updateState) label() string {
	switch {
	case s.installing:
		return "正在更新…"
	case s.job != nil && s.job.download:
		return "正在下载 · 查看"
	case s.job != nil && s.manual:
		return "正在检查更新…"
	case len(s.image) > 0:
		return "安装更新并重启"
	case s.failure != "":
		return "更新失败 · 重试"
	case s.available.Tag != "":
		return "发现新版本 · 查看"
	default:
		return ""
	}
}

func (s *updateState) downloading() bool { return s.job != nil && s.job.download }

// Sample on the UI thread, independently of network chunk size.
func (j *updateJob) sample(now time.Time) {
	elapsed := now.Sub(j.lastTick)
	if elapsed < 500*time.Millisecond {
		return
	}
	n := j.received.Load()
	j.speed = float64(n-j.lastBytes) / elapsed.Seconds()
	j.lastBytes, j.lastTick = n, now
}

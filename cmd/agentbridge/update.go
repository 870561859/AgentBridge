package main

import (
	"context"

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
}

type updateJob struct {
	cancel   context.CancelFunc
	download bool
	done     chan updateResult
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
	s.run(false, func(ctx context.Context) updateResult {
		r, err := query(ctx)
		return updateResult{release: r, err: err}
	}, notify)
}

func (s *updateState) download(notify func()) {
	if s.job != nil || s.installing || len(s.image) > 0 {
		return
	}
	r := s.available
	s.run(true, func(ctx context.Context) updateResult {
		image, err := r.Download(ctx)
		return updateResult{release: r, image: image, err: err}
	}, notify)
}

func (s *updateState) run(download bool, work func(context.Context) updateResult, notify func()) {
	ctx, cancel := context.WithCancel(context.Background())
	job := &updateJob{cancel, download, make(chan updateResult, 1)}
	s.job = job
	go func() {
		result := work(ctx)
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
		return "正在下载 · 点击取消"
	case s.job != nil && s.manual:
		return "正在检查更新…"
	case len(s.image) > 0:
		return "安装更新并重启"
	case s.available.Tag != "":
		return "发现新版本 · 查看"
	default:
		return ""
	}
}

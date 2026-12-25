package bridge

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

const maxLogEntries = 200

// LogEntry is a snapshot. Commands contains only the names and parameter
// labels produced by our bootstrap, never the request body or its output.
type LogEntry struct {
	Time, Action, Result, Elapsed, Commands string
}

type Log struct {
	mu      sync.Mutex
	on      bool
	entries []*LogEntry
	notify  func()
}

func (l *Log) Toggle(notify func()) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.on = !l.on
	l.notify = notify
	if !l.on {
		for _, e := range l.entries {
			if e.Result == "执行中" {
				e.Result = "停止记录"
			}
		}
	}
	return l.on
}

func (l *Log) Entries() []LogEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	entries := make([]LogEntry, len(l.entries))
	for i, e := range l.entries {
		entries[i] = *e
	}
	return entries
}

func (l *Log) appendLocked(e *LogEntry) {
	if len(l.entries) == maxLogEntries {
		copy(l.entries, l.entries[1:])
		l.entries = l.entries[:maxLogEntries-1]
	}
	l.entries = append(l.entries, e)
}

func outcome(ok bool) string {
	if ok {
		return "成功"
	}
	return "失败"
}

func (l *Log) record(action string, ok bool) {
	l.recordEvent(action, "", ok)
}

func (l *Log) recordEvent(action, verb string, ok bool) {
	l.mu.Lock()
	if !l.on {
		l.mu.Unlock()
		return
	}
	l.appendLocked(&LogEntry{Time: time.Now().Format("15:04:05"), Action: action, Commands: verb, Result: outcome(ok)})
	notify := l.notify
	l.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// A task is associated with its own row, even for concurrent requests.
// Turning logging off freezes pending rows across subsequent re-enables.
type logTask struct {
	log   *Log
	row   *LogEntry
	start time.Time
}

func (l *Log) beginPowerShell() *logTask { return l.begin("PowerShell") }

func (l *Log) begin(action string) *logTask {
	l.mu.Lock()
	if !l.on {
		l.mu.Unlock()
		return nil
	}
	start := time.Now()
	row := &LogEntry{Time: start.Format("15:04:05"), Action: action, Result: "执行中"}
	l.appendLocked(row)
	notify := l.notify
	l.mu.Unlock()
	if notify != nil {
		notify()
	}
	return &logTask{l, row, start}
}

func (t *logTask) update(change func(*LogEntry)) {
	l := t.log
	l.mu.Lock()
	if !l.on || t.row.Result != "执行中" {
		l.mu.Unlock()
		return
	}
	change(t.row)
	notify := l.notify
	l.mu.Unlock()
	if notify != nil {
		notify()
	}
}

func (t *logTask) describe(summary string) {
	t.update(func(e *LogEntry) { e.Commands = strings.ReplaceAll(summary, "|", "\n") })
}

func (t *logTask) finish(ok bool) {
	t.update(func(e *LogEntry) {
		e.Result = outcome(ok)
		elapsed := time.Since(t.start)
		if elapsed < time.Second {
			e.Elapsed = fmt.Sprintf("%d ms", elapsed.Milliseconds())
		} else {
			e.Elapsed = fmt.Sprintf("%.1f s", elapsed.Seconds())
		}
	})
}

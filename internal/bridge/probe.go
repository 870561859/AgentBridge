package bridge

import (
	"bytes"
	"errors"
	"io"
	"strings"
)

const marker = "AgentBridge-PS-1\n"
const maxSummary = 2048

var errMissingEngine = errors.New("PowerShell 未返回启动标记，执行结果未知，请检查 Windows PowerShell")

func validSummary(b []byte) bool {
	for _, c := range b {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("_./:| -", c) >= 0 {
			continue
		}
		return false
	}
	return true
}

// The engine emits its marker and, only when requested, a bounded ASCII
// summary line before running the script. Never interpret user output as
// a command. Forward the payload untouched even if it resembles a marker.
type probe struct {
	out      io.Writer
	matched  int
	describe func(string)
	summary  []byte
}

func (p *probe) Write(b []byte) (int, error) {
	n := 0
	for p.matched < len(marker) && n < len(b) {
		if b[n] != marker[p.matched] {
			return n, errMissingEngine
		}
		n++
		p.matched++
	}
	if p.matched == len(marker) && p.describe != nil {
		part, _, done := bytes.Cut(b[n:], []byte{'\n'})
		if len(p.summary)+len(part) > maxSummary {
			return n, errMissingEngine
		}
		p.summary = append(p.summary, part...)
		n += len(part)
		if done {
			n++
			if !validSummary(p.summary) {
				return n, errMissingEngine
			}
			p.describe(string(p.summary))
			p.describe = nil
			p.summary = nil
		}
	}
	if n == len(b) {
		return n, nil
	}
	count, err := p.out.Write(b[n:])
	return n + count, err
}
func (p *probe) verify() error {
	if p.matched != len(marker) || p.describe != nil {
		return errMissingEngine
	}
	return nil
}

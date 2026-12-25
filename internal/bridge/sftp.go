package bridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"agentbridge/internal/workspace"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Advertise only the extension implemented by our virtual filesystem.
// Configure the process-wide list once before accepting any connections.
func init() {
	if err := sftp.SetSFTPExtensions("posix-rename@openssh.com"); err != nil {
		panic(err)
	}
}

// SetSFTP only revokes file-transfer sessions. It must not restart the SSH
// listener or interrupt an unrelated PowerShell command.
func (s *Server) SetSFTP(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sftpEnabled = enabled
	if !enabled {
		for c, cancel := range s.transfers {
			cancel()
			c.Close()
		}
	}
}
func (s *Server) registerSFTP(c net.Conn, cancel context.CancelFunc) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sftpEnabled || s.ctx.Err() != nil {
		return false
	}
	s.transfers[c] = cancel
	return true
}
func (s *Server) unregisterSFTP(c net.Conn) {
	s.mu.Lock()
	delete(s.transfers, c)
	s.mu.Unlock()
}

func (s *Server) serveSFTP(ctx context.Context, ch ssh.Channel) error {
	files := s.files
	if s.opts.Run != nil {
		s.drivesOnce.Do(func() { s.drives = workspace.OpenDrives() })
		files = s.drives
	}
	s.opts.Log.record("SFTP 连接", true)
	server := sftp.NewRequestServer(ch, files.Handlers(ctx, s.fileActivity))
	err := server.Serve()
	if errors.Is(err, io.EOF) {
		err = nil
	}
	s.opts.Log.record("SFTP 断开", err == nil || ctx.Err() != nil)
	return err
}

func (s *Server) fileActivity(action string) func(int64, bool, error) {
	s.emit(Activity)
	task := s.opts.Log.begin("SFTP " + action)
	last := time.Now()
	return func(n int64, done bool, err error) {
		if !done {
			if time.Since(last) < time.Second {
				return
			}
			last = time.Now()
			s.emit(Activity)
		}
		if task == nil {
			return
		}
		if action == "上传" || action == "下载" {
			text := fmt.Sprintf("%d B", n)
			if n >= 1<<20 {
				text = fmt.Sprintf("%.2f MiB", float64(n)/(1<<20))
			} else if n >= 1024 {
				text = fmt.Sprintf("%.1f KiB", float64(n)/1024)
			}
			task.describe(text)
		}
		if done {
			task.finish(err == nil)
		}
	}
}

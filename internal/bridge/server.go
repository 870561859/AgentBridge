// Package bridge serves authenticated SSH exec requests and SFTP sessions.
// Only the SFTP switch can change without retiring the permission snapshot.
package bridge

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agentbridge/internal/network"
	"agentbridge/internal/profile"
	"agentbridge/internal/workspace"
	"golang.org/x/crypto/ssh"
)

type Runner func(ctx context.Context, script []byte, out, stderr io.Writer, describe func(string)) error

// Event only describes authenticated SSH activity. It carries no request data.
type Event uint8

const (
	Connected Event = iota + 1
	Activity
	Disconnected
)

type Options struct {
	Address     netip.AddrPort
	Password    string
	Host        ssh.Signer
	Folders     []profile.Folder
	Protected   []string
	DisableSFTP bool
	// Only a local, explicit switch can supply this capability.
	Run Runner
	Log *Log
	// OnEvent may run concurrently on connection goroutines. It must not block.
	OnEvent func(Event)
}
type Server struct {
	opts        Options
	files       *workspace.Set
	listener    net.Listener
	ctx         context.Context
	cancel      context.CancelFunc
	mu          sync.Mutex
	conns       map[net.Conn]bool
	wg          sync.WaitGroup
	config      ssh.ServerConfig
	sftpEnabled bool
	transfers   map[net.Conn]context.CancelFunc
	drivesOnce  sync.Once
	drives      *workspace.Set
}

func Start(opts Options) (*Server, error) {
	if !network.Local(opts.Address.Addr()) || len(opts.Password) < 20 || opts.Host == nil {
		return nil, errors.New("需要内网 IPv4 地址和有效身份")
	}
	if opts.Log == nil {
		opts.Log = &Log{}
	}
	var files *workspace.Set
	var err error
	if opts.Run == nil {
		files, err = workspace.Open(opts.Folders, opts.Protected...)
		if err != nil {
			return nil, err
		}
	}
	ln, err := net.Listen("tcp4", opts.Address.String())
	if err != nil {
		if files != nil {
			files.Close()
		}
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{opts: opts, listener: ln, ctx: ctx, cancel: cancel, files: files, conns: map[net.Conn]bool{}, sftpEnabled: !opts.DisableSFTP, transfers: make(map[net.Conn]context.CancelFunc)}
	s.config = ssh.ServerConfig{MaxAuthTries: 3, ServerVersion: "SSH-2.0-AgentBridge", PasswordCallback: func(m ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
		if m.User() != "agent" || subtle.ConstantTimeCompare(pw, []byte(opts.Password)) != 1 {
			opts.Log.record("登录", false)
			select {
			case <-ctx.Done():
			case <-time.After(750 * time.Millisecond):
			}
			return nil, errors.New("认证失败")
		}
		return nil, nil
	}}
	s.config.AddHostKey(opts.Host)
	s.wg.Add(1)
	go s.accept()
	return s, nil
}
func (s *Server) Address() string { return s.listener.Addr().String() }
func (s *Server) Close() {
	s.cancel()
	s.listener.Close()
	s.mu.Lock()
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	if s.files != nil {
		s.files.Close()
	}
	if s.drives != nil {
		s.drives.Close()
	}
}

func (s *Server) accept() {
	defer s.wg.Done()
	for {
		c, e := s.listener.Accept()
		if e != nil {
			return
		}
		ip := c.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
		s.mu.Lock()
		if s.ctx.Err() != nil || len(s.conns) >= 8 || !network.Local(ip) {
			s.mu.Unlock()
			c.Close()
			continue
		}
		s.conns[c] = true
		s.wg.Add(1)
		s.mu.Unlock()
		go s.serve(c)
	}
}

func (s *Server) emit(event Event) {
	if s.opts.OnEvent != nil {
		s.opts.OnEvent(event)
	}
}

func (s *Server) serve(c net.Conn) {
	defer s.wg.Done()
	defer func() { c.Close(); s.mu.Lock(); delete(s.conns, c); s.mu.Unlock() }()
	c.SetDeadline(time.Now().Add(30 * time.Second))
	conn, chans, reqs, err := ssh.NewServerConn(c, &s.config)
	if err != nil {
		return
	}
	defer conn.Close()
	s.emit(Connected)
	defer s.emit(Disconnected)
	s.opts.Log.record("登录", true)
	c.SetDeadline(time.Now().Add(30 * time.Minute))
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	go ssh.DiscardRequests(reqs)
	go func() { conn.Wait(); cancel() }()
	// One bounded SSH session per connection: exec or the SFTP subsystem.
	for incoming := range chans {
		if incoming.ChannelType() != "session" {
			incoming.Reject(ssh.Prohibited, "仅支持 session")
			continue
		}
		ch, requests, err := incoming.Accept()
		if err != nil {
			return
		}
		defer ch.Close()
		go func() {
			for extra := range chans {
				extra.Reject(ssh.Prohibited, "每个连接仅支持一个会话")
			}
		}()
		for r := range requests {
			var cmd struct{ Command string }
			if len(r.Payload) > 8192 || (r.Type != "exec" && r.Type != "subsystem") || ssh.Unmarshal(r.Payload, &cmd) != nil {
				r.Reply(false, nil)
				continue
			}
			fileSession := r.Type == "subsystem"
			if fileSession {
				if cmd.Command != "sftp" || !s.registerSFTP(c, cancel) {
					r.Reply(false, nil)
					continue
				}
				defer s.unregisterSFTP(c)
			}
			if r.Reply(true, nil) != nil {
				return
			}
			go func() {
				for r := range requests {
					r.Reply(false, nil)
				}
				cancel()
			}()
			s.emit(Activity)
			var err error
			if fileSession {
				err = s.serveSFTP(ctx, ch)
			} else {
				err = s.execute(ctx, cmd.Command, ch, ch, ch.Stderr())
			}
			code := uint32(0)
			if err != nil {
				code = 1
				var exit interface{ ExitCode() int }
				if errors.As(err, &exit) && exit.ExitCode() > 0 {
					code = uint32(exit.ExitCode())
				}
				if !fileSession {
					fmt.Fprintln(ch.Stderr(), err)
				}
			}
			ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{code}))
			ch.CloseWrite()
			// Finish the channel first. Give OpenSSH a short, bounded opportunity
			// to send its disconnect instead of racing it with a TCP reset.
			ch.Close()
			if c.SetDeadline(time.Now().Add(time.Second)) == nil {
				conn.Wait()
			}
			return
		}
		return
	}
}

type state struct {
	Version   int
	Mode      string
	Folders   []profile.Folder
	Commands  []string
	SFTP      bool
	SFTPRoots map[string]string `json:",omitempty"`
}

func (s *Server) status() state {
	s.mu.Lock()
	enabled := s.sftpEnabled
	s.mu.Unlock()
	info := state{Version: 1, Mode: "workspace", Folders: []profile.Folder{}, Commands: []string{"status", "list", "read", "write", "mkdir", "delete"}, SFTP: enabled}
	if enabled && s.files != nil {
		info.SFTPRoots = s.files.Shares()
	}
	if s.opts.Run != nil {
		info.Mode = "full"
		info.Commands = []string{"status", "powershell"}
	} else {
		for _, f := range s.opts.Folders {
			if f.Enabled {
				info.Folders = append(info.Folders, f)
			}
		}
	}
	return info
}

// Never log raw requests. Only the trusted bootstrap may supply command labels.
var events = map[string]string{"status": "查询权限", "read": "读取文件", "write": "写入文件", "list": "浏览目录", "mkdir": "新建目录", "delete": "删除文件", "powershell": "PowerShell"}

func (s *Server) execute(ctx context.Context, command string, in io.Reader, out, stderr io.Writer) (err error) {
	op, target, _ := strings.Cut(command, " ")
	label, ok := events[op]
	if !ok {
		label = "未知请求"
	}
	// Only approved protocol verbs, never arbitrary request strings.
	verb := ""
	if ok {
		verb = op
	}
	var task *logTask
	defer func() {
		if task != nil {
			task.finish(err == nil)
		} else if label != "" {
			s.opts.Log.recordEvent(label, verb, err == nil)
		}
	}()
	if err = ctx.Err(); err != nil {
		return err
	}
	if command == "status" {
		return json.NewEncoder(out).Encode(s.status())
	}
	if s.opts.Run != nil {
		if command != "powershell" {
			return workspace.Denied
		}
		b, err := io.ReadAll(io.LimitReader(in, 65537))
		if err != nil || len(b) == 0 || len(b) > 65536 || !utf8.Valid(b) {
			return errors.New("需要 1 至 65536 字节的 UTF-8 PowerShell 脚本")
		}
		label = "" // Do not start recording midway through an unlogged task.
		task = s.opts.Log.beginPowerShell()
		var describe func(string)
		if task != nil {
			describe = task.describe
		}
		return s.opts.Run(ctx, b, out, stderr, describe)
	}
	if !ok || op == "powershell" || op == "status" {
		return workspace.Denied
	}
	var data []byte
	var version string
	if op == "write" || op == "delete" {
		version, target, _ = strings.Cut(target, " ")
		if op == "write" {
			data, err = io.ReadAll(io.LimitReader(in, workspace.MaxFile+1))
			if err != nil {
				return err
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	b, err := s.files.Do(op, target, version, data)
	if err != nil {
		return err
	}
	_, err = out.Write(b)
	return err
}

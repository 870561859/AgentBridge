package bridge

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbridge/internal/profile"
	"golang.org/x/crypto/ssh"
)

func testOptions(t *testing.T) Options {
	t.Helper()
	_, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	signer, e := ssh.NewSignerFromKey(key)
	if e != nil {
		t.Fatal(e)
	}
	return Options{Address: netip.MustParseAddrPort("127.0.0.1:0"), Password: rand.Text(), Host: signer, Log: &Log{}}
}
func client(s *Server, pw string, key ssh.PublicKey) (*ssh.Client, error) {
	return ssh.Dial("tcp", s.Address(), &ssh.ClientConfig{User: "agent", Auth: []ssh.AuthMethod{ssh.Password(pw)}, HostKeyCallback: ssh.FixedHostKey(key), Timeout: 3 * time.Second})
}
func run(t *testing.T, s *Server, cmd, input string, success bool) string {
	t.Helper()
	c, e := client(s, s.opts.Password, s.opts.Host.PublicKey())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	session, e := c.NewSession()
	if e != nil {
		t.Fatal(e)
	}
	defer session.Close()
	session.Stdin = strings.NewReader(input)
	data, e := session.CombinedOutput(cmd)
	if success != (e == nil) {
		t.Fatalf("%s unexpected result %q %v", cmd, data, e)
	}
	if !success && !strings.Contains(string(data), "拒绝") && !strings.Contains(string(data), "版本") {
		t.Errorf("unexpected rejection: %q", data)
	}
	return string(data)
}

func TestSSH(t *testing.T) {
	opts := testOptions(t)
	rw, ro, off := t.TempDir(), t.TempDir(), t.TempDir()
	opts.Folders = []profile.Folder{{ID: "writable", Path: rw, Enabled: true, Writable: true}, {ID: "readonly", Path: ro, Enabled: true}, {ID: "disabled", Path: off}}
	s, e := Start(opts)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = client(s, rand.Text(), opts.Host.PublicKey()); e == nil {
		t.Fatal("wrong password")
	}
	if _, e = client(s, opts.Password, testOptions(t).Host.PublicKey()); e == nil {
		t.Fatal("wrong host key")
	}
	st := run(t, s, "status", "", true)
	if strings.Contains(st, "disabled") || !strings.Contains(st, "workspace") || strings.Contains(st, opts.Password) {
		t.Fatal(st)
	}
	if len(opts.Log.Entries()) != 0 {
		t.Fatal("default logging")
	}
	opts.Log.Toggle(nil)
	run(t, s, "mkdir writable/资料", "", true)
	name := "writable/资料/hello world"
	digest := strings.TrimSpace(run(t, s, "write new "+name, "sensitive", true))
	if digest != fmt.Sprintf("%x", sha256.Sum256([]byte("sensitive"))) {
		t.Fatal("hash mismatch")
	}
	if !strings.Contains(run(t, s, "list writable/资料", "", true), "hello world") {
		t.Fatal("listing")
	}
	if got := run(t, s, "read "+name, "", true); got != "sensitive" {
		t.Fatal(got)
	}
	run(t, s, "write new "+name, "oops", false)
	newhash := strings.TrimSpace(run(t, s, "write "+digest+" "+name, "ok", true))
	run(t, s, "delete "+digest+" "+name, "", false)
	run(t, s, "delete "+newhash+" "+name, "", true)
	if _, e = os.Stat(filepath.Join(rw, "资料", "hello world")); !os.IsNotExist(e) {
		t.Fatal("delete")
	}
	for _, cmd := range []string{"powershell", "cmd.exe", "list disabled", "write new readonly/blocked", "mkdir readonly/test", "list writable/..", "read writable/../outside", "read writable/C:/x", "read writable/a:b", "read writable/资料\\..\\..\\x"} {
		run(t, s, cmd, "", false)
	}
	opts.Log.Toggle(nil)
	lines := opts.Log.Entries()
	if len(lines) == 0 || !strings.Contains(fmt.Sprint(lines), "mkdir") || strings.Contains(fmt.Sprint(lines), "sensitive") || strings.Contains(fmt.Sprint(lines), "hello world") {
		t.Fatal(lines)
	}
	run(t, s, "status", "", true)
	if len(lines) != len(opts.Log.Entries()) {
		t.Fatal("logged while off")
	}
}

func TestFullAndRevoke(t *testing.T) {
	o := testOptions(t)
	started := make(chan struct{})
	done := make(chan struct{})
	o.Run = func(ctx context.Context, src []byte, w, errout io.Writer, describe func(string)) error {
		if bytes.Equal(src, []byte("wait")) {
			close(started)
			<-ctx.Done()
			close(done)
			return ctx.Err()
		}
		_, e := w.Write(src)
		return e
	}
	s, e := Start(o)
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(run(t, s, "status", "", true), "full") {
		t.Fatal("mode")
	}
	if run(t, s, "powershell", "中文 abc", true) != "中文 abc" {
		t.Fatal("input")
	}
	run(t, s, "list writable", "", false)
	c, e := client(s, o.Password, o.Host.PublicKey())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	session, e := c.NewSession()
	if e != nil {
		t.Fatal(e)
	}
	session.Stdin = strings.NewReader("wait")
	if e = session.Start("powershell"); e != nil {
		t.Fatal(e)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no start")
	}
	s.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("revoked operation still running")
	}
	if _, e = c.NewSession(); e == nil {
		t.Fatal("session survived")
	}
	if _, e = client(s, o.Password, o.Host.PublicKey()); e == nil {
		t.Fatal("listener survived")
	}
}
func TestNoPublic(t *testing.T) {
	for _, a := range []string{"0.0.0.0:2222", "203.0.113.2:2222", "[::]:2222", "[::1]:2222"} {
		o := testOptions(t)
		o.Address = netip.MustParseAddrPort(a)
		if s, e := Start(o); e == nil {
			s.Close()
			t.Fatal(a)
		}
	}
}

func TestLogBounded(t *testing.T) {
	l := Log{}
	l.Toggle(nil)
	for i := range 230 {
		l.record(fmt.Sprintf("event-%03d", i), true)
	}
	if lines := l.Entries(); len(lines) != 200 || !strings.Contains(lines[0].Action, "event-030") {
		t.Fatal("log not bounded")
	}
	l.Toggle(nil)
	l.record("hidden", true)
	l.Toggle(nil)
	if lines := l.Entries(); len(lines) != 200 || strings.Contains(fmt.Sprint(lines), "hidden") {
		t.Fatal("log captured while off")
	}
}

// Some OpenSSH clients finish the channel exchange before they send their
// disconnect. Dropping TCP before that point can turn a success into exit 255.
func TestClientCanFinishSSHDisconnect(t *testing.T) {
	o := testOptions(t)
	s, err := Start(o)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := client(s, o.Password, o.Host.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	session, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err = session.Run("status"); err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() { c.Wait(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("TCP closed before client could disconnect")
	case <-time.After(80 * time.Millisecond):
	}
	c.Close()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("connection did not close")
	}
}

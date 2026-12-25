package bridge

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbridge/internal/profile"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func startTestServer(t *testing.T, opts Options) *Server {
	t.Helper()
	s, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func testSSH(t *testing.T, s *Server) *ssh.Client {
	t.Helper()
	c, err := client(s, s.opts.Password, s.opts.Host.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func testSFTP(t *testing.T, s *Server) (*ssh.Client, *sftp.Client) {
	t.Helper()
	c := testSSH(t, s)
	fs, err := sftp.NewClient(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close() })
	return c, fs
}

func testShares(t *testing.T) Options {
	t.Helper()
	o := testOptions(t)
	for _, name := range []string{"项目 A", "只读", "关闭", "输出"} {
		p := filepath.Join(t.TempDir(), name)
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		o.Folders = append(o.Folders, profile.Folder{ID: fmt.Sprintf("%08d", len(o.Folders)), Path: p, Enabled: name != "关闭", Writable: name != "只读"})
	}
	return o
}

func TestSFTPWorkspace(t *testing.T) {
	o := testShares(t)
	o.Log.Toggle(nil)
	s := startTestServer(t, o)
	_, c := testSFTP(t, s)
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	names, err := c.ReadDir("/")
	check(err)
	if len(names) != 3 || s.status().SFTPRoots["项目 A"] != "00000000" {
		t.Fatal("unexpected roots", names)
	}
	for _, f := range names {
		if !f.IsDir() || f.Name() == "关闭" || (f.Name() == "只读") != (f.Mode().Perm()&0222 == 0) {
			t.Fatal(f)
		}
	}
	check(c.Mkdir("/项目 A/资料"))
	const p = "/项目 A/资料/private name.bin"
	buf := bytes.Repeat([]byte("content-secret-0123"), 500000)
	f, err := c.Create(p)
	check(err)
	n, err := io.Copy(f, bytes.NewReader(buf))
	check(err)
	if n != int64(len(buf)) {
		t.Fatal(n)
	}
	check(f.Close())
	info, err := c.Stat(p)
	check(err)
	if info.Size() != n {
		t.Fatal(info)
	}
	g, err := c.Open(p)
	check(err)
	var dst bytes.Buffer
	_, err = io.Copy(&dst, g)
	check(err)
	check(g.Close())
	if !bytes.Equal(dst.Bytes(), buf) {
		t.Fatal("transfer changed content")
	}
	check(c.Rename(p, "/项目 A/moved"))
	check(c.RemoveDirectory("/项目 A/资料"))
	if c.Rename("/项目 A/moved", "/输出/no") == nil {
		t.Fatal("cross-root move")
	}
	check(c.Remove("/项目 A/moved"))
	check(os.WriteFile(filepath.Join(o.Folders[1].Path, "file"), []byte("ro"), 0600))
	g, err = c.Open("/只读/file")
	check(err)
	check(g.Close())
	for _, p := range []string{"/file", "/只读/file", "/只读/new", "/关闭/x", "/C/x", "/项目 A/.agentbridge-test", "/项目 A/x:ads", "/项目 A/../只读/file"} {
		if f, e := c.Create(p); e == nil {
			f.Close()
			t.Fatal("created", p)
		}
	}
	if c.Remove("/只读/file") == nil || c.Mkdir("/只读/sub") == nil || c.Rename("/只读/file", "/只读/new") == nil || c.RemoveDirectory("/项目 A") == nil || c.Symlink("/只读/file", "/项目 A/link") == nil {
		t.Fatal("allowed restricted operation")
	}
	hard := filepath.Join(o.Folders[0].Path, "hard")
	if os.Link(filepath.Join(o.Folders[1].Path, "file"), hard) == nil {
		if f, e := c.Open("/项目 A/hard"); e == nil {
			f.Close()
			t.Fatal("read hardlink")
		}
		if c.Remove("/项目 A/hard") == nil {
			t.Fatal("removed hardlink")
		}
	}
	rows := fmt.Sprint(o.Log.Entries())
	for _, needle := range []string{"SFTP 上传", "SFTP 下载", "MiB", "失败"} {
		if !strings.Contains(rows, needle) {
			t.Fatalf("missing %s in %s", needle, rows)
		}
	}
	if strings.Contains(rows, "private") || strings.Contains(rows, "content-secret") {
		t.Fatal("file data logged")
	}
}

func TestSFTPReplace(t *testing.T) {
	o := testShares(t)
	s := startTestServer(t, o)
	_, c := testSFTP(t, s)
	const name = "/项目 A/replace"
	p := filepath.Join(o.Folders[0].Path, "replace")
	if err := os.WriteFile(p, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	stage := func(content string) *sftp.File {
		t.Helper()
		f, e := c.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(content)); e != nil {
			t.Fatal(e)
		}
		return f
	}
	a, b := stage("first"), stage("obsolete")
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if b.Close() == nil {
		t.Fatal("overwrote newer file")
	}
	if out, e := os.ReadFile(p); e != nil || string(out) != "first" {
		t.Fatal(string(out), e)
	}
}

func TestSFTPInterrupted(t *testing.T) {
	for _, action := range []string{"disconnect", "toggle", "stop"} {
		t.Run(action, func(t *testing.T) {
			o := testShares(t)
			s := startTestServer(t, o)
			conn, c := testSFTP(t, s)
			dir := o.Folders[0].Path
			p := filepath.Join(dir, "original")
			if err := os.WriteFile(p, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			f, err := c.Create("/项目 A/original")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.Write([]byte("incomplete")); err != nil {
				t.Fatal(err)
			}
			switch action {
			case "disconnect":
				conn.Close()
			case "toggle":
				s.SetSFTP(false)
				if !strings.Contains(run(t, s, "status", "", true), `"SFTP":false`) {
					t.Fatal("toggle")
				}
				if _, err := sftp.NewClient(testSSH(t, s)); err == nil {
					t.Fatal("disabled SFTP accepted")
				}
				s.SetSFTP(true)
				testSFTP(t, s)
			case "stop":
				s.Close()
			}
			if f.Close() == nil {
				t.Fatal("upload completed after cancellation")
			}
			deadline := time.Now().Add(3 * time.Second)
			for {
				tmp, err := filepath.Glob(filepath.Join(dir, ".agentbridge-*"))
				if err != nil {
					t.Fatal(err)
				}
				if len(tmp) == 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("staging file remains")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if out, e := os.ReadFile(p); e != nil || string(out) != "keep" {
				t.Fatal(string(out), e)
			}
		})
	}
}

func TestSFTPToggleKeepsExec(t *testing.T) {
	o := testOptions(t)
	o.DisableSFTP = true
	start, finish := make(chan struct{}), make(chan struct{})
	o.Run = func(ctx context.Context, _ []byte, out, stderr io.Writer, _ func(string)) error {
		close(start)
		select {
		case <-finish:
			_, err := io.WriteString(out, "ok")
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s := startTestServer(t, o)
	if s.status().SFTP {
		t.Fatal("disabled at startup")
	}
	s.SetSFTP(true)
	session, err := testSSH(t, s).NewSession()
	if err != nil {
		t.Fatal(err)
	}
	session.Stdin = strings.NewReader("test")
	var output bytes.Buffer
	session.Stdout = &output
	if err = session.Start("powershell"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-start:
	case <-time.After(5 * time.Second):
		t.Fatal("exec did not start")
	}
	_, fs := testSFTP(t, s)
	s.SetSFTP(false)
	close(finish)
	if err = session.Wait(); err != nil || output.String() != "ok" {
		t.Fatal("exec interrupted", err)
	}
	if _, err = fs.ReadDir("/"); err == nil {
		t.Fatal("transfer still connected")
	}
}

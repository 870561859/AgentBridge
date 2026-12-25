package bridge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestAuditFraming(t *testing.T) {
	for _, desc := range []string{"", "Get-Date|Select-Object -First ..."} {
		var out bytes.Buffer
		called := 0
		p := probe{out: &out, describe: func(msg string) {
			if msg != desc {
				t.Fatal(msg)
			}
			called++
		}}
		payload := "中文\r\n" + marker + "not a command\n"
		frame := []byte(marker + desc + "\n" + payload)
		for i := range frame {
			if n, e := p.Write(frame[i : i+1]); e != nil || n != 1 {
				t.Fatal(i, n, e)
			}
		}
		if p.verify() != nil || out.String() != payload || called != 1 {
			t.Fatal("incorrect framing", out.String(), called)
		}
	}
	for _, bad := range []string{"unfinished", strings.Repeat("A", maxSummary+1) + "\n", "invalid\tinfo\n"} {
		p := probe{out: io.Discard, describe: func(string) { t.Fatal("invalid header accepted") }}
		if _, err := p.Write([]byte(marker + bad)); err == nil && p.verify() == nil {
			t.Fatal("bad summary accepted")
		}
	}
}

func TestPowerShellAuditLifecycle(t *testing.T) {
	l := new(Log)
	s := &Server{opts: Options{Log: l}}
	calls := 0
	s.opts.Run = func(ctx context.Context, b []byte, out, stderr io.Writer, report func(string)) error {
		calls++
		if calls == 1 {
			if report != nil {
				t.Fatal("logging off")
			}
			l.Toggle(nil)
			return nil
		}
		if report == nil {
			t.Fatal("missing log callback")
		}
		report("Get-Item -Path ...|Write-Output ...")
		rows := l.Entries()
		if rows[len(rows)-1].Result != "执行中" {
			t.Fatal("no live row")
		}
		if calls == 3 {
			return errors.New("sensitive error message")
		}
		return nil
	}
	for i := 0; i < 3; i++ {
		e := s.execute(context.Background(), "powershell", strings.NewReader("Get-Item -Path 'private-path'; Write-Output 'secret'"), io.Discard, io.Discard)
		if (e != nil) != (i == 2) {
			t.Fatal(e)
		}
	}
	rows := l.Entries()
	if len(rows) != 2 || rows[0].Result != "成功" || rows[1].Result != "失败" {
		t.Fatal(rows)
	}
	for _, row := range rows {
		if row.Elapsed == "" || row.Commands != "Get-Item -Path ...\nWrite-Output ..." {
			t.Fatal(row)
		}
		for _, secret := range []string{"private-path", "secret", "sensitive"} {
			if strings.Contains(fmt.Sprint(row), secret) {
				t.Fatal("sensitive input leaked")
			}
		}
	}
	a, b := l.beginPowerShell(), l.beginPowerShell()
	b.describe("Get-Date")
	b.finish(true)
	a.describe("Get-Process")
	l.Toggle(nil)
	l.Toggle(nil)
	a.finish(false)
	rows = l.Entries()
	if rows[2].Result != "停止记录" || rows[2].Commands != "Get-Process" || rows[3].Commands != "Get-Date" || rows[3].Result != "成功" {
		t.Fatal(rows)
	}
}

// Optional integration check for development hosts with PowerShell Core.
// The Windows test separately exercises the actual Windows process launcher.
func TestBootstrapWithPwsh(t *testing.T) {
	path, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not installed")
	}
	script := `$token = 'do-not-log'
# Get-Secret -Token rejected
if ($false) {
    Get-Process -Name 'private-name' | Select-Object -First 2
    Set-Thing -Password:$token -Token 'sensitive'
    & $token
    git status --porcelain
    [IO.File]::ReadAllText('private-path')
}
Write-Output '中文-OK'`
	for _, enabled := range []bool{true, false} {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
		cmd := exec.CommandContext(ctx, path, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", bootstrap(enabled))
		cmd.Stdin = strings.NewReader(script)
		var out, errOut bytes.Buffer
		var summary string
		p := &probe{out: &out}
		if enabled {
			p.describe = func(s string) { summary = s }
		}
		cmd.Stdout = p
		cmd.Stderr = &errOut
		err = cmd.Run()
		cancel()
		if err != nil || p.verify() != nil || strings.TrimSpace(out.String()) != "中文-OK" {
			t.Fatalf("%v %v %q %q", err, p.verify(), out.String(), errOut.String())
		}
		if !enabled {
			if summary != "" {
				t.Fatal(summary)
			}
			continue
		}
		t.Log("summary:", summary)
		for _, want := range []string{"Get-Process -Name ...", "Select-Object -First ...", "Set-Thing -Password ... -Token ...", "dynamic", "git status", "method: ReadAllText", "Write-Output ..."} {
			if !strings.Contains(summary, want) {
				t.Fatalf("missing %q in %q", want, summary)
			}
		}
		for _, secret := range []string{"private-name", "do-not-log", "sensitive", "Get-Secret", "private-path", "中文-OK", "porcelain"} {
			if strings.Contains(summary, secret) {
				t.Fatal("sensitive argument retained")
			}
		}
	}
}

package bridge

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWindowsPowerShell(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out, errs bytes.Buffer
	e := PowerShell(ctx, []byte("Write-Output '开发助手-OK'"), &out, &errs, nil)
	wine := windows.NewLazySystemDLL("ntdll.dll").NewProc("wine_get_version").Find() == nil
	if wine && e != nil {
		if !errors.Is(e, errMissingEngine) && !errors.Is(e, windows.ERROR_BROKEN_PIPE) && !errors.Is(e, windows.ERROR_NO_DATA) {
			t.Fatalf("Wine initialization failed: %v", e)
		}
		t.Skipf("Wine lacks Windows PowerShell, missing engine was rejected: %v", e)
	}
	if e != nil || strings.TrimSpace(out.String()) != "开发助手-OK" {
		t.Fatalf("PowerShell result %v %q %q", e, out.String(), errs.String())
	}
	// Check the host console and an ordinary native console command together.
	const checkConsole = `
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class ConsoleCheck {
    [DllImport("kernel32.dll")] public static extern IntPtr GetConsoleWindow();
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
}
'@
if ([ConsoleCheck]::IsWindowVisible([ConsoleCheck]::GetConsoleWindow())) {
    throw 'Unexpected visible console'
}
cmd.exe /D /C echo NativeConsoleOK
Write-Output '中文-OK'`
	out.Reset()
	errs.Reset()
	var names string
	e = PowerShell(ctx, []byte(checkConsole), &out, &errs, func(s string) { names = s })
	if e != nil || !strings.Contains(out.String(), "NativeConsoleOK") || !strings.Contains(out.String(), "中文-OK") || !strings.Contains(names, "cmd.exe") || !strings.Contains(names, "Write-Output") || strings.Contains(names, "NativeConsoleOK") {
		t.Fatalf("window or audit check failed: %v %q %q %q", e, out.String(), errs.String(), names)
	}
	if e = PowerShell(ctx, []byte("exit 7"), &out, &errs, nil); e == nil {
		t.Fatal("failed PowerShell task reported success")
	}
}

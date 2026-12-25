package bridge

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Start only the noninteractive command host without a console window.
// Native console programs launched normally by PowerShell inherit it.
// Attach the Job Object before sending any of the requested script.
func PowerShell(ctx context.Context, script []byte, out, stderr io.Writer, describe func(string)) error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe")
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(job)
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, path, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", bootstrap(describe != nil))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.Dir = home
	framed := &probe{out: out, describe: describe}
	cmd.Stdout = framed
	cmd.Stderr = stderr
	cmd.WaitDelay = 2 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, h)
		windows.CloseHandle(h)
	}
	if err != nil {
		in.Close()
		cmd.Process.Kill()
		cmd.Wait()
		return fmt.Errorf("未发送脚本，无法管理子进程 %w", err)
	}
	terminated := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { windows.TerminateJobObject(job, 1); close(terminated) })
	defer func() {
		if !stop() {
			<-terminated
		}
	}()
	_, writeErr := in.Write(script)
	in.Close()
	if err = cmd.Wait(); err != nil {
		return err
	}
	if writeErr != nil {
		return writeErr
	}
	return framed.verify()
}

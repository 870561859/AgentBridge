package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	instanceName = `Local\AgentBridge-v1`
	readyPrefix  = `Local\AgentBridge-updated-`
)

var replaceFile = kernel.NewProc("ReplaceFileW")

func swapFile(target, replacement, backup string) error {
	var saved *uint16
	if backup != "" {
		saved = u(backup)
	}
	ok, _, err := replaceFile.Call(uintptr(unsafe.Pointer(u(target))),
		uintptr(unsafe.Pointer(u(replacement))), uintptr(unsafe.Pointer(saved)), 0, 0, 0)
	if ok == 0 {
		return err
	}
	return nil
}

// Keep the current process alive until the new window has initialized. Stage beside
// the executable so the replacement and backup stay on the same volume.
func installImage(exe string, image []byte, start func(string, string) error) error {
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		return err
	}
	id := hex.EncodeToString(token)
	backup := exe + "." + id + ".old"
	stage := exe + "." + id + ".tmp"
	file, err := os.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return errors.New("程序目录不可写，请将 EXE 放在自己的可写目录后重试。")
	}
	defer os.Remove(stage)
	_, err = file.Write(image)
	if err == nil {
		err = file.Sync()
	}
	if e := file.Close(); err == nil {
		err = e
	}
	if err != nil {
		return errors.New("保存更新失败，请检查磁盘空间。")
	}
	if err = swapFile(exe, stage, backup); err != nil {
		// ReplaceFile can fail after it has already moved the original file.
		if _, e := os.Stat(exe); os.IsNotExist(e) {
			if e = windows.MoveFile(u(backup), u(exe)); e != nil {
				return fmt.Errorf("替换失败，请检查并恢复备份 %s", backup)
			}
		}
		return fmt.Errorf("无法替换程序，请检查目录权限或文件占用。\n%w", err)
	}
	// Read back the installed file before launching it, keeping it locked
	// against writes and renames until CreateProcess and the readiness check.
	err = func() error {
		h, e := windows.CreateFile(u(exe), windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if e != nil {
			return e
		}
		f := os.NewFile(uintptr(h), exe)
		defer f.Close()
		b := make([]byte, len(image))
		if n, e := f.ReadAt(b, 0); e != nil || n != len(image) || !bytes.Equal(b, image) {
			return errors.New("写入校验失败")
		}
		if s, e := f.Stat(); e != nil || s.Size() != int64(len(image)) {
			return errors.New("文件大小异常")
		}
		return start(exe, id)
	}()
	if err == nil {
		return nil
	}
	if e := windows.MoveFileEx(u(backup), u(exe), windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); e != nil {
		return fmt.Errorf("新版启动失败，无法自动还原。请退出后从备份恢复。\n%s\n%w", backup, e)
	}
	return fmt.Errorf("新版启动失败，已恢复原版本。\n%w", err)
}

func launchAndWait(exe, id string) error {
	ready, err := windows.CreateEvent(nil, 1, 0, u(readyPrefix+id))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(ready)
	cmd := exec.Command(exe, "--update-ready", id)
	cmd.Dir = filepath.Dir(exe)
	if err = cmd.Start(); err != nil {
		return err
	}
	defer cmd.Process.Release()
	child, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if err == nil {
		defer windows.CloseHandle(child)
		result, waitErr := windows.WaitForMultipleObjects([]windows.Handle{ready, child}, false, 15000)
		if waitErr == nil && result == windows.WAIT_OBJECT_0 {
			return nil
		}
	}
	// Only a process started here, still in startup, can be terminated.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return errors.New("新版没有完成初始化")
}

// Only a fixed-format token crosses the process boundary. There is no command
// line option accepting an arbitrary path to install, remove or execute.
func signalUpdated(exe, id string) bool {
	if len(id) != 32 {
		return false
	}
	if _, err := hex.DecodeString(id); err != nil {
		return false
	}
	event, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, u(readyPrefix+id))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(event)
	if windows.SetEvent(event) != nil {
		return false
	}
	go func() {
		for range 40 {
			time.Sleep(250 * time.Millisecond)
			if err := os.Remove(exe + "." + id + ".old"); err == nil || os.IsNotExist(err) {
				return
			}
		}
	}()
	return true
}

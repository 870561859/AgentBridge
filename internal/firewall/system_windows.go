package firewall

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Read-only, unprivileged check. Inputs are data, never script source.
// Match the selected interface even on machines with several network profiles.
const probe = `
$ErrorActionPreference = 'Stop'
$ip = $env:AB_CHECK_IP
$fw = New-Object -ComObject HNetCfg.FwPolicy2
$ours = @($fw.Rules | Where-Object {
    $_.Name -eq $env:AB_CHECK_NAME -and $_.ApplicationName -eq $env:AB_CHECK_APP -and
    $_.Direction -eq 1 -and $_.Protocol -eq 6
})
$found = [int]($ours.Count -gt 0)
function Finish([string] $state) { Write-Output ($state + '/' + $found); exit 0 }
if ($env:AB_CHECK_PORT -eq '0') { Finish 'covered' }
$addr = @(Get-NetIPAddress -IPAddress $ip -AddressFamily IPv4)
if ($addr.Count -ne 1) { exit 1 }
$profiles = @(Get-NetConnectionProfile -InterfaceIndex $addr[0].InterfaceIndex)
if ($profiles.Count -ne 1) { exit 1 }
switch ([string]$profiles[0].NetworkCategory) {
    'Private' { $mask = 2; $scope = 'private' }
    'DomainAuthenticated' { $mask = 1; $scope = 'domain' }
    'Public' { $mask = 4; $scope = 'public' }
    default { exit 1 }
}
if (-not ($fw.CurrentProfileTypes -band $mask)) { exit 1 }
if (-not $fw.FirewallEnabled($mask)) { Finish 'off' }
if ($mask -eq 4) { Finish 'public' }
if ($fw.BlockAllInboundTraffic($mask) -or $fw.LocalPolicyModifyState -ne 0) { Finish 'restricted' }
if ($fw.DefaultInboundAction($mask) -eq 1) { Finish 'covered' }
foreach ($rule in $ours) {
    if (($rule.Profiles -band $mask) -and $rule.LocalPorts -eq $env:AB_CHECK_PORT -and
        ($rule.LocalAddresses -split '/')[0] -eq $ip) {
        if ($rule.Enabled -and $rule.Action -eq 1) { Finish 'covered' }
        Finish 'restricted'
    }
}
Finish $scope
`

func (r Rule) Check(ctx context.Context) Result {
	system, err := windows.GetSystemDirectory()
	if err != nil || r.name == "" {
		return Result{}
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"),
		"-NoProfile", "-NonInteractive", "-Command", probe)
	cmd.Dir = system
	cmd.Env = append(os.Environ(), "AB_CHECK_IP="+r.endpoint.Addr().String(),
		"AB_CHECK_NAME="+r.name, "AB_CHECK_APP="+r.program, "AB_CHECK_PORT="+strconv.Itoa(int(r.endpoint.Port())))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.Output()
	if err != nil {
		return Result{}
	}
	return parseResult(string(out))
}

type shellExecuteInfo struct {
	Size, Mask                        uint32
	Owner                             uintptr
	Verb, File, Parameters, Directory *uint16
	Show                              int32
	Instance, IDList                  uintptr
	Class                             *uint16
	ClassKey                          uintptr
	HotKey                            uint32
	Icon                              uintptr
	Process                           windows.Handle
}

// Apply runs only the system firewall utility after a local confirmation.
// The SSH server and the read-only check always retain the user's own token.
func (r Rule) Apply(owner uintptr, state Result, remove bool) error {
	args := r.arguments(state.Status, remove)
	if len(args) == 0 || owner == 0 || (remove && !state.HasRules) {
		return errors.New("没有可操作的专用规则。")
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	dir, _ := windows.UTF16PtrFromString(system)
	file, _ := windows.UTF16PtrFromString(filepath.Join(system, "netsh.exe"))
	params, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return err
	}
	info := shellExecuteInfo{Mask: 0x40 | 0x100, Owner: owner, Verb: verb, File: file, Parameters: params, Directory: dir}
	info.Size = uint32(unsafe.Sizeof(info))
	shell := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
	ok, _, e := shell.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return e
	}
	if info.Process == 0 {
		return errors.New("无法确认防火墙设置结果。")
	}
	defer windows.CloseHandle(info.Process)
	res, err := windows.WaitForSingleObject(info.Process, 10000)
	if err != nil || res != windows.WAIT_OBJECT_0 {
		return errors.New("防火墙设置超时，结果未知。")
	}
	var code uint32
	if err = windows.GetExitCodeProcess(info.Process, &code); err != nil {
		return err
	}
	if code != 0 {
		return errors.New("Windows 未能完成设置，请检查网络策略或管理员权限。")
	}
	return nil
}

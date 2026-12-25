"""Opt-in fixed-password pairing for a single Ubuntu project."""

import argparse
import getpass
import hashlib
import json
import os
from pathlib import Path
import shlex
import stat
import subprocess
import sys
import tempfile
import warnings

import connect

CREDS = "/usr/bin/systemd-creds"
BEGIN = "<!-- agentbridge:local-dev -->"
END = "<!-- /agentbridge:local-dev -->"
PLATFORMS = {"windows": "Windows", "macos": "macOS"}


def digest(data):
    return hashlib.sha256(data).hexdigest()


def project_store(root):
    info = root.stat()
    identity = f"{root}\0{info.st_dev}:{info.st_ino}".encode()
    parent = Path.home() / ".local/share/agentbridge/projects"
    location = parent.resolve()
    if root == location or root in location.parents or location in root.parents:
        raise ValueError("请选择具体项目目录，凭证库必须位于项目之外")
    parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    details = parent.lstat()
    if not stat.S_ISDIR(details.st_mode) or details.st_uid != os.getuid() or details.st_mode & 0o077:
        raise ValueError("本机凭证目录需由当前用户独占，权限应为 0700")
    return parent / (digest(identity) + ".json")


def read_file(path):
    try:
        info = path.lstat()
    except FileNotFoundError:
        return None
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
        raise ValueError("拒绝修改链接或非常规文件")
    return path.read_bytes()


def replace(path, data, previous):
    if read_file(path) != previous:
        raise ValueError("文件已被修改，请先核对变化")
    if data == previous:
        return
    if data is None:
        path.unlink()
        return
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as tmp:
        tmp.write(data)
    staging = Path(tmp.name)
    try:
        if previous is not None:
            staging.chmod(path.stat().st_mode & 0o777)
        os.replace(staging, path)
    finally:
        staging.unlink(missing_ok=True)


def update_notes(before, host, *, legacy=False):
    text = (before or b"").decode("utf-8")
    newline = "\r\n" if "\r\n" in text else "\n"
    block = ""
    if host:
        block = newline.join([
            BEGIN, "## 本地开发机", "",
            f"我的本地开发机是 {PLATFORMS[host['platform']]} 电脑 `{host['address']}:{host['port']}`，SSH 用户为 `agent`。",
            f"主机指纹为 `{host['fingerprint']}`。",
            "凭证引用为 `agentbridge-windows/local-dev`，仅供当前用户在本项目中使用。",
            *([] if legacy else ["**仅限当前项目。其他项目不得使用本配对，必须单独配对。**"]),
            "我要求操作本地开发机时，请用已安装的 `agentbridge-windows` 技能。以技能目录为 SKILL，本项目根目录为 ROOT，先运行下列命令。",
            '`python3 "$SKILL/scripts/project.py" --project "$ROOT" status`',
            "核验主机和权限后，仅执行本次任务。配对失效时请我重新配对。", END, "",
        ])
    if BEGIN not in text and END not in text:
        if not host:
            return before
        if "## 本地开发机" in text:
            raise ValueError("已有手写的本地开发机说明，请先核对，未覆盖")
        prefix = "" if not text or text.endswith("\n") else newline
        return (text + prefix + block).encode()
    if text.count(BEGIN) != 1 or text.count(END) != 1 or text.index(END) < text.index(BEGIN):
        raise ValueError("AGENTS.md 配对区块异常，未覆盖")
    start, stop = text.index(BEGIN), text.index(END) + len(END)
    if text.startswith(newline, stop):
        stop += len(newline)
    return (text[:start] + block + text[stop:]).encode() or None


def notes_match(before, host):
    # Also recognize the previous preview's exact, unedited block.
    return (update_notes(before, host) == before
            or update_notes(before, host, legacy=True) == before)


def binding(store, host):
    # Bind the sealed credential to both this checkout and the pinned endpoint.
    public = json.dumps(host, sort_keys=True, separators=(",", ":")).encode()
    return "agentbridge-" + digest(store.stem.encode() + public)


def encrypt(name):
    if not sys.stdin.isatty():
        raise ValueError("需要可隐藏输入的终端，不接受密码参数或管道")
    with warnings.catch_warnings():
        warnings.simplefilter("error", getpass.GetPassWarning)
        password = getpass.getpass("AgentBridge 固定密码（输入隐藏）: ")
    if not 20 <= len(password) <= 64 or any(not 33 <= ord(c) <= 126 for c in password):
        raise ValueError("固定密码格式无效")
    result = subprocess.run([CREDS, "--user", "--with-key=host", "--name=" + name,
                             "encrypt", "-", "-"], input=password.encode(),
                            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    if result.returncode or not result.stdout:
        raise ValueError("当前账户无法使用 systemd-creds --user，未保存密码")
    return result.stdout.decode("ascii")


def run(store, record, command, capture=False, paths=()):
    host = record["host"]
    if command.partition(" ")[0] == "zsh":
        raise ValueError("Mac 完全控制需要本次密码，仅支持单次连接")
    if host["platform"] == "macos" and command.partition(" ")[0] in {"powershell", "sftp"}:
        raise ValueError("Mac 固定密码仅可访问工作目录")
    name = binding(store, host)
    # SSH invokes this helper only after strict host-key verification. Only
    # ciphertext touches disk. Password output flows directly to OpenSSH.
    with tempfile.TemporaryDirectory(prefix="agentbridge-login-") as temp:
        sealed = Path(temp) / "credential"
        sealed.write_bytes(record["sealed"].encode("ascii"))
        ask = Path(temp) / "ask"
        args = [CREDS, "--user", "--name=" + name, "decrypt", str(sealed), "-"]
        ask.write_text("#!/bin/sh\nexec " + shlex.join(args) + "\n", encoding="utf-8")
        ask.chmod(0o700)
        target = {key: host[key] for key in ("address", "port", "host_key", "fingerprint")}
        return connect.request(**target, command=command, paths=paths, askpass=ask, capture=capture)


def main():
    parser = argparse.ArgumentParser(description="仅在用户要求配对固定密码时使用，默认目录为当前项目根目录")
    parser.add_argument("--project", type=Path, default=Path.cwd(), help="须与当前工作目录一致")
    parser.add_argument("--platform", choices=PLATFORMS, help="首次配对时按连接卡片选择目标系统")
    parser.add_argument("command", help="remember、forget、status 或一个完整的 AgentBridge 请求")
    parser.add_argument("device", nargs="*", help="remember 的配对参数或 sftp 的操作与路径")
    args = parser.parse_args()
    root = args.project.resolve(strict=True)
    if not root.is_dir():
        raise ValueError("请指定项目根目录")
    if root != Path.cwd().resolve(strict=True):
        raise ValueError("仅限当前项目。请在当前项目根目录运行，不可指定其他项目的配对。")
    notes = root / "AGENTS.md"
    store = project_store(root)
    before = read_file(notes)
    previous = read_file(store)
    if args.command == "remember":
        if not args.platform or len(args.device) != 4:
            raise ValueError("remember 需要 --platform、地址、端口、公钥 Base64 和指纹")
        ip, port, key, fp = args.device
        host = dict(address=ip, port=int(port), host_key=key, fingerprint=fp)
        connect.verify(**host)
        host["platform"] = args.platform
        if previous:
            old = json.loads(previous)["host"]
            if old["fingerprint"] != fp or old["platform"] != args.platform:
                raise ValueError("已有配对的主机指纹或系统不同，请核实后先解除旧配对")
            if before and BEGIN.encode() in before and not notes_match(before, old):
                raise ValueError("配对说明已手工修改，请先核对，未覆盖")
        elif before and BEGIN.encode() in before and not notes_match(before, host):
            raise ValueError("已有其他配对说明，请先核对，未覆盖")
        updated = update_notes(before, host)
        record = dict(host=host, sealed=encrypt(binding(store, host)))
        result = run(store, record, "status", capture=True)
        if result.returncode:
            raise ValueError("身份核验或连接失败，未更改配对")
        state = json.loads(result.stdout)
        if (not isinstance(state, dict) or state.get("Version") != 1
                or state.get("Mode") not in ("workspace", "full")
                or not isinstance(state.get("Commands"), list)
                or "status" not in state.get("Commands", [])):
            raise ValueError("无法确认 AgentBridge 权限，未更改配对")
        if "zsh" in state["Commands"] or (state["Mode"] == "full" and
                (args.platform != "windows" or "powershell" not in state["Commands"])):
            raise ValueError("无法配对本次完全控制会话，Mac 仅支持工作目录固定密码")
        payload = json.dumps(record).encode()
        replace(store, payload, previous)
        try:
            replace(notes, updated, before)
        except Exception:
            replace(store, previous, payload)
            raise
        mode = "工作目录" if state["Mode"] == "workspace" else "完全控制"
        print(f"{PLATFORMS[args.platform]} 本地开发机配对成功，当前为{mode}模式。"
              f"仅当前项目 {root} 可复用，其他项目不可用。")
        return 0
    if args.device and args.command != "sftp":
        raise ValueError("请求应作为单个参数传入")
    if not previous:
        raise ValueError("当前项目没有可用配对，请单独配对。其他项目的凭证不可用。")
    record = json.loads(previous)
    if args.platform and record["host"]["platform"] != args.platform:
        raise ValueError("指定系统与当前配对不同")
    if args.command == "forget":
        replace(store, None, previous)
        try:
            if not notes_match(before, record["host"]):
                raise ValueError()
            replace(notes, update_notes(before, None), before)
        except (ValueError, OSError):
            print("已删除本机凭证。项目说明有变更或不可写，请手动核对。")
            return 0
        print("已解除本项目配对")
        return 0
    if not notes_match(before, record["host"]):
        raise ValueError("项目说明与本机配对不一致，请核对后重新配对")
    if args.command == "sftp":
        if record["host"]["platform"] != "windows":
            raise ValueError("当前 Mac 预览版不支持 SFTP")
        state = run(store, record, "status", capture=True)
        if state.returncode or json.loads(state.stdout).get("SFTP") is not True:
            raise ValueError("当前未开启 SFTP 或版本不支持，请核对 status")
    return run(store, record, args.command, paths=args.device).returncode


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except (ValueError, KeyError, TypeError, OSError, getpass.GetPassWarning) as exc:
        print("配对操作失败。", exc if type(exc) is ValueError else "请检查安全存储、终端和项目文件。", file=sys.stderr)
        raise SystemExit(1)

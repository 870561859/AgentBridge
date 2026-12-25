"""One AgentBridge request using the system OpenSSH client and pinned host key."""

import argparse
import base64
import hashlib
import ipaddress
import os
from pathlib import Path
import subprocess
import tempfile


def main():
    parser = argparse.ArgumentParser(description="内网连接，密码只在 SSH 终端提示中输入")
    parser.add_argument("address", type=ipaddress.IPv4Address)
    parser.add_argument("port", type=int)
    parser.add_argument("host_key", help="主机公钥中 ssh-ed25519 后的 Base64 字段")
    parser.add_argument("fingerprint", help="由设备所有者核实的 SHA256:... 指纹")
    parser.add_argument("command", help="完整请求，如 status、list 目录ID、powershell 或 zsh")
    parser.add_argument("paths", nargs="*", help="SFTP 操作及路径，每个路径单独传入")
    args = parser.parse_args()
    try:
        return request(**vars(args)).returncode
    except ValueError as error:
        parser.error(str(error))


def verify(address, port, host_key, fingerprint):
    address = ipaddress.IPv4Address(address)
    allowed = ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8")
    if not any(address in ipaddress.ip_network(net) for net in allowed):
        raise ValueError("只接受私有 IPv4 或回环地址")
    if not 1024 <= port <= 65535:
        raise ValueError("端口超出范围")
    try:
        blob = base64.b64decode(host_key, validate=True)
    except ValueError:
        raise ValueError("主机公钥格式无效")
    if len(blob) != 51 or not blob.startswith(b"\0\0\0\x0bssh-ed25519\0\0\0 "):
        raise ValueError("需要 Ed25519 设备身份")
    digest = base64.b64encode(hashlib.sha256(blob).digest()).decode().rstrip("=")
    if fingerprint != "SHA256:" + digest:
        raise ValueError("设备身份不匹配，未连接")
    return address


def sftp_batch(args):
    """Build literal file commands only. Never accept raw OpenSSH batch text."""
    operations = {"ls": "r", "get": "rl", "put": "lr", "mkdir": "r",
                  "rename": "rr", "rm": "r", "rmdir": "r"}
    if not args or args[0] not in operations:
        raise ValueError("SFTP 支持 ls、get、put、mkdir、rename、rm 和 rmdir")
    verb, *paths = args
    kinds = operations[verb]
    if not paths or len(paths) % len(kinds) or (verb not in ("get", "put") and len(paths) != len(kinds)):
        raise ValueError("请按操作传入路径，get 和 put 可传多组来源与目标")
    lines = []
    for i in range(0, len(paths), len(kinds)):
        values = []
        for kind, value in zip(kinds, paths[i:i + len(kinds)]):
            if not value or any(ord(c) < 32 or ord(c) == 127 for c in value):
                raise ValueError("路径为空或含控制字符")
            if kind == "l":
                value = os.path.abspath(value)
                if verb == "put" and not os.path.isfile(value):
                    raise ValueError("上传来源须为已存在的文件")
                if verb == "get" and os.path.lexists(value):
                    raise ValueError("下载目标已存在，请指定新的文件名")
            elif not value.startswith("/") or ".." in value.split("/"):
                raise ValueError("请使用以 / 开头的 SFTP 虚拟绝对路径，不允许 ..")
            if any(c in value for c in '\\"*?[]{}') or any(ord(c) < 32 for c in value):
                raise ValueError("传输脚本不接受通配符、双引号、反斜杠或控制字符")
            values.append('"' + value + '"')
        lines.append(" ".join([verb, *values]))
    return ("\n".join(lines) + "\n").encode("utf-8")


def request(address, port, host_key, fingerprint, command, *, paths=(), askpass=None, capture=False):
    address = verify(address, port, host_key, fingerprint)
    op = command.partition(" ")[0]
    if op not in ("sftp", "status", "list", "read", "mkdir", "write", "delete", "powershell", "zsh"):
        raise ValueError("无法识别此请求")
    if op in {"sftp", "status", "powershell", "zsh"} and command != op:
        raise ValueError("该请求不接受参数，脚本只能经由标准输入传递")
    if paths and op != "sftp":
        raise ValueError("只有 sftp 接受分开的路径参数")
    batch = sftp_batch(paths) if op == "sftp" else None
    with tempfile.TemporaryDirectory(prefix="agentbridge-") as tmp:
        hosts = Path(tmp) / "known_hosts"
        hosts.write_text(
            f"[{address}]:{port} ssh-ed25519 {host_key}\n",
            encoding="ascii",
        )
        options = [
            "-F", "/dev/null",
            "-o", "StrictHostKeyChecking=yes",
            "-o", f"UserKnownHostsFile={hosts}",
            "-o", "GlobalKnownHostsFile=/dev/null",
            "-o", "PreferredAuthentications=password",
            "-o", "NumberOfPasswordPrompts=1",
            "-o", "ConnectTimeout=10",
            "-o", "ClearAllForwardings=yes",
        ]
        if batch is not None:
            # -b adds BatchMode=yes. Give our pinned password method precedence.
            argv = ["sftp", *options, "-o", "BatchMode=no", "-P", str(port),
                    "-b", "-", f"agent@{address}"]
            stdin = None
        else:
            argv = ["ssh", "-T", *options, "-p", str(port), f"agent@{address}", command]
            stdin = None if op in {"write", "powershell", "zsh"} else subprocess.DEVNULL
        env = os.environ.copy()
        if askpass is not None:
            env.update(SSH_ASKPASS=str(askpass), SSH_ASKPASS_REQUIRE="force", DISPLAY=":0")
        return subprocess.run(argv, stdin=stdin, input=batch, env=env,
                              stdout=subprocess.PIPE if capture else None, check=False)


if __name__ == "__main__":
    raise SystemExit(main())

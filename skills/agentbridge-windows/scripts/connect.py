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


def request(address, port, host_key, fingerprint, command, *, askpass=None, capture=False):
    address = verify(address, port, host_key, fingerprint)
    op = command.partition(" ")[0]
    if op not in ("status", "list", "read", "mkdir", "write", "delete", "powershell", "zsh"):
        raise ValueError("无法识别此请求")
    if op in {"status", "powershell", "zsh"} and command != op:
        raise ValueError("该请求不接受参数，脚本只能经由标准输入传递")
    with tempfile.TemporaryDirectory(prefix="agentbridge-") as tmp:
        hosts = Path(tmp) / "known_hosts"
        hosts.write_text(
            f"[{address}]:{port} ssh-ed25519 {host_key}\n",
            encoding="ascii",
        )
        argv = [
            "ssh", "-T", "-F", "/dev/null",
            "-o", "StrictHostKeyChecking=yes",
            "-o", f"UserKnownHostsFile={hosts}",
            "-o", "GlobalKnownHostsFile=/dev/null",
            "-o", "PreferredAuthentications=password",
            "-o", "NumberOfPasswordPrompts=1",
            "-o", "ConnectTimeout=10",
            "-o", "ClearAllForwardings=yes",
            "-p", str(port), f"agent@{address}", command,
        ]
        stdin = None if op in {"write", "powershell", "zsh"} else subprocess.DEVNULL
        env = os.environ.copy()
        if askpass is not None:
            env.update(SSH_ASKPASS=str(askpass), SSH_ASKPASS_REQUIRE="force", DISPLAY=":0")
        return subprocess.run(argv, stdin=stdin, env=env,
                              stdout=subprocess.PIPE if capture else None, check=False)


if __name__ == "__main__":
    raise SystemExit(main())

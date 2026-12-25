"""One AgentBridge request using the system OpenSSH client and pinned host key."""

import argparse
import base64
import hashlib
import ipaddress
from pathlib import Path
import subprocess
import tempfile


def main():
    parser = argparse.ArgumentParser(description="内网连接，密码只在 SSH 终端提示中输入")
    parser.add_argument("address", type=ipaddress.IPv4Address)
    parser.add_argument("port", type=int)
    parser.add_argument("host_key", help="主机公钥中 ssh-ed25519 后的 Base64 字段")
    parser.add_argument("fingerprint", help="由设备所有者核实的 SHA256:... 指纹")
    parser.add_argument("command", help="完整请求，例如 status 或 list 目录ID")
    args = parser.parse_args()
    allowed = ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8")
    if not any(args.address in ipaddress.ip_network(net) for net in allowed):
        parser.error("只接受私有 IPv4 或回环地址")
    if not 1024 <= args.port <= 65535:
        parser.error("端口超出范围")
    try:
        blob = base64.b64decode(args.host_key, validate=True)
    except ValueError:
        parser.error("主机公钥格式无效")
    if len(blob) != 51 or not blob.startswith(b"\0\0\0\x0bssh-ed25519\0\0\0 "):
        parser.error("需要 Ed25519 设备身份")
    digest = base64.b64encode(hashlib.sha256(blob).digest()).decode().rstrip("=")
    if args.fingerprint != "SHA256:" + digest:
        parser.error("设备身份不匹配，未连接")
    op = args.command.partition(" ")[0]
    if op not in ("status", "list", "read", "mkdir", "write", "delete", "powershell"):
        parser.error("无法识别此请求")
    with tempfile.TemporaryDirectory(prefix="agentbridge-") as tmp:
        hosts = Path(tmp) / "known_hosts"
        hosts.write_text(
            f"[{args.address}]:{args.port} ssh-ed25519 {args.host_key}\n",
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
            "-p", str(args.port), f"agent@{args.address}", args.command,
        ]
        stdin = None if op in {"write", "powershell"} else subprocess.DEVNULL
        return subprocess.run(argv, stdin=stdin, check=False).returncode


if __name__ == "__main__":
    raise SystemExit(main())

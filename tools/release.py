"""Build the standalone x64 binary and self-contained release archives."""

import argparse
import hashlib
import os
import re
from pathlib import Path
import shutil
import subprocess
import tempfile
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

ROOT = Path(__file__).resolve().parents[1]
VERSION = re.search(
    r'^\s*Current\s*=\s*"v([0-9.]+(?:-rc\.[0-9]+)?)"',
    (ROOT / "internal/update/update.go").read_text(encoding="utf-8"), re.MULTILINE,
).group(1)
NAME = "AgentBridge-" + VERSION
ARCH = "windows-amd64"
SKILL = "agentbridge-windows"


def go(*args, root=ROOT, target=False):
    env = dict(os.environ, CGO_ENABLED="0", GOWORK="off", GOTOOLCHAIN="local")
    if target:
        env.update(GOOS="windows", GOARCH="amd64", GOAMD64="v1")
    subprocess.run(["go", *args], check=True, cwd=root, env=env)


def archive(folder, output):
    with ZipFile(output, "w") as z:
        # Windows paths sort case-insensitively. Order string components the
        # same way on both build hosts so identical sources produce one hash.
        for p in sorted(folder.rglob("*"), key=lambda item: item.relative_to(folder).parts):
            if not p.is_file():
                continue
            if p.is_symlink() or p.name in ("settings.json", "identity.bin"):
                raise RuntimeError(f"Unexpected file {p.name}")
            entry = ZipInfo(p.relative_to(folder.parent).as_posix())
            entry.create_system = 3
            entry.external_attr = 0o100644 << 16
            z.writestr(entry, p.read_bytes(), ZIP_DEFLATED, compresslevel=9)
    with ZipFile(output) as z:
        if z.testzip():
            raise ValueError(output)


def build(dest, sign_update=False):
    resource = ROOT / "cmd/agentbridge/resources_windows_amd64.syso"
    if VERSION.encode("utf-16-le") not in resource.read_bytes():
        raise ValueError("Rebuild Windows version resources with windres first")
    if (dest / "AgentBridge.exe.sig").exists() and not sign_update:
        raise ValueError("Choose a separate output directory for an unsigned build")
    dest.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="agentbridge-") as tmp:
        tmp = Path(tmp)
        src = tmp / "agentbridge"
        src.mkdir()
        for name in ("assets", "cmd", "internal", "tools", "skills", "docs"):
            shutil.copytree(ROOT / name, src / name, ignore=shutil.ignore_patterns(
                "*~", ".*", "*.exe", "*.zip", "__pycache__", "*.pyc", "*.log", "*.cred", "*.key", "*.pem"
            ))
        for name in ("go.mod", "go.sum", "README.md", "NOTICE.md", "LICENSE"):
            shutil.copyfile(ROOT / name, src / name)
        if (src / "skills" / SKILL / "LICENSE").read_bytes() != (src / "LICENSE").read_bytes():
            raise ValueError("Skill and application licenses differ")
        if (ROOT / "vendor").is_dir():
            shutil.copytree(ROOT / "vendor", src / "vendor")
        else:
            go("mod", "vendor", "-o", str(src / "vendor"))
        go("test", "-mod=vendor", "./...", root=src)
        go("vet", "-mod=vendor", "./...", root=src, target=True)
        exe = dest / "AgentBridge.exe"
        go("build", "-mod=vendor", "-trimpath", "-buildvcs=false",
           "-ldflags=-H=windowsgui -s -w -buildid=", "-o", str(exe),
           "./cmd/agentbridge", root=src, target=True)
        if exe.stat().st_size > 15 * 1024**2:
            raise ValueError("EXE exceeds release size limit")
        portable = tmp / (NAME + "-" + ARCH)
        portable.mkdir()
        shutil.copyfile(exe, portable / exe.name)
        for name in ("使用说明.md", "验收报告.md"):
            shutil.copyfile(src / "docs" / name, portable / name)
        for name in ("LICENSE", "NOTICE.md"):
            shutil.copyfile(src / name, portable / name)
        for module in ("crypto", "sys", "term"):
            license_file = src / "vendor/golang.org/x" / module / "LICENSE"
            if license_file.exists():
                shutil.copyfile(license_file, portable / f"LICENSE-x-{module}.txt")
            elif module in ("crypto", "sys"):
                raise ValueError(f"Missing license for golang.org/x/{module}")
        for module in ("github.com/pkg/sftp", "github.com/kr/fs"):
            target = portable / ("LICENSE-" + module.split("/", 1)[1].replace("/", "-") + ".txt")
            shutil.copyfile(src / "vendor" / module / "LICENSE", target)
        go_root = subprocess.check_output(["go", "env", "GOROOT"], cwd=ROOT, text=True).strip()
        shutil.copyfile(Path(go_root) / "LICENSE", portable / "LICENSE-Go.txt")
        third_party = dest / "THIRD-PARTY-NOTICES.txt"
        notices = [
            f"{p.name}\n\n{p.read_text(encoding='utf-8').strip()}\n"
            for p in sorted(portable.glob("LICENSE-*.txt"))
        ]
        third_party.write_bytes("\n".join(notices).encode("utf-8"))
        portable_zip = dest / (portable.name + ".zip")
        src_zip = dest / (NAME + "-source.zip")
        skill_zip = dest / (SKILL + "-" + VERSION + ".zip")
        archive(portable, portable_zip)
        archive(src, src_zip)
        archive(src / "skills" / SKILL, skill_zip)
        with ZipFile(portable_zip) as z:
            if z.read(portable.name + "/" + exe.name) != exe.read_bytes():
                raise ValueError("Portable binary mismatch")
        files = [exe, portable_zip, src_zip, skill_zip, third_party]
        if sign_update:
            from sign_update import sign
            files.append(sign(exe, VERSION))
        for name in ("LICENSE", "NOTICE.md"):
            shutil.copyfile(src / name, dest / name)
            files.append(dest / name)
        for name in ("使用说明.md", "验收报告.md"):
            shutil.copyfile(src / "docs" / name, dest / name)
            files.append(dest / name)
        checks = "".join(
            f"{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}\n" for p in files
        )
        (dest / "SHA256SUMS.txt").write_bytes(checks.encode("utf-8"))
        print(checks, end="")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--out", type=Path, default=ROOT / "dist" / NAME)
    parser.add_argument("--sign-update", action="store_true", help="Sign the update with the publisher account")
    args = parser.parse_args()
    build(args.out.resolve(), args.sign_update)

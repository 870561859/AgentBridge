"""Sign Windows updates on the publisher's Linux account, outside the source tree."""

import argparse
import hashlib
from pathlib import Path
import subprocess

from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

PUBLIC = Path(__file__).resolve().parents[1] / "internal/update/release.pub"
KEY = Path.home() / ".config/agentbridge-release/windows.cred"


def create():
    if KEY.exists() or PUBLIC.exists():
        raise SystemExit("Signing identity already exists. Refusing to replace it.")
    KEY.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    key = Ed25519PrivateKey.generate()
    sealed = subprocess.run(
        ["systemd-creds", "--user", "encrypt", "--with-key=host", "--name=windows", "-", "-"],
        input=key.private_bytes_raw(), stdout=subprocess.PIPE, check=True,
    ).stdout
    with KEY.open("xb") as out:
        out.write(sealed)
    KEY.chmod(0o600)
    PUBLIC.write_text(key.public_key().public_bytes_raw().hex() + "\n", encoding="ascii")


def sign(exe, version):
    seed = subprocess.check_output(
        ["systemd-creds", "--user", "decrypt", "--name=windows", str(KEY), "-"]
    )
    key = Ed25519PrivateKey.from_private_bytes(seed)
    if key.public_key().public_bytes_raw().hex() != PUBLIC.read_text().strip():
        raise ValueError("Signing identity does not match the embedded release key")
    digest = hashlib.sha256(exe.read_bytes()).hexdigest()
    message = f"AgentBridge windows-amd64\nv{version}\n{digest}\n".encode("ascii")
    output = exe.with_suffix(".exe.sig")
    output.write_bytes(key.sign(message))
    return output


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--init", action="store_true", required=True)
    parser.parse_args()
    create()

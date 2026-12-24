"""Record or verify the exact offline wheel set for a Python major/minor and CPU."""
import hashlib
import json
import platform
import sys
from pathlib import Path


def wheel_hash(path):
    sha = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(1024 * 1024), b""):
            sha.update(block)
    return sha.hexdigest()


def main():
    action, directory = sys.argv[1:]
    root = Path(directory)
    wheels = sorted(root.glob("*.whl"))
    if not wheels:
        sys.exit("缺少 wheel 文件")
    target = dict(python=list(sys.version_info[:2]), system=platform.system(), machine=platform.machine())
    actual = dict(target=target, files={p.name: wheel_hash(p) for p in wheels})
    manifest = root / "manifest.json"
    if action == "create":
        manifest.write_text(json.dumps(actual, indent=2) + "\n", encoding="utf-8")
    elif action != "verify" or json.loads(manifest.read_text(encoding="utf-8")) != actual:
        sys.exit("离线依赖文件、校验值或目标平台不一致")


if __name__ == "__main__":
    main()


"""Assemble the prepared Kylin V10 aarch64 payload into a portable tarball on the build host."""

import argparse
import gzip
import hashlib
import os
from pathlib import Path
import re
import stat
import tarfile
import tempfile
from urllib.parse import urlsplit
import zipfile


# Runtime components are staged separately from internal QA. Only these project
# files belong to the installer; recursively copying the repository is unsafe.
PROJECT_FILES = {
    "VERSION", "部署手册.md", "install.sh", "app/audit-server",
    "app/parser-py/parser_cli.py", "app/parser-py/people_excel.py", "app/parser-py/requirements.txt",
    "app/parser-py/rules_excel.py", "app/parser-py/import_workbook.py",
    "app/parser-py/legacy_doc.py", "app/parser-py/legacy_ppt.py",
    "app/parser-py/checkboxes.py", "app/parser-py/office_forms.py", "app/parser-py/table_grid.py",
    "database/create-database.sql", "database/init.sql", "database/first-install.sql", "database/README.md",
    "deploy/USAGE.md", "deploy/install.sh", "deploy/install-systemd.sh", "deploy/auditctl",
    "deploy/lib.sh", "deploy/database-generation", "deploy/material-audit.service.in",
    "deploy/service.env.example", "deploy/nginx-location.conf.example",
}
PRIVATE_NAMES = {
    "test", "tests", "testdata", "__tests__", "fixtures", "benchmarks", "examples",
    "samples", "demos", "qa", "node_modules", ".git", "__pycache__", ".pytest_cache",
    ".ds_store", "secrets.env", "service.env", ".env", ".ssh", ".aws",
    "id_rsa", "id_ed25519", ".git-credentials", ".netrc",
}
PRIVATE_SUFFIXES = {".key", ".p12", ".pfx", ".jks", ".log", ".bak", ".dump",
                    ".sqlite", ".sqlite3", ".pyc", ".whl", ".rpm", ".deb", ".keytab",
                    ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".pdf",
                    ".odt", ".ods", ".odp"}
PRIVATE_CONTENT = re.compile(
    rb"-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----\r?\n[A-Za-z0-9+/=]{32}"
    rb"|gh[pousr]_[A-Za-z0-9]{36,}|xox[baprs]-[A-Za-z0-9-]{24,}"
    rb"|sk-(?:proj-|ant-api)[A-Za-z0-9_-]{24,}"
)


def check_name(name):
    path = Path(name)
    if (any(part.lower() in PRIVATE_NAMES or part.startswith("._") for part in path.parts)
            or path.suffix.lower() in PRIVATE_SUFFIXES
            or path.name.lower().startswith(("test_", ".env."))
            or path.name.lower().endswith(("_test.go", ".test.py", ".spec.js"))):
        raise ValueError(f"non-production file: {name}")


def check_content(src, name, digest=None):
    header = src.read(20)
    if header.startswith(b"\x7fELF") and (header[4:6] != b"\x02\x01" or header[18:20] != b"\xb7\x00"):
        raise ValueError(f"unexpected ELF architecture: {name}")
    previous = b""
    block = header
    while block:
        if digest is not None:
            digest.update(block)
        combined = previous + block
        if PRIVATE_CONTENT.search(combined):
            raise ValueError(f"credential-like content in {name}")
        previous = combined[-256:]
        block = src.read(1024 * 1024)


def file_hash(path, check=False):
    digest = hashlib.sha256()
    with path.open("rb") as src:
        if check:
            check_content(src, path, digest)
        else:
            for block in iter(lambda: src.read(1024 * 1024), b""):
                digest.update(block)
    return digest.hexdigest()


def package_members(root):
    if (root / "version").exists():
        raise ValueError("Linux releases must be staged on a case-sensitive filesystem (VERSION != version)")
    required = PROJECT_FILES | {"runtime/bin/python3", "runtime/bin/openssl",
                                "runtime/python-packages/doc2docx/__init__.py",
                                "runtime/python/lib/python3.11/venv/__main__.py",
                                "runtime/python-packages/docx/__init__.py",
                                "runtime/python-packages/ppt2pptx/__init__.py"}
    for removed in ("runtime/office", "runtime/fonts", "runtime/bin/soffice",
                    "runtime/ocr", "runtime/bin/tesseract"):
        if (root / removed).exists():
            raise ValueError(f"unexpected dependency in the lightweight production package: {removed}")
    for rel in required:
        if not (root / rel).is_file():
            raise ValueError(f"missing release file: {rel}")
    config = (root / "deploy/service.env.example").read_text().splitlines()
    fields = dict(line.split("=", 1) for line in config if line and not line.startswith("#"))
    site_values = {"AUDIT_MYSQL_DSN", "AUDIT_TLS_KEY", "AUDIT_TLS_CERT"}
    if any(fields.get(key) != "" for key in site_values) or any(
        key in fields for key in ("AUDIT_ADMIN_PASSWORD", "AUDIT_MASTER_KEY", "AUDIT_GATEWAY_ORIGINS")
    ):
        raise ValueError("unexpected database credentials, gateway or website TLS settings")
    directory = urlsplit(fields["LDAP_URL"])
    if (directory.scheme != "ldaps" or not directory.hostname or directory.username is not None
            or directory.password is not None or directory.path or directory.query or directory.fragment
            or fields.get("LDAP_START_TLS") != "false" or not fields.get("LDAP_BASE_DN")
            or fields.get("LDAP_BIND_FORMAT", "").count("{username}") != 1
            or not os.path.isabs(fields.get("LDAP_CA_FILE", ""))):
        raise ValueError("incomplete or unsafe site directory defaults")
    if [line for line in config if line.startswith("LDAP_TLS_ALLOW_LEGACY_SIGNATURES=")] != [
        "LDAP_TLS_ALLOW_LEGACY_SIGNATURES=false"
    ]:
        raise ValueError("incorrect default directory TLS configuration")
    permitted = {"app", "runtime", "licenses", "database", "deploy", "install.sh",
                 "VERSION", "部署手册.md", "SHA256SUMS"}
    if set(p.name for p in root.iterdir()) - permitted:
        raise ValueError("unexpected top-level release content")

    members = []
    checksums = []
    cached = {}
    for path in sorted(root.rglob("*")):
        rel = path.relative_to(root).as_posix()
        if rel == "SHA256SUMS":
            continue
        check_name(rel)
        if any(c in rel for c in "\n\r\\"):
            raise ValueError(f"unsupported release filename: {rel!r}")
        if path.is_symlink():
            target = path.resolve(strict=True)
            if root not in (target, *target.parents) or os.path.isabs(os.readlink(path)):
                raise ValueError(f"non-relocatable link: {rel}")
        if path.is_file():
            if not rel.startswith(("runtime/", "licenses/")) and rel not in PROJECT_FILES:
                raise ValueError(f"file outside project allowlist: {rel}")
            st = path.stat()
            key = (st.st_dev, st.st_ino)
            if key not in cached:
                cached[key] = file_hash(path, check=True)
                if zipfile.is_zipfile(path):
                    raise ValueError(f"unexpected embedded archive: {rel}")
            checksums.append(f"{cached[key]}  {rel}\n")
        elif not path.is_dir():
            raise ValueError(f"unsupported file type: {rel}")
        members.append(path)
    manifest = root / "SHA256SUMS"
    manifest.write_text("".join(checksums), encoding="utf-8")
    members.append(manifest)
    return members


def write_archive(root, output):
    version = (root / "VERSION").read_text().strip()
    release_time = int((root / "VERSION").stat().st_mtime)
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]*", version):
        raise ValueError("invalid VERSION")
    base = f"material-audit-kylin-v10-aarch64-{version}"
    artifact = output / (base + ".tar.gz")
    database = root / "database"
    script = Path(__file__).with_name("first-install.sql.in").read_text(encoding="utf-8")
    for marker, name in (("-- @CREATE_DATABASE@", "create-database.sql"), ("-- @INIT_TABLES@", "init.sql")):
        script = script.replace(marker, (database / name).read_text(encoding="utf-8").rstrip())
    (database / "first-install.sql").write_text(script, encoding="utf-8")
    members = package_members(root)
    output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output) as tmp:
        archive = Path(tmp) / artifact.name
        with archive.open("wb") as dst, gzip.GzipFile(filename="", fileobj=dst, mode="wb", mtime=release_time, compresslevel=5) as zipped:
            with tarfile.open(fileobj=zipped, mode="w|", format=tarfile.PAX_FORMAT) as tar:
                for path in [root, *members]:
                    entry = tar.gettarinfo(str(path), arcname=str(Path(base) / path.relative_to(root)))
                    entry.uid = entry.gid = 0
                    entry.mtime = release_time
                    entry.uname = entry.gname = ""
                    entry.mode = 0o755 if entry.isdir() or path.stat().st_mode & stat.S_IXUSR else 0o644
                    if entry.isfile():
                        with path.open("rb") as src:
                            tar.addfile(entry, src)
                    else:
                        tar.addfile(entry)
        checksum = file_hash(archive)
        receipt = Path(tmp) / (artifact.name + ".sha256")
        receipt.write_text(f"{checksum}  {artifact.name}\n", encoding="ascii")
        archive.replace(artifact)
        receipt.replace(output / receipt.name)
    print(f"{artifact}\n{checksum}  {artifact.stat().st_size} bytes")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("payload", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    write_archive(args.payload.resolve(), args.output.resolve())

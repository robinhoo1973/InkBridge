#!/usr/bin/env python3
"""Build .deb and .rpm packages from an unpacked Go release directory."""

from __future__ import annotations

import argparse
import os
import shutil
import subprocess
import tempfile
from pathlib import Path

RPM_ARCH = {"amd64": "x86_64", "arm64": "aarch64"}
DESKTOP = "packaging/inkbridge.desktop"
ICON = "assets/inkbridge.png"


def postinst_script(docs: Path) -> str:
    return (docs / "packaging/inkbridge.postinst").read_text(encoding="utf-8")


def stage(root: Path, dist: Path, version: str, build: int, docs: Path) -> None:
    root.chmod(0o755)
    lib = root / "usr/lib/inkbridge"
    lib.mkdir(parents=True)
    for name in ("inkbridge", "inkbridge-gui"):
        src = dist / name
        if not src.is_file():
            raise SystemExit(f"missing binary: {src}")
        dst = lib / name
        shutil.copy2(src, dst)
        dst.chmod(0o755)
    info = dist / "build-info.json"
    if info.is_file():
        dst = lib / "build-info.json"
        shutil.copy2(info, dst)
        dst.chmod(0o644)
    for name in ("README.md", "LICENSE"):
        src = docs / name
        if src.is_file():
            dst = lib / name
            shutil.copy2(src, dst)
            dst.chmod(0o644)
    bindir = root / "usr/bin"
    bindir.mkdir(parents=True)
    os.symlink("../lib/inkbridge/inkbridge", bindir / "inkbridge")
    apps = root / "usr/share/applications"
    apps.mkdir(parents=True)
    shutil.copy2(docs / DESKTOP, apps / "inkbridge.desktop")
    (apps / "inkbridge.desktop").chmod(0o644)
    icon = root / "usr/share/icons/hicolor/512x512/apps"
    icon.mkdir(parents=True)
    shutil.copy2(docs / ICON, icon / "inkbridge.png")
    (icon / "inkbridge.png").chmod(0o644)
    doc = root / "usr/share/doc/inkbridge"
    doc.mkdir(parents=True)
    (doc / "copyright").write_text(
        "InkBridge\nCopyright (c) Robin Hoo\nMIT License\n", encoding="utf-8"
    )


def deb(root: Path, out: Path, version: str, build: int, arch: str, docs: Path) -> Path:
    control = root / "DEBIAN"
    control.mkdir(parents=True)
    postinst = control / "postinst"
    postinst.write_text(postinst_script(docs), encoding="utf-8")
    postinst.chmod(0o755)
    (control / "control").write_text(
        f"""Package: inkbridge
Version: {version}-r{build}
Section: utils
Priority: optional
Architecture: {arch}
Depends: libgl1, libx11-6, libwayland-client0, libxkbcommon0
Maintainer: InkBridge <noreply@github.com>
Homepage: https://github.com/robinhoo1973/InkBridge
Description: Kindle and WeRead sync tool
 EPUB/AZW3 sync, native KF8 conversion, Kindle notes export and WeRead upload.
""",
        encoding="utf-8",
    )
    target = out / f"inkbridge_{version}-r{build}_linux_{arch}.deb"
    subprocess.run(["dpkg-deb", "--build", "--root-owner-group", str(root), str(target)], check=True)
    return target


def rpm(root: Path, out: Path, version: str, build: int, arch: str, docs: Path) -> Path:
    rpm_arch = RPM_ARCH[arch]
    top = Path(tempfile.mkdtemp(prefix="inkbridge-rpm-"))
    try:
        for name in ("BUILD", "BUILDROOT", "RPMS", "SOURCES", "SPECS", "SRPMS"):
            (top / name).mkdir()
        shutil.copytree(root, top / "SOURCES/root", symlinks=True)
        spec = top / "SPECS/inkbridge.spec"
        postinst = postinst_script(docs).replace("%", "%%")
        spec.write_text(
            f"""%global debug_package %{{nil}}
Name: inkbridge
Version: {version}
Release: r{build}
Summary: Kindle and WeRead sync tool
License: MIT
URL: https://github.com/robinhoo1973/InkBridge
BuildArch: {rpm_arch}
%description
EPUB/AZW3 sync, native KF8 conversion, Kindle notes export and WeRead upload.
%install
cp -a %{{_sourcedir}}/root/. %{{buildroot}}/
%post
{postinst}
%files
/usr/bin/inkbridge
/usr/lib/inkbridge
/usr/share/applications/inkbridge.desktop
/usr/share/icons/hicolor/512x512/apps/inkbridge.png
/usr/share/doc/inkbridge/copyright
""",
            encoding="utf-8",
        )
        subprocess.run(
            ["rpmbuild", "-bb", "--target", rpm_arch, "--define", f"_topdir {top}", str(spec)],
            check=True,
        )
        built = next((top / "RPMS" / rpm_arch).glob("inkbridge-*.rpm"))
        target = out / f"inkbridge_{version}-r{build}_linux_{arch}.rpm"
        shutil.copy2(built, target)
        return target
    finally:
        shutil.rmtree(top, ignore_errors=True)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--dist", required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--build", required=True, type=int)
    parser.add_argument("--arch", required=True, choices=sorted(RPM_ARCH))
    parser.add_argument("--output", default="dist")
    parser.add_argument("--docs-root", default=".")
    args = parser.parse_args()
    dist = Path(args.dist).resolve()
    out = Path(args.output).resolve()
    out.mkdir(parents=True, exist_ok=True)
    root = Path(tempfile.mkdtemp(prefix="inkbridge-stage-"))
    try:
        docs = Path(args.docs_root).resolve()
        stage(root, dist, args.version, args.build, docs)
        print(rpm(root, out, args.version, args.build, args.arch, docs).name)
        print(deb(root, out, args.version, args.build, args.arch, docs).name)
    finally:
        shutil.rmtree(root, ignore_errors=True)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

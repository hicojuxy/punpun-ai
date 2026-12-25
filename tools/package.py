"""Make a portable distribution without shipping models, user profiles or inference engines."""

import platform
import plistlib
import shutil
import subprocess
from pathlib import Path
import sys
import zipfile

binary = Path(sys.argv[1])
tag = sys.argv[2]
out = Path("dist")
out.mkdir(exist_ok=True)
assets = [Path("LICENSE"), Path("README.md"), Path("NOTICE.md")]
modules = subprocess.check_output(
    [
        "go",
        "list",
        "-tags",
        "desktop,production,webkit2_41",
        "-deps",
        "-f",
        "{{with .Module}}{{if not .Main}}{{.Path}}|{{.Dir}}{{end}}{{end}}",
        ".",
    ],
    text=True,
).splitlines()
licenses = [
    Path(
        subprocess.check_output(["go", "env", "GOROOT"], text=True).strip(), "LICENSE"
    ).read_text(encoding="utf8")
]
for line in sorted(set(modules)):
    if "|" not in line:
        continue
    name, folder = line.split("|", 1)
    for f in sorted(Path(folder).iterdir()):
        if f.is_file() and f.name.upper().startswith(("LICENSE", "COPYING", "NOTICE")):
            licenses.append(
                name + "\n" + f.read_text(encoding="utf8", errors="replace")
            )
notice = out / "THIRD-PARTY.txt"
notice.write_text("\n\n".join(licenses), encoding="utf8")

if platform.system() == "Darwin":
    app = out / "Punpun AI.app"
    contents = app / "Contents"
    (contents / "MacOS").mkdir(parents=True, exist_ok=True)
    shutil.copy2(binary, contents / "MacOS" / "PunpunAI")
    with (contents / "Info.plist").open("wb") as f:
        plistlib.dump(
            dict(
                CFBundleName="Punpun AI",
                CFBundleDisplayName="Punpun AI",
                CFBundleExecutable="PunpunAI",
                CFBundleIdentifier="ai.punpun.desktop",
                CFBundleVersion="1",
                CFBundleShortVersionString="0.1.0",
                CFBundlePackageType="APPL",
                NSHighResolutionCapable=True,
                LSMinimumSystemVersion="12.0",
            ),
            f,
        )
    subprocess.run(["codesign", "--force", "--sign", "-", str(app)], check=True)
    subprocess.run(["codesign", "--verify", "--strict", str(app)], check=True)
    with zipfile.ZipFile(out / f"PunpunAI-{tag}.zip", "w", zipfile.ZIP_DEFLATED) as z:
        for f in app.rglob("*"):
            if f.is_file():
                z.write(f, f.relative_to(out))
        for f in assets:
            z.write(f)
        z.write(notice, notice.name)
else:
    with zipfile.ZipFile(out / f"PunpunAI-{tag}.zip", "w", zipfile.ZIP_DEFLATED) as z:
        for f in [binary, *assets]:
            z.write(f)
        z.write(notice, notice.name)

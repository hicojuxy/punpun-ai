"""Run in a disposable runner. The CPU probe and the optional GPU probe are separate."""

import hashlib
import json
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tempfile
import urllib.request

# Reuse the exact same checksums as the one-click install dialog.
import re

src = Path("install.go").read_text()
model_url = re.search(r'const testModel = "([^"]+)"', src)[1]
model_sha = re.search(r'const testDigest = "(\w+)"', src)[1]
base = re.search(r'const releaseBase = "([^"]+)"', src)[1]
system = {"Windows": "windows", "Darwin": "darwin", "Linux": "linux"}[platform.system()]
arch = "arm64" if platform.machine().lower() in ("aarch64", "arm64") else "amd64"
app = Path(sys.argv[1]).resolve()
reports = Path("reports")
reports.mkdir(exist_ok=True)


def download(url, sha, file):
    for attempt in range(3):
        try:
            with urllib.request.urlopen(url, timeout=120) as r, file.open("wb") as dest:
                shutil.copyfileobj(r, dest)
            if hashlib.sha256(file.read_bytes()).hexdigest() != sha:
                raise ValueError("download digest mismatch")
            return
        except Exception:
            if attempt == 2:
                raise


def check_gui():
    marker = reports / "ui.txt"
    if marker.exists():
        marker.unlink()
    cmd = [str(app), "--ui-smoke", str(marker.resolve())]
    if system == "linux":
        cmd = ["xvfb-run", "-a", *cmd]
    subprocess.run(cmd, check=True, timeout=60)
    assert marker.read_text() == "ready " + system + "/" + arch


def probe(engine, model, backend):
    report = reports / (backend + ".json")
    cmd = [
        app,
        "--probe",
        "--server",
        engine,
        "--model",
        model,
        "--device",
        backend,
        "--report",
        report.resolve(),
    ]
    subprocess.run(cmd, check=True, timeout=180)
    result = json.loads(report.read_bytes())
    assert result["Tokens"] > 0 and result["OS"] == system and result["Arch"] == arch
    print(result, flush=True)


def test_backend():
    with tempfile.TemporaryDirectory() as td:
        root = Path(td)
        key = system + "/" + arch + "/gpu"
        file, sha = re.search(
            '"' + key + r'":\s*\{"([^"]+)",\s*"(\w+)"\}', src
        ).groups()
        asset = root / file
        download(base + file, sha, asset)
        subprocess.run(["tar", "-xf", asset, "-C", root], check=True)
        engine = next(
            root.rglob("llama-server.exe" if system == "windows" else "llama-server")
        )
        model = root / "sample.gguf"
        download(model_url, model_sha, model)
        probe(engine, model, "cpu")
        d = subprocess.run(
            [engine, "--list-devices"], capture_output=True, text=True, timeout=25
        )
        d.check_returncode()
        print("Runner device inventory:", (d.stdout + d.stderr)[-900:], flush=True)
        devices = re.findall(
            r"^\s*((?:Metal|MTL|Vulkan|CUDA|ROCm|SYCL)\d+):", d.stdout + d.stderr, re.M
        )
        (reports / "devices.json").write_text(json.dumps(devices))
        if not devices:
            print("No exposed GPU. CPU-only validation.", flush=True)
        for device in devices:
            probe(engine, model, device)


if __name__ == "__main__":
    test_backend()
    check_gui()

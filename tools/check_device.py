"""Manually check any available llama.cpp device. No external packages or uploads."""

import argparse
import json
from pathlib import Path
import re
import subprocess
import tempfile
import statistics


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--app", type=Path, required=True, help="PunpunAI executable")
    p.add_argument("--server", type=Path, required=True, help="llama-server executable")
    p.add_argument("--model", type=Path, required=True, help="local instruct GGUF")
    p.add_argument("--device", help="one of the IDs from --list-devices, or cpu")
    p.add_argument("--out", type=Path, default=Path("device-check.json"))
    p.add_argument("--repeat", type=int, default=1)
    args = p.parse_args()
    program = args.app.resolve()
    server = args.server.resolve()
    model = args.model.resolve()
    if args.repeat < 1:
        p.error("--repeat must be positive")
    command = subprocess.run(
        [server, "--list-devices"],
        capture_output=True,
        text=True,
        timeout=60,
        check=True,
    )
    ids = re.findall(
        r"^\s*((?:Metal|MTL|CUDA|Vulkan|ROCm|SYCL|HIP|MUSA)\d+):",
        command.stdout + command.stderr,
        re.M,
    )
    selected = [args.device] if args.device else ["cpu"] + ids
    if args.device and args.device not in ["cpu"] + ids:
        p.error("No such device. Available: " + ", ".join(["cpu"] + ids))
    rows = []
    with tempfile.TemporaryDirectory() as scratch:
        for device in selected:
            samples = []
            for i in range(args.repeat):
                out = Path(scratch) / f"{device}-{i}.json"
                try:
                    run = subprocess.run(
                        [
                            program,
                            "--probe",
                            "--server",
                            server,
                            "--model",
                            model,
                            "--device",
                            device,
                            "--ctx",
                            "4096",
                            "--report",
                            out,
                        ],
                        timeout=340,
                    )
                    if run.returncode or not out.exists():
                        raise RuntimeError("No report")
                    data = json.loads(out.read_bytes())
                    data = {
                        k: data[k]
                        for k in (
                            "OS",
                            "Arch",
                            "Provider",
                            "Backend",
                            "Device",
                            "Offloaded",
                            "Layers",
                            "Tokens",
                            "FirstMS",
                            "DurationMS",
                        )
                    }
                    if device != "cpu" and (
                        data["Offloaded"] < 1 or device not in data["Device"]
                    ):
                        raise RuntimeError("No confirmed offload")
                    samples.append(data)
                except (
                    subprocess.TimeoutExpired,
                    OSError,
                    RuntimeError,
                    ValueError,
                    KeyError,
                ):
                    print(device, "failed or timed out")
                    break
            success = len(samples) == args.repeat
            rows.append({"device": device, "verified": success, "samples": samples})
            if success:
                print(
                    device,
                    "pass",
                    statistics.median(s["DurationMS"] for s in samples),
                    "ms",
                )
    args.out.write_text(
        json.dumps(rows, ensure_ascii=False, indent=2), encoding="utf-8"
    )
    if not all(row["verified"] for row in rows):
        raise SystemExit(1)


if __name__ == "__main__":
    main()

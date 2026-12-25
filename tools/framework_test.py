"""Run one tiny public instruct model. Never access user data or upload generated text."""

from pathlib import Path
import sys
import json
import platform
import os
import time
from importlib.metadata import version
from huggingface_hub import snapshot_download


def main(engine):
    model = snapshot_download(
        "HuggingFaceTB/SmolLM2-135M-Instruct",
        revision="12fd25f77366fa6b3b4b768ec3050bf629380bac",
        allow_patterns=["*.json", "*.txt", "model.safetensors"],
        ignore_patterns=["onnx/*"],
    )
    sample = "A small robot in a library"
    device = "cpu"
    if engine == "mlx":
        import mlx.core as mx
        from mlx_lm import load, generate

        if not mx.metal.is_available():
            mx.set_default_device(mx.cpu)
        model_obj, tok = load(model)
        device = str(mx.default_device())
        name = "mlx-lm"

        def do():
            return generate(model_obj, tok, prompt=sample, max_tokens=32, verbose=False)
    elif engine == "vllm":
        from vllm import LLM, SamplingParams

        name = "vllm"
        llm = LLM(
            model=model,
            tokenizer=model,
            dtype="float32",
            max_model_len=512,
            enforce_eager=True,
            max_num_seqs=1,
            trust_remote_code=False,
        )

        def do():
            return (
                llm.generate([sample], SamplingParams(max_tokens=32, temperature=0))[0]
                .outputs[0]
                .text
            )
    else:
        raise ValueError(engine)
    out = do()
    start = time.perf_counter()
    out = do()
    if not out.strip():
        raise RuntimeError("no text")
    result = dict(
        engine=name,
        version=version(name),
        model="SmolLM2-135M-Instruct",
        device=device,
        platform=platform.system(),
        arch=platform.machine(),
        duration_s=round(time.perf_counter() - start, 4),
        visible_chars=len(out),
    )
    print("RESULT", result)
    Path(engine + ".json").write_text(json.dumps(result, indent=2))


if __name__ == "__main__":
    main(sys.argv[1])

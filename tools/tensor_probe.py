"""Usage: python tools/tensor_probe.py onnx|cpu|cuda [local snapshot folder]"""

import sys, time, json, statistics
from pathlib import Path

prompt = "A small robot in a library"
if len(sys.argv) < 2 or sys.argv[1] not in ("onnx", "cpu", "cuda"):
    raise SystemExit(__doc__)
mode = sys.argv[1]
root = Path(sys.argv[2]) if len(sys.argv) > 2 else Path("smol")
Path("reports").mkdir(exist_ok=True)


def save(backend, times, output, ver):
    d = {
        "backend": backend,
        "version": ver,
        "model": "SmolLM2-135M-Instruct",
        "prompt": prompt,
        "generated_tokens": 32,
        "seconds": times[1:],
        "median_tok_s": round(32 / statistics.median(times[1:]), 2),
    }
    print(d, output[:45])
    Path("reports/" + backend + ".json").write_text(json.dumps(d, indent=2))


if mode == "onnx":
    import numpy as np, onnxruntime as ort
    from tokenizers import Tokenizer

    tok = Tokenizer.from_file(str(root / "tokenizer.json"))
    if hasattr(tok, "compile"):
        tok = tok.compile()
    opt = ort.SessionOptions()
    opt.intra_op_num_threads = 6
    session = ort.InferenceSession(
        str(root / "model_int8.onnx"), opt, providers=["CPUExecutionProvider"]
    )
    names = [x.name for x in session.get_inputs()[3:]]
    times = []
    for i in range(4):
        ids = np.array([tok.encode(prompt).ids], dtype=np.int64)
        kv = {k: np.zeros((1, 3, 0, 64), dtype=np.float32) for k in names}
        tot = 0
        out = []
        start = time.perf_counter()
        for t in range(32):
            n = ids.shape[1]
            x = session.run(
                None,
                dict(
                    input_ids=ids,
                    attention_mask=np.ones((1, tot + n), dtype=np.int64),
                    position_ids=np.arange(tot, tot + n, dtype=np.int64)[None],
                    **kv,
                ),
            )
            ids = np.array([[np.argmax(x[0][0, -1])]], dtype=np.int64)
            out.append(int(ids[0, 0]))
            tot += n
            kv = dict(zip(names, x[1:]))
        times.append(round(time.perf_counter() - start, 4))
    save("onnx-int8-cpu", times, tok.decode(out), ort.__version__)
else:
    import torch, transformers
    from transformers import AutoModelForCausalLM, AutoTokenizer

    torch.set_num_threads(8)
    tok = AutoTokenizer.from_pretrained(root, local_files_only=True)
    device = "cuda" if mode == "cuda" else "cpu"
    m = (
        AutoModelForCausalLM.from_pretrained(
            root,
            local_files_only=True,
            dtype=torch.float16 if mode == "cuda" else torch.float32,
        )
        .to(device)
        .eval()
    )
    x = tok(prompt, return_tensors="pt").to(device)
    times = []
    with torch.inference_mode():
        for i in range(4):
            start = time.perf_counter()
            out = m.generate(
                **x,
                min_new_tokens=32,
                max_new_tokens=32,
                do_sample=False,
                pad_token_id=tok.eos_token_id,
            )
            if mode == "cuda":
                torch.cuda.synchronize()
            times.append(round(time.perf_counter() - start, 4))
    save(
        "transformers-" + device,
        times,
        tok.decode(out[0].tolist()),
        transformers.__version__,
    )

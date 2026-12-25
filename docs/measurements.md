# 本地推理对照记录

## Qwen4 35B 本机检查

[Windows 探测记录](runs/qwen4-probe.json)来自本地 Qwen4-35B-A3B 衍生版 Q4_K_M。RTX 5070 Ti 16 GB，8K 窗口，16 个线程，前 26 层的专家权重放 CPU，KV 缓存 Q8_0。程序接收了 27 个输出 token，首个可见片段耗时 5.67 秒，请求共用时 10.17 秒。

这是一次冷请求的功能检查，不含模型加载时间。引擎报告 41/41 层卸载，专家权重仍然有一部分在 CPU 上。系统内存紧张时，第一次尝试曾被中止，待内存释放后重试成功。公开版本只提供客户端和参数设置，不分发这份模型。

## 同一个 GGUF，经由五条路径生成中文

Windows 11，i9-14900KS，RTX 5070 Ti 16 GB。使用同一份 [Qwen3.5-2B-Instruct 系列 GGUF](https://huggingface.co/unsloth/Qwen3.5-2B-GGUF)，文件名 Qwen3.5-2B-Q4_K_M.gguf。实验固定 4,096 token 窗口、温度 0、输出上限 64 token，重复发送同一条提示词，预热一轮后记录三轮。每次确认正文非空，计时从发送本机请求到最后一个事件为止。

> 请给一位第一次使用本地模型的用户介绍如何整理笔记。用中文，列出五条具体做法，每条附一个例子。

| 引擎或接口 | 设备 | 首段正文 ms | 完整请求 s | 端到端 token/s |
| --- | --- | ---: | ---: | ---: |
| [llama.cpp b12973](runs/cuda.json) | NVIDIA CUDA | 17.1 | 0.2162 | 295.96 |
| [llama.cpp b12973](runs/vulkan.json) | NVIDIA Vulkan | 19.8 | 0.2500 | 255.96 |
| [llama.cpp b12973](runs/cpu.json) | CPU，8 线程 | 36.4 | 1.2778 | 50.09 |
| [Ollama 0.40.26](runs/ollama.json) | NVIDIA CUDA | 24.2 | 0.2247 | 284.87 |
| [LM Studio llmster 0.1.6-1](runs/studio.json) | NVIDIA，GPU 最大卸载 | 81.9 | 0.4087 | 156.58 |

这组样本适合检查某条路径能否正常工作。服务端提示词模板、缓存、计算线程和桌面负载都可能不同。首轮需要的初始化时间另保存在每份 JSON 的 warmup 字段，表中数字是三次热请求的中位数。不能拿它们预测 35B 模型的速度。

llama.cpp 三组显式指定设备。日志分别确认 CUDA 和 Vulkan 都把 25/25 层加载到同一张 NVIDIA 卡，CPU 为 0/25 层。测试没有把 Vulkan 成绩归到 AMD 或 Intel 名下。任何一台机器都可用 [设备验证脚本](../tools/check_device.py) 单独记录结果。

### 调试时碰到的两个问题

**用完了输出额度却没显示一个字。** Ollama 和 LM Studio 的兼容接口都曾在 64 个 token 内只给出推理片段。客户端对 Ollama 改用原生流式聊天和 `think: false`，对 LM Studio 使用 `reasoning_effort: none`。测试只把可见正文算作成功。两种服务的模型列表仍通过 `/v1/models` 获取。

**冷启动很容易误导人。** Vulkan 第一个请求用了 5.79 秒，后续三次约 0.25 秒。LM Studio 的 CPU 加载试验停在 98%，手动中止后，改用 GPU 成功加载并生成。该 CPU 尝试没有被记作通过。

## 其他本地部署方式

用 [SmolLM2-135M-Instruct](https://huggingface.co/HuggingFaceTB/SmolLM2-135M-Instruct) 测试了以下独立运行时。输入为 “A small robot in a library”。同名模型在不同框架里的精度和格式不同。

| 方案 | 运行环境 | 结果 |
| --- | --- | --- |
| [Transformers + PyTorch](runs/transformers-cpu.json) | Windows / CPU，FP32 | 成功生成 32 token |
| [Transformers + PyTorch](runs/transformers-cuda.json) | Windows / CUDA，FP16 | 成功生成 32 token |
| [ONNX Runtime](runs/onnx-int8-cpu.json) | Windows / CPU，INT8 | 成功生成 32 token |
| [vLLM 0.35.0](https://github.com/hicojuxy/punpun-ai/actions/runs/51691402711) | Linux x64 / CPU | 预热后再次生成，返回 155 个可见字符 |
| [MLX LM 0.32.2](https://github.com/hicojuxy/punpun-ai/actions/runs/51691402711) | macOS ARM64 / MLX GPU | 默认设备为 GPU，返回 155 个可见字符 |

Windows 框架测试期间还有其他推理进程在运行，记录仅用于确认可用性。vLLM 与 MLX 使用各自的 Python API，见 [工作流脚本](../tools/framework_test.py)。这不能证明各版本的 HTTP 兼容接口都已通过桌面联调。SGLang、ROCm、Intel Arc 和核显仍需对应环境验证。

## 在另一台显卡上复测

准备本地可用的 llama-server 和一个小型对话 GGUF。先使用客户端“检测设备”，选择明确的设备 ID。也可克隆仓库并运行以下命令，路径由本机使用者自行指定。

```sh
python tools/check_device.py --app ./PunpunAI --server ./llama-server --model ./model.gguf --device Vulkan0 --repeat 3
```

省略 `--device` 会依次验证 CPU 和已发现的设备。每轮使用一个新进程，生成长度以实际报告为准。结果写入当前目录的 device-check.json。脚本不会上传文件，分享前请检查设备名称。

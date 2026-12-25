# Punpun AI · 胖胖 AI

一个本地推理桌面客户端。用一个窗口加载 GGUF 模型、连接本机模型服务、流式对话，并比较同一任务的首字时间和端到端速度。

**[下载桌面版](https://github.com/hicojuxy/punpun-ai/releases/latest)** · [部署实测与原始数据](docs/measurements.md) · [四平台构建记录](https://github.com/hicojuxy/punpun-ai/actions/workflows/platforms.yml)

![Punpun AI 的模型连接与运行参数界面](docs/preview.png)

## 使用

1. 从 Releases 选择对应系统与架构的压缩包。Windows 需要 WebView2，Linux 构建使用 Ubuntu 24.04、GTK 3 和 WebKitGTK 4.1，Mac 提供 Intel 与 Apple Silicon 两个原生版本。测试版没有商业代码签名或 Apple 公证。
2. 在“模型与服务”中选择本地模型。浏览已安装的 llama-server 与 GGUF 文件，或点击安装引擎和下载测试模型。下载来自上游，客户端校验 SHA-256。Linux 与 Windows 默认提供 Vulkan 版本，可以在计算设备中选择仅 CPU 后安装 CPU 版本。Mac 使用原生引擎。首次下载需要联网和系统 tar。
3. 点“检测设备”，选择引擎实际识别到的设备，加载模型。测试模型很小，建议用英文短句验证流程。正式使用时请选择适配电脑内存与显存的模型。
4. 已经使用 Ollama、LM Studio 等服务时，选择对应入口，读取模型后连接。只接受本机回环地址。需要密钥时通过 PUNPUN_API_KEY 环境变量提供，仅传给本机外部服务。
5. “性能测试”先预热一轮，再生成三轮。服务端未提供 token 数时不估算速度。对话只保存在当前窗口内存中，退出后不保留。文件选择会保存到系统用户配置目录。

## 开发

Go 1.27 和 Wails v2。前端使用嵌入式 HTML、CSS 与 JavaScript。Linux 需安装 libgtk-3-dev 与 libwebkit2gtk-4.1-dev；macOS 需要 Xcode 命令行工具。

```sh
go test -tags desktop,production,webkit2_41 ./...
go build -trimpath -tags desktop,production,webkit2_41 -o PunpunAI .
```

## 验证设备

```sh
./PunpunAI --devices --server /path/to/llama-server
./PunpunAI --probe --server /path/to/llama-server --model model.gguf --device cpu --report cpu.json
./PunpunAI --probe --provider ollama --url http://127.0.0.1:11434 --id MODEL_ID --report ollama.json
```

把 cpu 替换为设备列表中的实际名称，例如 Vulkan0、CUDA0。显式指定 GPU 时，只有引擎日志确认对应设备加载了模型层且生成了可见回复才视为成功。报告仅保留平台、设备及计时信息，分享前仍请自行查看。

原生窗口、CPU 推理和具体显卡加速分别验证。请根据实际设备选择引擎。若需要 NVIDIA CUDA 加速，手动选择已安装且驱动匹配的 CUDA 版 llama-server。AMD 或 Intel 可先试 Vulkan，是否能加速必须看实际识别与卸载结果。小模型探测成功不保证大模型能装进内存。

当前为文字对话预览版。暂不提供手机端、图像生成、语音、云端账户或完整模型商店。扩展服务入口依赖服务端的模型列表和流式聊天接口。

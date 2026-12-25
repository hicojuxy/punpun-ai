package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	wr "github.com/wailsapp/wails/v2/pkg/runtime"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type packageSpec struct{ file, checksum string }

var engines = map[string]packageSpec{
	"windows/amd64/gpu": {"win-vulkan-x64.zip", "773341304d3cec928b746586ecc2d7d08a8a03e12dbaef13bc01b5353b1de87e"},
	"windows/amd64/cpu": {"win-cpu-x64.zip", "617e10f8d9ad0029660fa2507c330e2141f98fb29c8712af6f4e4af7a2b3785f"},
	"linux/amd64/gpu":   {"ubuntu-vulkan-x64.tar.gz", "aadbc4fdc0ea7fea4ed613768fa225f8fe2742b6d85c3cfb8363a8748b2297fa"},
	"linux/amd64/cpu":   {"ubuntu-x64.tar.gz", "ab43171d0d7abe93d89c5eb87f4e0979ed1f576a151e60ffda3562d6fd347b04"},
	"darwin/arm64/gpu":  {"macos-arm64.tar.gz", "532a020383a8f6a6431a5ea84bf8c65e5cfa8e6be6a89d1f6ef40d5a283b366e"},
	"darwin/amd64/gpu":  {"macos-x64.tar.gz", "2a80b40f2e5aab0fea20d3bd06e9ab3cae88188d15dcc2d5957609b08b2365b3"},
}

const testModel = "https://huggingface.co/bartowski/SmolLM2-135M-Instruct-GGUF/resolve/09816acd5d99df7be770d85ea30822623dab342c/SmolLM2-135M-Instruct-Q4_K_M.gguf"
const testDigest = "2e8040ceae7815abe0dcb3540b9995eaa1fa0d2ca9e797d0a635ae4433c68c2d"
const releaseBase = "https://github.com/ggml-org/llama.cpp/releases/download/b12973/llama-b12973-bin-"

func fetch(ctx context.Context, url, digest, to string, progress func(int64)) error {
	tmp, err := os.CreateTemp(filepath.Dir(to), "download-*.part")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return errors.New("下载失败，请检查网络或手动选择文件")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("下载失败 HTTP %d", res.StatusCode)
	}
	h := sha256.New()
	dest := io.MultiWriter(h, tmp)
	block := make([]byte, 128*1024)
	var length int64
	var last time.Time
	for {
		n, err := res.Body.Read(block)
		if n > 0 {
			length += int64(n)
			if length > 1<<30 {
				return errors.New("下载超过允许的大小")
			}
			if _, e := dest.Write(block[:n]); e != nil {
				return e
			}
			if time.Since(last) > 300*time.Millisecond {
				progress(length)
				last = time.Now()
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != digest {
		return errors.New("文件校验不通过，未安装")
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), to)
}
func engineFile(root string) (string, error) {
	var exe string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && (d.Name() == "llama-server" || d.Name() == "llama-server.exe") {
			exe = p
		}
		return nil
	})
	if err != nil || exe == "" {
		return "", errors.New("找不到已安装的推理程序")
	}
	return exe, nil
}
func setup(ctx context.Context, dir, kind string, notify func(int64)) (string, error) {
	if dir == "" {
		return "", errors.New("未找到数据目录")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if kind == "sample" {
		model := filepath.Join(dir, "SmolLM2-135M-Instruct-Q4_K_M.gguf")
		if validFile(model, "model") {
			return model, nil
		}
		return model, fetch(ctx, testModel, testDigest, model, notify)
	}
	if runtime.GOOS == "darwin" && kind == "cpu" {
		kind = "gpu"
	}
	spec, ok := engines[runtime.GOOS+"/"+runtime.GOARCH+"/"+kind]
	if !ok {
		return "", errors.New("此平台请手动选择 llama-server")
	}
	root := filepath.Join(dir, "b12973-"+kind)
	if p, e := engineFile(root); e == nil {
		return p, nil
	}
	tmp, e := os.MkdirTemp(dir, "install-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(tmp)
	archive := filepath.Join(tmp, spec.file)
	if e = fetch(ctx, releaseBase+spec.file, spec.checksum, archive, notify); e != nil {
		return "", e
	}
	sub := filepath.Join(tmp, "content")
	if e = os.Mkdir(sub, 0700); e != nil {
		return "", e
	}
	// Only extract pinned upstream releases after validating their full digest.
	tar := "tar"
	if runtime.GOOS == "windows" {
		tar = filepath.Join(os.Getenv("SystemRoot"), "System32", "tar.exe")
	}
	if e = command(tar, "-xf", archive, "-C", sub).Run(); e != nil {
		return "", errors.New("无法解压，请检查系统 tar 或手动选择引擎")
	}
	if _, e = engineFile(sub); e != nil {
		return "", e
	}
	if e = os.Rename(sub, root); e != nil {
		return "", e
	}
	return engineFile(root)
}

func (a *App) Install(kind string) (Files, error) {
	ctx, e := a.begin(20 * time.Minute)
	if e != nil {
		return Files{}, e
	}
	defer a.end()
	if a.State().Ready {
		return Files{}, errors.New("请先停止当前会话")
	}
	if !strings.Contains("|cpu|gpu|sample|", "|"+kind+"|") {
		return Files{}, errors.New("未知下载项")
	}
	file, e := setup(ctx, home(), kind, func(n int64) { wr.EventsEmit(a.ctx, "download", n) })
	if e != nil {
		return Files{}, e
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if kind == "sample" {
		a.files.Model = file
		a.files.Vision = ""
	} else {
		a.files.Engine = file
	}
	return a.files, a.remember()
}

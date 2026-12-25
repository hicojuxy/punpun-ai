package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	wr "github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed web/*
var assets embed.FS

type App struct {
	ctx     context.Context
	mu      sync.Mutex
	current *Service
	files   Files
	busy    bool
	cancel  context.CancelFunc
	smoke   string
	initial Config
}
type State struct {
	Files    Files
	OS       string
	Arch     string
	Busy     bool
	Ready    bool
	Active   Config
	Hardware Metrics
	Smoke    bool
	Initial  Config
}

func home() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "PunpunAI")
}

func defaults() Files {
	var f Files
	if home() != "" {
		if data, e := os.ReadFile(filepath.Join(home(), "files.json")); e == nil {
			_ = json.Unmarshal(data, &f)
		}
	}
	if f.Engine == "" {
		if path, err := exec.LookPath("llama-server"); err == nil {
			f.Engine = path
		}
	}
	if f.Engine == "" {
		f.Engine = os.Getenv("PUNPUN_SERVER")
	}
	if f.Model == "" {
		f.Model = os.Getenv("PUNPUN_GGUF")
	}
	return f
}
func (a *App) remember() error {
	dir := home()
	if dir == "" {
		return errors.New("没有可用的配置目录")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	b, _ := json.Marshal(a.files)
	return os.WriteFile(filepath.Join(dir, "files.json"), b, 0600)
}
func (a *App) State() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	state := State{Files: a.files, Ready: a.current.alive(), Busy: a.busy, OS: runtime.GOOS, Arch: runtime.GOARCH, Smoke: a.smoke != ""}
	state.Initial = a.initial
	if state.Ready {
		state.Hardware = a.current.metrics()
		state.Active = a.current.config
	}
	return state
}
func (a *App) UIReady() {
	if a.smoke != "" {
		_ = os.WriteFile(a.smoke, []byte("ready "+runtime.GOOS+"/"+runtime.GOARCH), 0600)
		go func() { time.Sleep(250 * time.Millisecond); wr.Quit(a.ctx) }()
	}
}
func (a *App) Choose(kind string) (Files, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy || a.current.alive() {
		return a.files, errors.New("先停止当前模型再更换文件")
	}
	if kind == "clearVision" {
		a.files.Vision = ""
		return a.files, a.remember()
	}
	if kind != "engine" && kind != "model" && kind != "vision" {
		return a.files, errors.New("未知文件类型")
	}
	opts := wr.OpenDialogOptions{Title: "选择 GGUF 模型", Filters: []wr.FileFilter{{DisplayName: "GGUF", Pattern: "*.gguf"}}}
	if kind == "engine" {
		opts.Title = "选择已安装的 llama-server"
		opts.Filters = nil
	}
	if kind == "vision" {
		opts.Title = "选择对应的 multimodal projector"
	}
	name, err := wr.OpenFileDialog(a.ctx, opts)
	if err != nil || name == "" {
		return a.files, err
	}
	if !validFile(name, kind) {
		return a.files, errors.New("请选择有效的文件，运行程序名称须为 llama-server 或 llama-server.exe")
	}
	switch kind {
	case "engine":
		a.files.Engine = name
	case "model":
		a.files.Model = name
		a.files.Vision = ""
	case "vision":
		a.files.Vision = name
	}
	return a.files, a.remember()
}
func devices(path string) ([]string, error) {
	if !validFile(path, "engine") {
		return nil, errors.New("请先选择推理引擎")
	}
	cmd := command(path, "--list-devices")
	cmd.Dir = filepath.Dir(path)
	var d diagnostic
	cmd.Stderr = &d
	cmd.Stdout = &d
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	timer := time.AfterFunc(25*time.Second, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	if err := cmd.Wait(); err != nil {
		return nil, errors.New("探测失败，请检查推理引擎与驱动")
	}
	lines := []string{}
	for _, line := range strings.Split(d.read(), "\n") {
		line = strings.TrimSpace(line)
		if k, _, ok := strings.Cut(line, ":"); ok && allowedBackend.MatchString(k) {
			lines = append(lines, line)
		}
	}
	return lines, nil
}
func (a *App) Devices() ([]string, error) { return devices(a.State().Files.Engine) }
func (a *App) Models(base string) ([]string, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 8*time.Second)
	defer cancel()
	return list(ctx, base)
}
func (a *App) begin(timeout time.Duration) (context.Context, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy {
		return nil, errors.New("请先完成当前操作")
	}
	ctx, cancel := context.WithTimeout(a.ctx, timeout)
	a.cancel = cancel
	a.busy = true
	return ctx, nil
}
func (a *App) end() { a.mu.Lock(); defer a.mu.Unlock(); a.busy = false; a.cancel(); a.cancel = nil }
func (a *App) Cancel() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
}
func (a *App) Stop() {
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
	}
	s := a.current
	a.current = nil
	a.mu.Unlock()
	if s != nil {
		s.stop()
	}
}
func (a *App) Start(c Config) (Metrics, error) {
	ctx, err := a.begin(4 * time.Minute)
	if err != nil {
		return Metrics{}, err
	}
	defer a.end()
	a.mu.Lock()
	old := a.current
	a.current = nil
	files := a.files
	a.mu.Unlock()
	if old != nil {
		old.stop()
	}
	s, err := start(ctx, c, files)
	if err != nil {
		return Metrics{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil {
		s.stop()
		return Metrics{}, ctx.Err()
	}
	a.current = s
	return s.metrics(), nil
}
func (a *App) Chat(messages []Line, n int, temp float64) (Metrics, error) {
	ctx, err := a.begin(10 * time.Minute)
	if err != nil {
		return Metrics{}, err
	}
	defer a.end()
	a.mu.Lock()
	s := a.current
	a.mu.Unlock()
	if !s.alive() {
		return Metrics{}, errors.New("请先连接模型")
	}
	return s.generate(ctx, messages, n, temp, func(t string) { wr.EventsEmit(a.ctx, "piece", t) })
}

func probe(c Config, f Files, output string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	s, err := start(ctx, c, f)
	if err != nil {
		return err
	}
	defer s.stop()
	prompts := []Line{{"user", "Write one short sentence about a lighthouse."}}
	m, err := s.generate(ctx, prompts, 48, 0, nil)
	if err != nil {
		return err
	}
	if c.Provider == "native" && c.Backend != "auto" && c.Backend != "cpu" && (m.Offloaded <= 0 || !strings.Contains(m.Device, c.Backend)) {
		return errors.New("GPU offload unconfirmed")
	}
	// Store only the counters, never the prompt, response, token or model path.
	m.Text = ""
	b, _ := json.MarshalIndent(m, "", "  ")
	if output != "" {
		return os.WriteFile(output, b, 0600)
	}
	fmt.Println(string(b))
	return nil
}

func run() error {
	check := flag.Bool("probe", false, "run one inference and report anonymous timings")
	detect := flag.Bool("devices", false, "enumerate llama.cpp accelerators")
	smoke := flag.String("ui-smoke", "", "write a renderer readiness marker and exit")
	out := flag.String("report", "", "JSON output for --probe")
	c := Config{}
	f := Files{}
	flag.StringVar(&c.Provider, "provider", "native", "native, ollama, studio, vllm, sglang, mlx or compatible")
	flag.StringVar(&c.Endpoint, "url", "", "local API base")
	flag.StringVar(&c.ModelID, "id", "", "service model id")
	flag.StringVar(&c.Backend, "device", "auto", "auto, cpu or exact llama.cpp device")
	flag.IntVar(&c.Context, "ctx", 8192, "context length")
	flag.IntVar(&c.Threads, "threads", 0, "threads, 0 for default")
	flag.IntVar(&c.Experts, "cpu-moe", 0, "CPU expert layers")
	flag.StringVar(&c.Cache, "kv", "f16", "f16, q8_0 or q4_0")
	flag.StringVar(&f.Engine, "server", os.Getenv("PUNPUN_SERVER"), "llama-server executable")
	flag.StringVar(&f.Model, "model", os.Getenv("PUNPUN_GGUF"), "GGUF file")
	flag.Parse()
	if f.Engine != "" {
		f.Engine, _ = filepath.Abs(f.Engine)
	}
	if f.Model != "" {
		f.Model, _ = filepath.Abs(f.Model)
	}
	if *detect {
		d, e := devices(f.Engine)
		if e != nil {
			return e
		}
		fmt.Println(strings.Join(d, "\n"))
		return nil
	}
	if *check {
		return probe(c, f, *out)
	}
	app := &App{smoke: *smoke, initial: c}
	app.initial.Endpoint = ""
	app.initial.ModelID = ""
	if *smoke == "" {
		app.files = defaults()
		if f.Model != "" {
			app.files.Model = f.Model
			app.files.Vision = ""
		}
		if f.Engine != "" {
			app.files.Engine = f.Engine
		}
	}
	static, _ := fs.Sub(assets, "web")
	return wails.Run(&options.App{Title: "Punpun AI", Width: 1240, Height: 844, MinWidth: 900, MinHeight: 680,
		StartHidden: *smoke != "", BackgroundColour: options.NewRGB(248, 249, 251),
		AssetServer: &assetserver.Options{Assets: static},
		OnStartup:   func(ctx context.Context) { app.ctx = ctx },
		OnShutdown:  func(ctx context.Context) { app.Stop() },
		Bind:        []interface{}{app}, Windows: &windows.Options{Theme: windows.Light},
	})
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

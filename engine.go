package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Config struct {
	Provider string
	Endpoint string
	ModelID  string
	Backend  string
	Context  int
	Cache    string
	Experts  int
	Threads  int
}
type Files struct {
	Engine string
	Model  string
	Vision string
}
type Line struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
type Metrics struct {
	OS         string
	Arch       string
	Provider   string
	Backend    string
	Device     string
	Offloaded  int
	Layers     int
	Tokens     int
	FirstMS    int64
	DurationMS int64
	Text       string `json:",omitempty"`
}
type Service struct {
	base, model, key string
	config           Config
	process          *exec.Cmd
	exit             chan struct{}
	capture          *diagnostic
}

var localClient = &http.Client{
	Transport:     &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, ResponseHeaderTimeout: 180 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func endpoint(raw string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Scheme != "http" || u.Port() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/v1") || u.RawPath != "" {
		return "", errors.New("请输入本机接口地址，如 http://127.0.0.1:11434/v1")
	}
	if u.Hostname() != "localhost" && u.Hostname() != "::1" && u.Hostname() != "127.0.0.1" {
		return "", errors.New("只连接本机回环地址")
	}
	p, e := strconv.Atoi(u.Port())
	if e != nil || p < 1 || p > 65535 {
		return "", errors.New("无效端口")
	}
	return "http://" + u.Host + "/v1", nil
}
func randomKey() string {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func (s *Service) request(ctx context.Context, path string, payload any) (*http.Response, error) {
	var buf io.Reader
	method := "GET"
	if payload != nil {
		method = "POST"
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		buf = bytes.NewReader(data)
	}
	base := s.base
	if path == "/api/chat" {
		base = strings.TrimSuffix(base, "/v1")
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, buf)
	if err != nil {
		return nil, err
	}
	if s.key != "" {
		req.Header.Set("Authorization", "Bearer "+s.key)
	}
	req.Header.Set("Content-Type", "application/json")
	r, err := localClient.Do(req)
	if err != nil {
		return nil, err
	}
	if r.StatusCode != 200 {
		defer r.Body.Close()
		io.Copy(io.Discard, io.LimitReader(r.Body, 1024))
		return nil, fmt.Errorf("模型服务返回 HTTP %d，请检查模型名和参数", r.StatusCode)
	}
	return r, nil
}

func list(ctx context.Context, base string) ([]string, error) {
	url, err := endpoint(base)
	if err != nil {
		return nil, err
	}
	s := Service{base: url, key: os.Getenv("PUNPUN_API_KEY")}
	resp, err := s.request(ctx, "/models", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var result struct{ Data []struct{ ID string } }
	if err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&result); err != nil {
		return nil, err
	}
	ids := []string{}
	for _, r := range result.Data {
		if r.ID != "" {
			ids = append(ids, r.ID)
		}
	}
	return ids, nil
}
func (s *Service) stop() {
	if s.process == nil {
		return
	}
	select {
	case <-s.exit:
		return
	default:
	}
	_ = s.process.Process.Kill()
	select {
	case <-s.exit:
	case <-time.After(6 * time.Second):
	}
}
func (s *Service) alive() bool {
	if s == nil {
		return false
	}
	select {
	case <-s.exit:
		return false
	default:
		return true
	}
}

type diagnostic struct {
	mu   sync.Mutex
	tail string
}

func (d *diagnostic) Write(b []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.tail += string(b)
	if len(d.tail) > 192*1024 {
		d.tail = d.tail[len(d.tail)-128*1024:]
	}
	return len(b), nil
}
func (d *diagnostic) read() string {
	if d == nil {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tail
}

var layers = regexp.MustCompile(`offloaded (\d+)/(\d+) layers`)
var dev = regexp.MustCompile(`using device ([^\r\n]+)`)
var allowedBackend = regexp.MustCompile(`^(CUDA|Vulkan|Metal|MTL|ROCm|SYCL|HIP|MUSA)[0-9]+$`)

func (s *Service) metrics() Metrics {
	m := Metrics{Provider: s.config.Provider, OS: runtime.GOOS, Arch: runtime.GOARCH, Backend: s.config.Backend, Offloaded: -1}
	if s.process == nil {
		m.Backend = "external"
		return m
	}
	logs := s.capture.read()
	if v := layers.FindStringSubmatch(logs); v != nil {
		m.Offloaded, _ = strconv.Atoi(v[1])
		m.Layers, _ = strconv.Atoi(v[2])
	}
	if v := dev.FindStringSubmatch(logs); v != nil {
		m.Device = strings.TrimSpace(v[1])
		if idx := strings.Index(m.Device, ") ("); idx > 0 {
			m.Device = m.Device[:idx+1]
		}
	}
	if m.Offloaded == 0 {
		m.Backend = "cpu"
		m.Device = "CPU"
	}
	return m
}
func validFile(name, kind string) bool {
	info, err := os.Stat(name)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if kind == "engine" {
		return strings.TrimSuffix(strings.ToLower(filepath.Base(name)), ".exe") == "llama-server"
	}
	return strings.EqualFold(filepath.Ext(name), ".gguf")
}

func arguments(c Config, f Files, port, token string) ([]string, error) {
	if !validFile(f.Engine, "engine") {
		return nil, errors.New("先选择 llama-server 运行程序")
	}
	if !validFile(f.Model, "model") {
		return nil, errors.New("请选择本机 GGUF 模型")
	}
	if c.Context < 512 || c.Context > 262144 || c.Threads < 0 || c.Threads > 512 || c.Experts < 0 || c.Experts > 256 {
		return nil, errors.New("上下文、线程或 CPU 专家层数超出范围")
	}
	if c.Cache != "f16" && c.Cache != "q8_0" && c.Cache != "q4_0" {
		return nil, errors.New("缓存类型无效")
	}
	a := []string{"--host", "127.0.0.1", "--port", port, "--api-key", token, "--no-webui", "-lv", "4", "-m", f.Model, "--alias", "punpun", "-c", strconv.Itoa(c.Context), "-np", "1", "-ctk", c.Cache, "-ctv", c.Cache, "-b", "512", "-ub", "256", "--reasoning", "off"}
	if c.Threads > 0 {
		a = append(a, "-t", strconv.Itoa(c.Threads))
	}
	if c.Experts > 0 {
		a = append(a, "-ncmoe", strconv.Itoa(c.Experts), "--fit", "off")
	}
	if c.Cache != "f16" {
		a = append(a, "-fa", "on")
	}
	if f.Vision != "" {
		if !validFile(f.Vision, "vision") {
			return nil, errors.New("视觉投影文件无效")
		}
		a = append(a, "--mmproj", f.Vision)
	}
	switch c.Backend {
	case "auto":
	case "cpu":
		a = append(a, "--device", "none", "-ngl", "0")
	default:
		if !allowedBackend.MatchString(c.Backend) {
			return nil, errors.New("请在已探测的设备中选择")
		}
		a = append(a, "--device", c.Backend, "-ngl", "99")
	}
	return a, nil
}

func start(ctx context.Context, c Config, f Files) (*Service, error) {
	s := &Service{config: c, model: c.ModelID}
	if c.Provider != "native" {
		if c.ModelID == "" {
			return nil, errors.New("请先扫描或填写模型 ID")
		}
		var err error
		s.base, err = endpoint(c.Endpoint)
		if err != nil {
			return nil, err
		}
		s.key = os.Getenv("PUNPUN_API_KEY")
		ids, err := list(ctx, c.Endpoint)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if id == c.ModelID {
				return s, nil
			}
		}
		return nil, errors.New("模型不在 /v1/models 列表中，请先在服务端加载并重新扫描")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s.base = "http://" + l.Addr().String() + "/v1"
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	s.key = randomKey()
	s.model = "punpun"
	args, err := arguments(c, f, port, s.key)
	if err != nil {
		return nil, err
	}
	s.process = command(f.Engine, args...)
	s.process.Dir = filepath.Dir(f.Engine)
	s.capture = &diagnostic{}
	s.process.Stderr = s.capture
	s.process.Stdout = s.capture
	s.exit = make(chan struct{})
	for _, env := range os.Environ() {
		if !strings.HasPrefix(env, "LLAMA_ARG_") && !strings.HasPrefix(env, "PUNPUN_") {
			s.process.Env = append(s.process.Env, env)
		}
	}
	if err = s.process.Start(); err != nil {
		return nil, err
	}
	go func() { _ = s.process.Wait(); close(s.exit) }()
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.stop()
			return nil, ctx.Err()
		case <-s.exit:
			logs := strings.ToLower(s.capture.read())
			if strings.Contains(logs, "out of memory") || strings.Contains(logs, "allocate buffer") {
				return nil, errors.New("内存不足，请减小上下文或切换设备")
			}
			return nil, errors.New("引擎启动失败，请核对模型、运行库或设备选项")
		case <-ticker.C:
			child, cancel := context.WithTimeout(ctx, 1600*time.Millisecond)
			r, e := s.request(child, "/models", nil)
			if e == nil {
				r.Body.Close()
				cancel()
				// Some servers publish the model list before model loading completes.
				check, done := context.WithTimeout(ctx, 2*time.Second)
				req, _ := http.NewRequestWithContext(check, "GET", strings.TrimSuffix(s.base, "/v1")+"/health", nil)
				req.Header.Set("Authorization", "Bearer "+s.key)
				hr, he := localClient.Do(req)
				if he == nil {
					hr.Body.Close()
					if hr.StatusCode == 200 {
						done()
						return s, nil
					}
				}
				done()
			} else {
				cancel()
			}
		}
	}
}

func (s *Service) generate(ctx context.Context, history []Line, n int, temp float64, emit func(string)) (Metrics, error) {
	m := s.metrics()
	if len(history) < 1 || len(history) > 100 || n < 1 || n > 8192 || temp < 0 || temp > 2 {
		return m, errors.New("输入或采样参数不正确")
	}
	body := map[string]any{"model": s.model, "messages": history, "temperature": temp, "max_tokens": n, "stream": true, "stream_options": map[string]bool{"include_usage": true}}
	if s.process != nil {
		body["chat_template_kwargs"] = map[string]bool{"enable_thinking": false}
	}
	if s.config.Provider == "studio" {
		body["reasoning_effort"] = "none"
	}
	path := "/chat/completions"
	if s.config.Provider == "ollama" {
		path = "/api/chat"
		body = map[string]any{"model": s.model, "messages": history, "stream": true, "think": false, "options": map[string]any{"num_predict": n, "temperature": temp}}
	}
	tick := time.Now()
	resp, err := s.request(ctx, path, body)
	if err != nil {
		return m, err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 8192), 4<<20)
	var answer strings.Builder
	complete := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if path == "/api/chat" {
			if line == "" {
				continue
			}
			var part struct {
				Message Line
				Done    bool
				Count   int `json:"eval_count"`
				Error   string
			}
			if json.Unmarshal([]byte(line), &part) != nil || part.Error != "" {
				return m, errors.New("Ollama 返回错误，请确认模型支持对话")
			}
			if token := part.Message.Content; token != "" {
				if answer.Len() == 0 {
					m.FirstMS = time.Since(tick).Milliseconds()
				}
				answer.WriteString(token)
				if emit != nil {
					emit(token)
				}
			}
			if part.Done {
				complete = true
				m.Tokens = part.Count
				break
			}
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if line == "[DONE]" {
			complete = true
			break
		}
		var evt struct {
			Choices []struct {
				Delta  struct{ Content string }
				Finish string `json:"finish_reason"`
			}
			Usage struct {
				N int `json:"completion_tokens"`
			}
			Error any
		}
		if err = json.Unmarshal([]byte(line), &evt); err != nil {
			return m, err
		}
		if evt.Error != nil {
			return m, errors.New("推理服务报告错误")
		}
		if evt.Usage.N > 0 {
			m.Tokens = evt.Usage.N
		}
		if len(evt.Choices) == 0 {
			continue
		}
		if evt.Choices[0].Finish != "" {
			complete = true
		}
		token := evt.Choices[0].Delta.Content
		if token == "" {
			continue
		}
		if answer.Len() == 0 {
			m.FirstMS = time.Since(tick).Milliseconds()
		}
		answer.WriteString(token)
		if emit != nil {
			emit(token)
		}
	}
	if err = sc.Err(); err != nil {
		return m, err
	}
	m.DurationMS = time.Since(tick).Milliseconds()
	m.Text = answer.String()
	if !complete || strings.TrimSpace(m.Text) == "" {
		return m, errors.New("未收到完整可见答复，请检查推理模式和输出长度")
	}
	return m, nil
}

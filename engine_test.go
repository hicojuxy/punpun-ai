package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalOnly(t *testing.T) {
	for _, raw := range []string{"http://example.org:8080", "file:///tmp", "http://127.0.0.1:1234@other.org", "http://localhost:1234/v1?x=1", "http://0.0.0.0:8080"} {
		if _, err := endpoint(raw); err == nil {
			t.Fatal(raw)
		}
	}
	for _, raw := range []string{"http://localhost:11434", "http://[::1]:3000/v1", "http://127.0.0.1:8080/v1/"} {
		if _, err := endpoint(raw); err != nil {
			t.Fatal(err)
		}
	}
}
func TestStreaming(t *testing.T) {
	for _, provider := range []string{"ollama", "compatible"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/models":
				fmt.Fprint(w, `{"data":[{"id":"demo"}]}`)
			case "/api/chat":
				fmt.Fprintln(w, `{"message":{"content":"你好"},"done":true,"eval_count":2}`)
			case "/v1/chat/completions":
				fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"你好"}}],"usage":{"completion_tokens":2}}`)
				fmt.Fprintln(w, "data: [DONE]")
			default:
				t.Errorf("unexpected %s", r.URL.Path)
				w.WriteHeader(404)
			}
		}))
		defer server.Close()
		svc, e := start(context.Background(), Config{Provider: provider, Endpoint: server.URL, ModelID: "demo"}, Files{})
		if e != nil {
			t.Fatal(e)
		}
		m, e := svc.generate(context.Background(), []Line{{"user", "test"}}, 32, 0, nil)
		if e != nil || m.Text != "你好" || m.Tokens != 2 {
			t.Fatalf("%+v %v", m, e)
		}
	}
}
func TestNoInvisibleSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"reasoning_content":"hidden"}}]}`)
		fmt.Fprintln(w, "data: [DONE]")
	}))
	defer server.Close()
	svc := Service{base: server.URL}
	if _, err := svc.generate(context.Background(), []Line{{"user", "hello"}}, 64, 0, nil); err == nil {
		t.Fatal("missing content accepted")
	}
}
func TestArguments(t *testing.T) {
	root := t.TempDir()
	f := Files{Engine: filepath.Join(root, "llama-server"), Model: filepath.Join(root, "a model.gguf")}
	for _, p := range []string{f.Engine, f.Model} {
		if err := os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	c := Config{Backend: "cpu", Context: 8192, Cache: "q8_0", Threads: 8}
	a, err := arguments(c, f, "17899", "key")
	if err != nil || !strings.Contains(strings.Join(a, " "), "--device none -ngl 0") {
		t.Fatalf("%q %v", a, err)
	}
	c.Backend = "CUDA0 --any"
	if _, err = arguments(c, f, "17899", "key"); err == nil {
		t.Fatal("unknown device accepted")
	}
}
func TestOffloadEvidence(t *testing.T) {
	d := &diagnostic{}
	fmt.Fprintln(d, "using device Vulkan0 (test GPU)")
	fmt.Fprintln(d, "offloaded 25/25 layers to GPU")
	m := (&Service{process: command("unused"), capture: d}).metrics()
	if m.Offloaded != 25 || m.Layers != 25 || !strings.HasPrefix(m.Device, "Vulkan0") {
		t.Fatal(m)
	}
}

func TestDeviceNames(t *testing.T) {
	for _, id := range []string{"MTL0", "Metal0", "Vulkan0", "Vulkan1", "SYCL0", "ROCm0", "CUDA0"} {
		if !allowedBackend.MatchString(id) {
			t.Fatalf("missing device alias: %s", id)
		}
	}
}

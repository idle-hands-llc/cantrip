package postprocess

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/idle-hands-llc/cantrip/internal/config"
)

func TestMessagesEndpoint(t *testing.T) {
	var gotKey, gotVer, gotSystem string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-api-key")
		gotVer = r.Header.Get("anthropic-version")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotSystem, _ = body["system"].(string)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]string{{"type": "text", "text": "Hello, Omarchy!"}},
		})
	}))
	defer srv.Close()

	cfg := config.PostProcessConfig{
		Enabled:    true,
		Format:     "auto",
		Endpoint:   srv.URL + "/v1/messages",
		Model:      "claude-haiku-4-5",
		APIKey:     "test-anthropic-key",
		TimeoutSec: 5,
		MaxTokens:  256,
		Prompt:     "Clean punctuation.",
	}
	out, err := Run(context.Background(), "hello omarky", cfg, []string{"Omarchy", "Hyprland"})
	if err != nil {
		t.Fatalf("Run messages: %v", err)
	}
	if out != "Hello, Omarchy!" {
		t.Fatalf("got %q", out)
	}
	if gotKey != "test-anthropic-key" || gotVer == "" {
		t.Fatalf("missing anthropic headers: key=%q ver=%q", gotKey, gotVer)
	}
	if !strings.Contains(gotSystem, "Omarchy, Hyprland") {
		t.Fatalf("expected vocab in system prompt, got %q", gotSystem)
	}
}

func TestCompletionsEndpointAndEnvKey(t *testing.T) {
	t.Setenv("CANTRIP_TEST_LLM_KEY", "test-openai-key")
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": "Clean output."}},
			},
		})
	}))
	defer srv.Close()

	cfg := config.PostProcessConfig{
		Enabled:    true,
		Format:     "auto",
		Endpoint:   srv.URL + "/v1/chat/completions",
		Model:      "qwen3-4b",
		APIKeyEnv:  "CANTRIP_TEST_LLM_KEY",
		TimeoutSec: 5,
		MaxTokens:  256,
	}
	out, err := Run(context.Background(), "clean output", cfg, nil)
	if err != nil {
		t.Fatalf("Run completions: %v", err)
	}
	if out != "Clean output." {
		t.Fatalf("got %q", out)
	}
	if gotAuth != "Bearer test-openai-key" {
		t.Fatalf("got auth %q", gotAuth)
	}
}

func TestResponsesEndpointSkipsReasoning(t *testing.T) {
	var gotAuth, gotInput, gotInstructions string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotInput, _ = body["input"].(string)
		gotInstructions, _ = body["instructions"].(string)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"output": []map[string]any{
				{"type": "reasoning", "content": []map[string]string{{"type": "reasoning_text", "text": "thinking..."}}},
				{"type": "message", "content": []map[string]string{{"type": "output_text", "text": "<transcript>Here's a list: 1, 2, 3, 4, 5.</transcript>"}}},
			},
		})
	}))
	defer srv.Close()

	cfg := config.PostProcessConfig{
		Enabled:    true,
		Format:     "auto",
		Endpoint:   srv.URL + "/api/v1/responses",
		Model:      "deepseek/deepseek-v4.1-flash-1017",
		APIKey:     "test-openrouter-key",
		TimeoutSec: 5,
		MaxTokens:  512,
		Prompt:     "Clean punctuation.",
	}
	out, err := Run(context.Background(), "heres a list one two three four five", cfg, []string{"Omarchy"})
	if err != nil {
		t.Fatalf("Run responses: %v", err)
	}
	if out != "Here's a list: 1, 2, 3, 4, 5." {
		t.Fatalf("got %q", out)
	}
	if gotAuth != "Bearer test-openrouter-key" || !strings.Contains(gotInput, "<transcript>") || !strings.Contains(gotInstructions, "Omarchy") {
		t.Fatalf("unexpected request: auth=%q input=%q instructions=%q", gotAuth, gotInput, gotInstructions)
	}
}

func TestOpenRouterAutoLatencyAndReasoningOptions(t *testing.T) {
	payload := map[string]any{"model": "deepseek/deepseek-v4.1-flash-1017"}
	applyOpenRouterOptions(payload, config.PostProcessConfig{
		Endpoint:  "https://openrouter.ai/api/v1/responses",
		Providers: []string{"Cerebras", "Groq"},
	})
	prov, ok := payload["provider"].(map[string]any)
	if !ok || prov["sort"] != "latency" {
		t.Fatalf("expected provider.sort=latency, got %#v", payload["provider"])
	}
	reas, ok := payload["reasoning"].(map[string]any)
	if !ok || reas["effort"] != "none" {
		t.Fatalf("expected reasoning.effort=none, got %#v", payload["reasoning"])
	}

	// Non-OpenRouter endpoint should stay untouched when overrides are empty
	plain := map[string]any{"model": "claude-haiku-4-5"}
	applyOpenRouterOptions(plain, config.PostProcessConfig{
		Endpoint: "https://api.anthropic.com/v1/messages",
	})
	if _, hasProv := plain["provider"]; hasProv {
		t.Fatalf("did not expect provider field on Anthropic endpoint: %#v", plain)
	}
	if _, hasReas := plain["reasoning"]; hasReas {
		t.Fatalf("did not expect reasoning field on Anthropic endpoint: %#v", plain)
	}
}

func TestRunScalesOutputBudgetAndKeepsLongEnding(t *testing.T) {
	const ending = " final café marker"
	long := strings.Repeat("Synthetic dictation with several words. ", 80) + ending
	utf8Text := strings.Repeat("界", 160) + ending
	for _, format := range []string{"responses", "completions", "messages"} {
		for _, tc := range []struct {
			name, raw string
			cap, want int
		}{
			{"floor", "short", 0, 512},
			{"utf8 growth", utf8Text, 0, len(utf8Text) + 128},
			{"long growth", long, 0, len(long) + 128},
			{"default ceiling", long + long, 0, 4096},
			{"negative ceiling", long + long, -1, 4096},
			{"legacy ceiling", long, 512, 512},
			{"below floor", "short", 256, 256},
		} {
			t.Run(format+"/"+tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var req struct {
						MaxTokens       int    `json:"max_tokens"`
						MaxOutputTokens int    `json:"max_output_tokens"`
						Input           string `json:"input"`
						Messages        []struct {
							Role, Content string
						}
					}
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					budget, input := req.MaxTokens, req.Input
					if format == "responses" {
						budget = req.MaxOutputTokens
					} else {
						for _, msg := range req.Messages {
							if msg.Role == "user" {
								input = msg.Content
							}
						}
					}
					if budget != tc.want || !strings.Contains(input, tc.raw) {
						t.Errorf("request budget = %d, want %d, intact transcript = %t", budget, tc.want, strings.Contains(input, tc.raw))
					}
					cleaned := "Edited: " + tc.raw
					switch format {
					case "responses":
						_ = json.NewEncoder(w).Encode(map[string]string{"status": "completed", "output_text": cleaned})
					case "messages":
						_ = json.NewEncoder(w).Encode(map[string]any{"stop_reason": "end_turn", "content": []map[string]string{{"type": "text", "text": cleaned}}})
					default:
						_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"finish_reason": "stop", "message": map[string]string{"content": cleaned}}}})
					}
				}))
				defer srv.Close()
				cfg := config.PostProcessConfig{Enabled: true, Format: format, Endpoint: srv.URL, Model: "fake-model", MaxTokens: tc.cap}
				out, err := Run(context.Background(), tc.raw, cfg, nil)
				if err != nil || out != "Edited: "+tc.raw {
					t.Errorf("Run did not return the entire edited transcript: %d bytes, %v", len(out), err)
				}
			})
		}
	}
}

func TestRunRefusesRedirects(t *testing.T) {
	for _, code := range []int{http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			var requests, redirected atomic.Int32
			destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				redirected.Add(1)
				_, _ = w.Write([]byte(`{"output_text":"redirected"}`))
			}))
			defer destination.Close()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				http.Redirect(w, r, destination.URL, code)
			}))
			defer srv.Close()
			cfg := config.PostProcessConfig{Enabled: true, Format: "responses", Endpoint: srv.URL, Model: "fake-model"}
			if out, err := Run(context.Background(), "synthetic transcript", cfg, nil); err == nil || out != "" {
				t.Errorf("redirect returned %q, %v; want cleanup failure", out, err)
			}
			if requests.Load() != 1 || redirected.Load() != 0 {
				t.Errorf("requests = %d, redirected = %d; want one request and no redirect", requests.Load(), redirected.Load())
			}
		})
	}
}

func TestCheckSendsCleanupRequestOnlyIfServerIsUp(t *testing.T) {
	for _, tc := range []struct {
		name             string
		getCode, reply   int
		wantPosts        int32
		wantStillFailing bool
	}{
		{"server down", http.StatusBadGateway, http.StatusOK, 0, true},
		{"server up, model down", http.StatusMethodNotAllowed, http.StatusServiceUnavailable, 1, true},
		{"server up, login rejected", http.StatusUnauthorized, http.StatusUnauthorized, 1, true},
		{"working", http.StatusMethodNotAllowed, http.StatusOK, 1, false},
		{"working, GET not implemented", http.StatusNotImplemented, http.StatusOK, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					if r.Header.Get("Authorization") != "" {
						t.Error("the server check sent the API key")
					}
					w.WriteHeader(tc.getCode)
					return
				}
				posts.Add(1)
				w.WriteHeader(tc.reply)
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"This is a test."}}]}`)
			}))
			defer srv.Close()
			err := Check(context.Background(), config.PostProcessConfig{Enabled: true, Endpoint: srv.URL, Model: "m", APIKey: "test-key"})
			if errors.Is(err, ErrUnavailable) != tc.wantStillFailing || (err != nil) != tc.wantStillFailing {
				t.Errorf("Check = %v, want still failing = %t", err, tc.wantStillFailing)
			}
			if posts.Load() != tc.wantPosts {
				t.Errorf("sent %d cleanup requests, want %d", posts.Load(), tc.wantPosts)
			}
		})
	}
}

func TestOnlyServiceFailuresAreUnavailable(t *testing.T) {
	stalled := make(chan struct{})
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		want    bool
	}{
		{"timeout", func(http.ResponseWriter, *http.Request) { <-stalled }, true},
		{"rate limit", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }, true},
		{"rejected transcript", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) }, false},
		{"output limit", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"content":"cut"}}]}`)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()
			if tc.name == "timeout" {
				defer close(stalled)
			}
			_, err := Run(context.Background(), "hello", config.PostProcessConfig{Enabled: true, Endpoint: srv.URL, Model: "m", TimeoutSec: 1}, nil)
			if err == nil || errors.Is(err, ErrUnavailable) != tc.want {
				t.Errorf("Run = %v, want unavailable = %t", err, tc.want)
			}
		})
	}
}

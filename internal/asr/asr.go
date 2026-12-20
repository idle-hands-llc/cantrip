package asr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/platform"
)

type HealthResult struct {
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latency_ms"`
	Detail    string `json:"detail"`
	Endpoint  string `json:"endpoint,omitempty"`
	Model     string `json:"model,omitempty"`
	Bundled   bool   `json:"bundled,omitempty"`
}

// Target represents one concrete ASR route ("local" or "remote").
type Target struct {
	Kind     string
	Endpoint string
	Model    string
	APIKey   string
}

func (t Target) usesHostRecognition() bool {
	return t.Kind == "local" && platform.IsBundledLocalASR(t.Endpoint)
}

// Result captures the transcribed text along with which ASR target served it.
type Result struct {
	Text     string
	Kind     string
	Endpoint string
	Model    string
	Fallback bool
}

func HealthURL(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return endpoint
	}
	u.Path = "/health"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

var sharedTransport = &http.Transport{
	MaxIdleConns:        8,
	MaxIdleConnsPerHost: 4,
	IdleConnTimeout:     90 * time.Second,
	ForceAttemptHTTP2:   true,
}

var (
	verifyLocalPeerFn = platform.VerifyLoopbackPeerOwner
	localDialer       = &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
	}
)

// localNoKeepAliveTransport ensures each local ASR request dials a fresh connection
// whose peer socket owner is verified before any HTTP request bytes are written.
var localNoKeepAliveTransport = &http.Transport{
	DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := localDialer.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		if err := verifyLocalPeerFn(conn.LocalAddr(), conn.RemoteAddr()); err != nil {
			_ = conn.Close()
			return nil, err
		}
		return conn, nil
	},
	MaxIdleConns:        8,
	MaxIdleConnsPerHost: 4,
	IdleConnTimeout:     90 * time.Second,
	ForceAttemptHTTP2:   true,
	DisableKeepAlives:   true,
}

func checkHTTPHealth(ctx context.Context, endpoint string, timeout time.Duration) HealthResult {
	client := &http.Client{Transport: sharedTransport, Timeout: timeout}
	t0 := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, HealthURL(endpoint), nil)
	if err != nil {
		return HealthResult{OK: false, LatencyMs: time.Since(t0).Milliseconds(), Detail: err.Error()}
	}
	resp, err := client.Do(req)
	ms := time.Since(t0).Milliseconds()
	if err != nil {
		return HealthResult{OK: false, LatencyMs: ms, Detail: err.Error()}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return HealthResult{
		OK:        resp.StatusCode >= 200 && resp.StatusCode < 300,
		LatencyMs: ms,
		Detail:    fmt.Sprintf("HTTP %d", resp.StatusCode),
	}
}

// ResolveTargets returns the ordered list of ASR targets to try based on cfg.ASR.Mode and Prefer.
func ResolveTargets(cfg config.Config) []Target {
	localEp, localModel := cfg.ResolvedLocalASR()
	remoteEp, remoteModel, remoteKey := cfg.ResolvedRemoteASR()

	local := Target{Kind: "local", Endpoint: localEp, Model: localModel}
	remote := Target{Kind: "remote", Endpoint: remoteEp, Model: remoteModel, APIKey: remoteKey}

	var out []Target
	appendIfSet := func(t Target) {
		if strings.TrimSpace(t.Endpoint) != "" {
			out = append(out, t)
		}
	}

	switch cfg.EffectiveASRMode() {
	case "local":
		appendIfSet(local)
	case "remote":
		appendIfSet(remote)
	default: // "auto"
		if cfg.EffectiveASRPrefer() == "local" {
			appendIfSet(local)
			appendIfSet(remote)
		} else {
			appendIfSet(remote)
			appendIfSet(local)
		}
	}
	return out
}

// CheckAllHealth probes both configured local and remote ASR endpoints concurrently.
func CheckAllHealth(ctx context.Context, cfg config.Config, timeout time.Duration) map[string]HealthResult {
	localEp, localModel := cfg.ResolvedLocalASR()
	remoteEp, remoteModel, _ := cfg.ResolvedRemoteASR()

	out := make(map[string]HealthResult, 2)
	var mu sync.Mutex
	var wg sync.WaitGroup

	probe := func(target Target) {
		defer wg.Done()
		h := target.checkHealth(ctx, timeout)
		mu.Lock()
		out[target.Kind] = h
		mu.Unlock()
	}

	wg.Add(2)
	go probe(Target{Kind: "local", Endpoint: localEp, Model: localModel})
	go probe(Target{Kind: "remote", Endpoint: remoteEp, Model: remoteModel})
	wg.Wait()
	return out
}

func (t Target) checkHealth(ctx context.Context, timeout time.Duration) HealthResult {
	if strings.TrimSpace(t.Endpoint) == "" {
		return HealthResult{Detail: "not configured", Endpoint: t.Endpoint, Model: t.Model}
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	if t.usesHostRecognition() {
		start := time.Now()
		reply, err := platform.CheckHostRecognition(ctx, t.Model, timeout)
		return HealthResult{
			OK:        err == nil && reply.State == "ready",
			LatencyMs: time.Since(start).Milliseconds(),
			Detail:    hostRecognitionDetail(reply.State, err),
			Endpoint:  t.Endpoint,
			Model:     t.Model,
			Bundled:   true,
		}
	}
	h := checkHTTPHealth(ctx, t.Endpoint, timeout)
	h.Endpoint = t.Endpoint
	h.Model = t.Model
	return h
}

// WarmupConfig checks active recognizers in parallel and pools HTTP connections while the user speaks.
func WarmupConfig(ctx context.Context, cfg config.Config) {
	var wg sync.WaitGroup
	for _, t := range ResolveTargets(cfg) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = t.checkHealth(ctx, 1500*time.Millisecond)
		}()
	}
	wg.Wait()
}

func hostRecognitionDetail(state string, err error) string {
	switch {
	case errors.Is(err, platform.ErrHostRecognitionUnavailable):
		return "unavailable"
	case errors.Is(err, context.DeadlineExceeded):
		return "request timed out"
	case errors.Is(err, context.Canceled):
		return "request cancelled"
	case errors.Is(err, platform.ErrHostRecognitionAudioSize), err == nil && state == "invalid_audio":
		return platform.ErrHostRecognitionAudioSize.Error()
	case err != nil:
		return "recognizer error"
	}
	switch state {
	case "ready", "loading":
		return state
	case "unsupported_model":
		return "unsupported local model"
	case "model_error":
		return "model error"
	case "result_too_large":
		return "recognition result too large"
	default:
		return "recognizer error"
	}
}

type transcriptionError string

func (e transcriptionError) Error() string { return string(e) }

// TranscriptionErrorSummary keeps provider content and request URLs out of user-facing errors.
func TranscriptionErrorSummary(err error) string {
	if safe, ok := err.(transcriptionError); ok {
		return safe.Error()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "request timed out"
	}
	return "request failed"
}

// TranscribeWithRoute recognizes all pieces on one ASR target. In "auto" mode,
// a target failure restarts recognition on the secondary target from piece one.
func TranscribeWithRoute(ctx context.Context, wavBytes []byte, cfg config.Config) (Result, error) {
	if err := routeContextErr(ctx); err != nil {
		return Result{}, err
	}
	pieces, err := audio.SplitRecordedWAV(wavBytes, cfg.ASR.ChunkSeconds, cfg.NoiseFloor)
	if err != nil {
		return Result{}, transcriptionError(err.Error())
	}
	targets := ResolveTargets(cfg)
	if len(targets) == 0 {
		return Result{}, transcriptionError("no ASR endpoint configured")
	}

	var errs []string
	for i, target := range targets {
		text, err := transcribeTarget(ctx, pieces, target, cfg)
		if callerErr := routeContextErr(ctx); callerErr != nil {
			return Result{}, callerErr
		}
		if err == nil {
			return Result{
				Text:     text,
				Kind:     target.Kind,
				Endpoint: target.Endpoint,
				Model:    target.Model,
				Fallback: i > 0,
			}, nil
		}
		errs = append(errs, target.Kind+": "+TranscriptionErrorSummary(err))
	}
	return Result{}, transcriptionError(strings.Join(errs, "; "))
}

func routeContextErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The peer and attempt timers may expire before the caller's timer runs.
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

func transcribeTarget(ctx context.Context, pieces iter.Seq[[]byte], target Target, cfg config.Config) (string, error) {
	var text strings.Builder
	for wav := range pieces {
		if err := routeContextErr(ctx); err != nil {
			return "", err
		}
		piece, err := transcribePiece(ctx, wav, target, cfg)
		if callerErr := routeContextErr(ctx); callerErr != nil {
			return "", callerErr
		}
		if err != nil {
			return "", err
		}
		if piece != "" {
			if text.Len() > 0 {
				text.WriteByte(' ')
			}
			text.WriteString(piece)
		}
	}
	return text.String(), nil
}

func transcribePiece(ctx context.Context, wavBytes []byte, target Target, cfg config.Config) (string, error) {
	timeout := time.Duration(max(1, cfg.HTTPTimeoutSec)) * time.Second
	if target.usesHostRecognition() {
		reply, err := platform.TranscribeHost(ctx, target.Model, wavBytes, timeout)
		if err != nil || reply.Text == nil {
			return "", transcriptionError(hostRecognitionDetail(reply.State, err))
		}
		return strings.TrimSpace(*reply.Text), nil
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	_ = mw.WriteField("model", target.Model)
	if cfg.Language != "" {
		_ = mw.WriteField("language", cfg.Language)
	}
	_ = mw.WriteField("response_format", "json")
	if len(cfg.Vocabulary) > 0 && strings.Contains(strings.ToLower(target.Model), "whisper") {
		_ = mw.WriteField("prompt", strings.Join(cfg.Vocabulary, ", "))
	}

	if _, err := mw.CreateFormFile("file", "dictation.wav"); err != nil {
		return "", err
	}
	fileStart := body.Len()
	if err := mw.Close(); err != nil {
		return "", err
	}

	transport := sharedTransport
	if target.Kind == "local" {
		transport = localNoKeepAliveTransport
	}
	client := &http.Client{Transport: transport, Timeout: timeout}
	if target.Kind == "local" {
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.Endpoint, nil)
	if err != nil {
		return "", err
	}
	// Insert WAV bytes between the multipart prefix and suffix without a
	// second audio buffer. Keep the body replayable for existing HTTP redirects.
	framing := body.Bytes()
	req.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(io.MultiReader(bytes.NewReader(framing[:fileStart]),
			bytes.NewReader(wavBytes), bytes.NewReader(framing[fileStart:]))), nil
	}
	req.Body, _ = req.GetBody()
	req.ContentLength = int64(len(framing)) + int64(len(wavBytes))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if target.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+target.APIKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", transcriptionError(fmt.Sprintf("HTTP %d", resp.StatusCode))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}

	var parsed struct {
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", transcriptionError("invalid JSON response")
	}
	if parsed.Text == nil {
		return "", transcriptionError("response missing required text field")
	}
	return strings.TrimSpace(*parsed.Text), nil
}

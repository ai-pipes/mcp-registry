//go:build onnx

package onnx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/daulet/tokenizers"
	ort "github.com/yalue/onnxruntime_go"
)

// Built reports whether this binary contains the local embedder (the onnx build tag).
const Built = true

// NewLocal returns the local embedder. Nothing is loaded until Ready, Load or an Embed call asks
// for it; a missing model directory or library is a failed load (Ready stays false, Embed returns
// the error), never a panic. Close it to release the native resources.
func NewLocal(opts Options) *Embedder {
	opts = opts.withDefaults()
	return newEmbedderWith(func(context.Context) (Backend, error) { return loadNative(opts) }, opts)
}

func loadNative(opts Options) (Backend, error) {
	dir := filepath.Join(opts.ModelDir, ModelID)
	tokenizerPath := filepath.Join(dir, "tokenizer.json")
	modelPath := filepath.Join(dir, "onnx", "model_quantized.onnx")
	// Plain files first: a clear error beats whatever the native libraries say about a bad path.
	for _, p := range []string{tokenizerPath, modelPath} {
		info, err := os.Stat(p)
		if err != nil {
			return Backend{}, fmt.Errorf("the model file %s is not readable: %w", p, err)
		}
		if info.IsDir() {
			return Backend{}, fmt.Errorf("the model file %s is a directory", p)
		}
	}
	data, err := os.ReadFile(tokenizerPath) //nolint:gosec // G304: the path is the operator's MODEL_DIR, not request input
	if err != nil {
		return Backend{}, fmt.Errorf("reading %s: %w", tokenizerPath, err)
	}
	tk, err := tokenizers.FromBytes(data)
	if err != nil {
		return Backend{}, fmt.Errorf("loading the tokenizer: %w", err)
	}
	if err := acquireRuntime(opts.LibraryPath); err != nil {
		_ = tk.Close()
		return Backend{}, err
	}
	session, err := newSession(modelPath)
	if err != nil {
		releaseRuntime()
		_ = tk.Close()
		return Backend{}, err
	}
	return Backend{Tokenizer: &nativeTokenizer{tk: tk}, Session: session}, nil
}

// nativeTokenizer adds the special tokens and returns the ids; the Embedder cuts them.
type nativeTokenizer struct{ tk *tokenizers.Tokenizer }

func (t *nativeTokenizer) Encode(text string) ([]int64, error) {
	ids, _, err := t.tk.EncodeErr(text, true)
	if err != nil {
		return nil, err
	}
	out := make([]int64, len(ids))
	for i, id := range ids {
		out[i] = int64(id)
	}
	return out, nil
}

func (t *nativeTokenizer) Close() error { return t.tk.Close() }

// intraOpThreads is the size of the session's intra-op thread pool. ONNX Runtime's default is one
// thread per core it sees, whatever the container's CPU quota: on a 10-core host under a quota of
// four, each run of one short text was split over ten threads that spun waiting for each other,
// about 100 ms of CPU for about 6 ms of work. One thread gave six times the search throughput at a
// seventeenth of the CPU per search, with byte-identical vectors (the load test of 2026-12-06).
// Parallelism comes from concurrent runs instead (EMBED_CONCURRENCY): each Run executes on its
// caller's thread, so N runs use N cores and none spins waiting for a pool.
const intraOpThreads = 1

// threadConfigurer is the part of ort.SessionOptions configureSession sets (a fake in its test).
type threadConfigurer interface {
	SetIntraOpNumThreads(n int) error
}

// configureSession sets every non-default session option: only the intra-op thread count. Graph
// optimisation and everything else stay at their defaults (the vectors of the reference depend on
// them).
func configureSession(o threadConfigurer) error {
	if err := o.SetIntraOpNumThreads(intraOpThreads); err != nil {
		return fmt.Errorf("setting the intra-op thread count: %w", err)
	}
	return nil
}

// nativeSession is one ONNX Runtime session with default options except one intra-op thread
// (configureSession). ONNX Runtime's Session::Run is safe to call from several threads at once on
// one session (the session is read-only after creation; each run has its own tensors and its own
// execution frame), so runs share the read lock and only Close takes the write lock.
type nativeSession struct {
	mu      sync.RWMutex
	session *ort.DynamicAdvancedSession
}

func newSession(modelPath string) (*nativeSession, error) {
	options, err := ort.NewSessionOptions()
	if err != nil {
		return nil, fmt.Errorf("creating the session options: %w", err)
	}
	defer func() { _ = options.Destroy() }()
	if err := configureSession(options); err != nil {
		return nil, err
	}
	session, err := ort.NewDynamicAdvancedSession(modelPath,
		[]string{"input_ids", "attention_mask", "token_type_ids"}, []string{"last_hidden_state"}, options)
	if err != nil {
		return nil, fmt.Errorf("creating the ONNX Runtime session: %w", err)
	}
	return &nativeSession{session: session}, nil
}

// Run feeds one text: attention_mask all ones, token_type_ids all zeros, shape [1, n]. Concurrent
// runs share the read lock; it keeps Close from destroying the session under a run.
func (s *nativeSession) Run(ids []int64) ([]float32, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.run(ids)
}

func (s *nativeSession) run(ids []int64) ([]float32, error) {
	if s.session == nil {
		return nil, errors.New("the session is closed")
	}
	n := int64(len(ids))
	shape := ort.NewShape(1, n)
	mask := make([]int64, n)
	for i := range mask {
		mask[i] = 1
	}
	inputIDs, err := ort.NewTensor(shape, ids)
	if err != nil {
		return nil, err
	}
	defer func() { _ = inputIDs.Destroy() }()
	attention, err := ort.NewTensor(shape, mask)
	if err != nil {
		return nil, err
	}
	defer func() { _ = attention.Destroy() }()
	types, err := ort.NewTensor(shape, make([]int64, n))
	if err != nil {
		return nil, err
	}
	defer func() { _ = types.Destroy() }()
	outputs := []ort.Value{nil}
	if err := s.session.Run([]ort.Value{inputIDs, attention, types}, outputs); err != nil {
		return nil, err
	}
	defer func() { _ = outputs[0].Destroy() }()
	hidden, ok := outputs[0].(*ort.Tensor[float32])
	if !ok {
		return nil, errors.New("last_hidden_state is not a float32 tensor")
	}
	return append([]float32(nil), hidden.GetData()...), nil
}

func (s *nativeSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session == nil {
		return nil
	}
	err := s.session.Destroy()
	s.session = nil
	releaseRuntime()
	return err
}

// ONNX Runtime's environment is global to the process: the first session initialises it with a
// library path, the last one destroys it. A second library path while it is up is refused.
var ortRuntime struct {
	mu   sync.Mutex
	path string
	refs int
}

func acquireRuntime(path string) error {
	ortRuntime.mu.Lock()
	defer ortRuntime.mu.Unlock()
	if ortRuntime.refs > 0 {
		if ortRuntime.path != path {
			return fmt.Errorf("ONNX Runtime is already loaded from %s, not %s", ortRuntime.path, path)
		}
		ortRuntime.refs++
		return nil
	}
	// ONNX Runtime 1.30.0 on Linux and macOS carries Microsoft's 1DS telemetry, ON by default: it
	// uploads session events to mobile.events.data.microsoft.com and keeps a device id under
	// $XDG_CACHE_HOME or $HOME (onnxruntime/core/platform/posix/telemetry.cc). The variable, read
	// when the environment is created, keeps the uploader from ever starting (the process's own
	// environment: in a cgo binary os.Setenv reaches the C getenv the library calls); the API call
	// after it is the library's run-time switch. Neither changes a vector.
	if err := os.Setenv(ortDisableTelemetryVar, "1"); err != nil {
		return fmt.Errorf("disabling ONNX Runtime telemetry: %w", err)
	}
	ort.SetSharedLibraryPath(path)
	if err := ort.InitializeEnvironment(); err != nil {
		return fmt.Errorf("initialising ONNX Runtime from %s: %w", path, err)
	}
	if err := ort.DisableTelemetry(); err != nil {
		_ = ort.DestroyEnvironment()
		return fmt.Errorf("disabling ONNX Runtime telemetry: %w", err)
	}
	ortRuntime.path, ortRuntime.refs = path, 1
	return nil
}

// ortDisableTelemetryVar is ONNX Runtime's full telemetry opt-out on POSIX
// (IsTelemetryDisabledByEnvironment in onnxruntime/core/platform/telemetry_environment.h).
const ortDisableTelemetryVar = "ORT_DISABLE_TELEMETRY"

func releaseRuntime() {
	ortRuntime.mu.Lock()
	defer ortRuntime.mu.Unlock()
	if ortRuntime.refs == 0 {
		return
	}
	ortRuntime.refs--
	if ortRuntime.refs == 0 {
		_ = ort.DestroyEnvironment()
	}
}

package distrib

import (
	"bytes"
	"context"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The worker's HTTP API. Bodies are encoding/gob: a Task in, a Result out.
const (
	ComputePath = "/v1/compute"
	HealthPath  = "/v1/health"
	// ProtocolHeader carries ProtocolVersion on every request and response,
	// so a mismatch is refused before any body is decoded.
	ProtocolHeader = "Simworld-Protocol"
	gobContentType = "application/x-gob"
)

// DefaultMaxBodyBytes bounds request and response bodies. A 640x640 world
// cut into one region is about 25 MB of gob.
const DefaultMaxBodyBytes = 256 << 20

// WorkerOptions configures a worker.
type WorkerOptions struct {
	// MaxRequestBytes bounds a task's body. Zero means DefaultMaxBodyBytes.
	MaxRequestBytes int64
}

// Worker serves ComputePath and HealthPath. It holds no world state: every
// task carries everything needed to compute it.
type Worker struct {
	opts  WorkerOptions
	tasks atomic.Uint64
}

// NewWorker returns a worker.
func NewWorker(opts WorkerOptions) *Worker {
	if opts.MaxRequestBytes <= 0 {
		opts.MaxRequestBytes = DefaultMaxBodyBytes
	}
	return &Worker{opts: opts}
}

// Health is the body of a HealthPath response.
type Health struct {
	Protocol int    `json:"protocol"`
	Tasks    uint64 `json:"tasks"` // tasks computed since the worker started
}

// ServeHTTP implements http.Handler.
func (wk *Worker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(ProtocolHeader, strconv.Itoa(ProtocolVersion))
	switch r.URL.Path {
	case HealthPath:
		if r.Method != http.MethodGet {
			http.Error(w, "GET only", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(Health{Protocol: ProtocolVersion, Tasks: wk.tasks.Load()})
	case ComputePath:
		wk.compute(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (wk *Worker) compute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if v := r.Header.Get(ProtocolHeader); v != strconv.Itoa(ProtocolVersion) {
		http.Error(w, fmt.Sprintf("protocol version %q, this worker speaks %d", v, ProtocolVersion), http.StatusBadRequest)
		return
	}
	var task Task
	if err := gob.NewDecoder(http.MaxBytesReader(w, r.Body, wk.opts.MaxRequestBytes)).Decode(&task); err != nil {
		status := http.StatusBadRequest
		if tooBig := (*http.MaxBytesError)(nil); errors.As(err, &tooBig) {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, "decode task: "+err.Error(), status)
		return
	}
	result, err := Compute(task)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	wk.tasks.Add(1)
	var body bytes.Buffer
	if err := gob.NewEncoder(&body).Encode(result); err != nil {
		http.Error(w, "encode result: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", gobContentType)
	w.Header().Set("Content-Length", strconv.Itoa(body.Len()))
	w.Write(body.Bytes())
}

// RemoteExecutor sends tasks to a worker over HTTP.
type RemoteExecutor struct {
	base   string // http://host:port
	client *http.Client
	max    int64

	sent, received atomic.Uint64 // body bytes
}

// NewRemoteExecutor returns an executor for the worker at addr, a host:port
// or an http:// URL. A nil client uses one without a timeout: the
// coordinator's deadline cancels requests.
func NewRemoteExecutor(addr string, client *http.Client) *RemoteExecutor {
	base := strings.TrimSuffix(addr, "/")
	if !strings.Contains(base, "://") {
		base = "http://" + base
	}
	if client == nil {
		client = &http.Client{}
	}
	return &RemoteExecutor{base: base, client: client, max: DefaultMaxBodyBytes}
}

// Addr returns the worker's base URL.
func (e *RemoteExecutor) Addr() string { return e.base }

// Bytes returns the request and response body bytes exchanged so far.
func (e *RemoteExecutor) Bytes() (sent, received uint64) {
	return e.sent.Load(), e.received.Load()
}

// Compute implements Executor.
func (e *RemoteExecutor) Compute(ctx context.Context, task Task) (Result, error) {
	var body bytes.Buffer
	if err := gob.NewEncoder(&body).Encode(task); err != nil {
		return Result{}, fmt.Errorf("encode task: %w", err)
	}
	if int64(body.Len()) > e.max {
		return Result{}, fmt.Errorf("task is %d bytes, over the %d limit", body.Len(), e.max)
	}
	e.sent.Add(uint64(body.Len()))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.base+ComputePath, &body)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", gobContentType)
	req.Header.Set(ProtocolHeader, strconv.Itoa(ProtocolVersion))
	resp, err := e.client.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return Result{}, fmt.Errorf("worker %s: %s: %s", e.base, resp.Status, strings.TrimSpace(string(msg)))
	}
	if v := resp.Header.Get(ProtocolHeader); v != strconv.Itoa(ProtocolVersion) {
		return Result{}, fmt.Errorf("worker %s answered in protocol version %q", e.base, v)
	}
	counted := &countingReader{r: io.LimitReader(resp.Body, e.max)}
	var result Result
	err = gob.NewDecoder(counted).Decode(&result)
	e.received.Add(counted.n)
	if err != nil {
		return Result{}, fmt.Errorf("worker %s: decode result: %w", e.base, err)
	}
	return result, nil
}

// Health asks the worker whether it is up and speaks this protocol.
func (e *RemoteExecutor) Health(ctx context.Context) (Health, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.base+HealthPath, nil)
	if err != nil {
		return Health{}, err
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return Health{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Health{}, fmt.Errorf("worker %s: %s", e.base, resp.Status)
	}
	var h Health
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&h); err != nil {
		return Health{}, fmt.Errorf("worker %s: health: %w", e.base, err)
	}
	if h.Protocol != ProtocolVersion {
		return h, fmt.Errorf("worker %s speaks protocol version %d, want %d", e.base, h.Protocol, ProtocolVersion)
	}
	return h, nil
}

type countingReader struct {
	r io.Reader
	n uint64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += uint64(n)
	return n, err
}

// HealthMonitor checks a set of workers in the background. Its Live method
// is a coordinator's Options.Live.
type HealthMonitor struct {
	workers []*RemoteExecutor
	timeout time.Duration

	mu   sync.Mutex
	live []bool

	stop chan struct{}
	done chan struct{}
}

// NewHealthMonitor checks every worker once, then again every interval
// until Close. Each check times out after timeout.
func NewHealthMonitor(workers []*RemoteExecutor, interval, timeout time.Duration) *HealthMonitor {
	m := &HealthMonitor{workers: workers, timeout: timeout, live: make([]bool, len(workers)),
		stop: make(chan struct{}), done: make(chan struct{})}
	m.Check()
	go func() {
		defer close(m.done)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-m.stop:
				return
			case <-t.C:
				m.Check()
			}
		}
	}()
	return m
}

// Check checks every worker now, in parallel, and returns the errors of the
// ones that are down (nil entries for live ones).
func (m *HealthMonitor) Check() []error {
	errs := make([]error, len(m.workers))
	var wg sync.WaitGroup
	for i, w := range m.workers {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
			defer cancel()
			_, errs[i] = w.Health(ctx)
		})
	}
	wg.Wait()
	m.mu.Lock()
	for i, err := range errs {
		m.live[i] = err == nil
	}
	m.mu.Unlock()
	return errs
}

// Live reports which workers passed their last check.
func (m *HealthMonitor) Live() []bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]bool(nil), m.live...)
}

// Close stops the background checks.
func (m *HealthMonitor) Close() {
	close(m.stop)
	<-m.done
}

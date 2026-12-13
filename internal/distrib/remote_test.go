package distrib

import (
	"bytes"
	"context"
	"encoding/gob"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackthomas00/simworld/internal/sim"
)

func startWorkers(t *testing.T, n int, opts WorkerOptions) ([]*httptest.Server, []*RemoteExecutor) {
	t.Helper()
	var servers []*httptest.Server
	var remotes []*RemoteExecutor
	for range n {
		s := httptest.NewServer(NewWorker(opts))
		t.Cleanup(s.Close)
		servers = append(servers, s)
		remotes = append(remotes, NewRemoteExecutor(s.URL, nil))
	}
	return servers, remotes
}

func TestRemoteWorkersMatchSequential(t *testing.T) {
	servers, remotes := startWorkers(t, 3, WorkerOptions{})
	executors := make([]Executor, len(remotes))
	for i, r := range remotes {
		executors[i] = r
	}
	sequential := newWorld(t, 30, 3)
	co := coordinator(t, "distrib", 9, 11, executors...)
	w := newWorld(t, 30, 3, sim.WithBehaviorExecutor(co.Generate))
	for tick := 1; tick <= 60; tick++ {
		if err := sequential.Step(); err != nil {
			t.Fatal(err)
		}
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
		if w.StateHash() != sequential.StateHash() {
			t.Fatalf("hash diverged at tick %d", tick)
		}
	}
	for i, r := range remotes {
		h, err := r.Health(context.Background())
		if err != nil || h.Tasks == 0 {
			t.Errorf("worker %d: health %+v, %v", i, h, err)
		}
		if sent, received := r.Bytes(); sent == 0 || received == 0 {
			t.Errorf("worker %d: %d bytes sent, %d received", i, sent, received)
		}
	}

	// One worker goes away: its regions move to the others and the run is
	// unchanged.
	servers[1].Close()
	for tick := 61; tick <= 80; tick++ {
		if err := sequential.Step(); err != nil {
			t.Fatal(err)
		}
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
		if w.StateHash() != sequential.StateHash() {
			t.Fatalf("hash diverged at tick %d", tick)
		}
	}
	if co.Stats().Errors == 0 {
		t.Fatal("the closed worker was never tried")
	}
}

func encodeTask(t *testing.T) []byte {
	t.Helper()
	w := newWorld(t, 30, 1)
	config, e := scaledConfig(30, 1)
	region := sim.Region{ID: 0, Bounds: sim.Rect{MaxX: 10, MaxY: 10}}
	in, err := sim.NewRegionInput(config, w.State(), region, sim.HaloWidth(e.Behavior))
	if err != nil {
		t.Fatal(err)
	}
	task := Task{Version: ProtocolVersion, ID: WorkID{WorldID: "w", Region: 0, Epoch: 1, InputHash: sim.HashRegionTask(config, e.Behavior, in)},
		Config: config, Rules: e.Behavior, Input: in}
	var b bytes.Buffer
	if err := gob.NewEncoder(&b).Encode(task); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestWorkerRefusesBadRequests(t *testing.T) {
	servers, _ := startWorkers(t, 1, WorkerOptions{})
	tiny, _ := startWorkers(t, 1, WorkerOptions{MaxRequestBytes: 1 << 10})
	url := servers[0].URL
	good := encodeTask(t)
	bad := func() []byte {
		// A task whose input hash does not match.
		var task Task
		if err := gob.NewDecoder(bytes.NewReader(good)).Decode(&task); err != nil {
			t.Fatal(err)
		}
		task.ID.InputHash[0] ^= 1
		var b bytes.Buffer
		gob.NewEncoder(&b).Encode(task)
		return b.Bytes()
	}()
	tests := []struct {
		name     string
		method   string
		path     string
		protocol string
		body     []byte
		want     int
	}{
		{"good", http.MethodPost, ComputePath, strconv.Itoa(ProtocolVersion), good, http.StatusOK},
		{"wrong method", http.MethodGet, ComputePath, strconv.Itoa(ProtocolVersion), nil, http.StatusMethodNotAllowed},
		{"no protocol", http.MethodPost, ComputePath, "", good, http.StatusBadRequest},
		{"other protocol", http.MethodPost, ComputePath, "99", good, http.StatusBadRequest},
		{"garbage", http.MethodPost, ComputePath, strconv.Itoa(ProtocolVersion), []byte("not gob"), http.StatusBadRequest},
		{"too large", http.MethodPost, "tiny" + ComputePath, strconv.Itoa(ProtocolVersion), good, http.StatusRequestEntityTooLarge},
		{"bad task", http.MethodPost, ComputePath, strconv.Itoa(ProtocolVersion), bad, http.StatusUnprocessableEntity},
		{"health", http.MethodGet, HealthPath, "", nil, http.StatusOK},
		{"health by post", http.MethodPost, HealthPath, "", nil, http.StatusMethodNotAllowed},
		{"unknown path", http.MethodGet, "/v2/compute", "", nil, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := url + tt.path
			if path, ok := strings.CutPrefix(tt.path, "tiny"); ok {
				target = tiny[0].URL + path // a worker with a 1 KB limit
			}
			req, _ := http.NewRequest(tt.method, target, bytes.NewReader(tt.body))
			if tt.protocol != "" {
				req.Header.Set(ProtocolHeader, tt.protocol)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != tt.want {
				t.Fatalf("status %d, want %d", resp.StatusCode, tt.want)
			}
			if resp.Header.Get(ProtocolHeader) != strconv.Itoa(ProtocolVersion) {
				t.Fatal("response does not carry the protocol version")
			}
		})
	}
}

func TestRemoteExecutorReportsWorkerErrors(t *testing.T) {
	tests := map[string]http.HandlerFunc{
		"error status": func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", http.StatusInternalServerError) },
		"other protocol": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(ProtocolHeader, "99")
			w.Write([]byte("x"))
		},
		"garbage body": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(ProtocolHeader, strconv.Itoa(ProtocolVersion))
			w.Write([]byte("not gob"))
		},
	}
	for name, h := range tests {
		t.Run(name, func(t *testing.T) {
			s := httptest.NewServer(h)
			defer s.Close()
			if _, err := NewRemoteExecutor(s.URL, nil).Compute(context.Background(), Task{}); err == nil {
				t.Fatal("no error")
			}
		})
	}
}

// The coordinator's deadline cancels a request to a worker that hangs.
func TestRemoteRequestsAreCancelledAtTheDeadline(t *testing.T) {
	// The server only notices a cancelled request once the body is read.
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer hang.Close()
	_, remotes := startWorkers(t, 1, WorkerOptions{})
	co, err := New(Options{WorldID: "distrib", RegionWidth: 15, RegionHeight: 15, Deadline: 100 * time.Millisecond,
		Executors: []Executor{NewRemoteExecutor(hang.URL, nil), remotes[0]}})
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t, 30, 1, sim.WithBehaviorExecutor(co.Generate))
	start := time.Now()
	if err := w.Step(); err != nil {
		t.Fatal(err)
	}
	if st := co.Stats(); st.Timeouts != 2 || time.Since(start) > 5*time.Second {
		t.Fatalf("stats %+v after %v", st, time.Since(start))
	}
}

func TestHealthMonitor(t *testing.T) {
	servers, remotes := startWorkers(t, 2, WorkerOptions{})
	wrong := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"protocol":99}`))
	}))
	defer wrong.Close()
	all := append(remotes, NewRemoteExecutor(wrong.URL, nil), NewRemoteExecutor("127.0.0.1:1", nil))
	m := NewHealthMonitor(all, time.Hour, time.Second)
	defer m.Close()
	if got := m.Live(); !equalBools(got, []bool{true, true, false, false}) {
		t.Fatalf("live %v", got)
	}
	servers[0].Close()
	errs := m.Check()
	if errs[0] == nil || errs[1] != nil || !strings.Contains(errs[2].Error(), "protocol version 99") {
		t.Fatalf("errors %v", errs)
	}
	if got := m.Live(); !equalBools(got, []bool{false, true, false, false}) {
		t.Fatalf("live %v", got)
	}
}

func equalBools(a, b []bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

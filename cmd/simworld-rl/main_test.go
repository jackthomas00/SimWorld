package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackthomas00/simworld/internal/rl"
)

func resetRequest(env uint32, seed uint64) []byte {
	b := binary.LittleEndian.AppendUint32([]byte{'R'}, env)
	return binary.LittleEndian.AppendUint64(b, seed)
}

// The bytes a client gets back are what the environments return directly.
func TestServeMatchesDirectEnvs(t *testing.T) {
	config := rl.DefaultConfig()
	actions := [][]byte{{9, 1}, {5, 0}, {2, 9}}

	var in, want bytes.Buffer
	var envs [2]*rl.Env
	for i := range envs {
		in.Write(resetRequest(uint32(i), uint64(i+40)))
		env, err := rl.NewEnv(config)
		if err != nil {
			t.Fatal(err)
		}
		obs, err := env.Reset(uint64(i + 40))
		if err != nil {
			t.Fatal(err)
		}
		envs[i] = env
		want.WriteByte(0)
		binary.Write(&want, binary.LittleEndian, obs)
	}
	for _, a := range actions {
		in.WriteByte('S')
		in.Write(a)
		var rewards []float32
		var terminated, truncated []bool
		want.WriteByte(0)
		for i, env := range envs {
			r, err := env.Step(rl.Action(a[i]))
			if err != nil {
				t.Fatal(err)
			}
			binary.Write(&want, binary.LittleEndian, r.Observation)
			rewards = append(rewards, float32(r.Reward))
			terminated, truncated = append(terminated, r.Terminated), append(truncated, r.Truncated)
		}
		binary.Write(&want, binary.LittleEndian, rewards)
		binary.Write(&want, binary.LittleEndian, terminated)
		binary.Write(&want, binary.LittleEndian, truncated)
	}

	var out bytes.Buffer
	if err := serve(&in, &out, config, 2); err != nil {
		t.Fatal(err)
	}
	line, err := out.ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var h hello
	if err := json.Unmarshal(line, &h); err != nil {
		t.Fatal(err)
	}
	if h != (hello{Protocol: 2, Envs: 2, ObservationSize: 99, Actions: 10, ViewRadius: 3, MaxSteps: 500, Width: 16, Height: 16}) {
		t.Errorf("hello = %+v", h)
	}
	if !bytes.Equal(out.Bytes(), want.Bytes()) {
		t.Error("the served episodes differ from the direct ones")
	}
}

func TestServeReportsBadRequests(t *testing.T) {
	for name, tt := range map[string]struct {
		request []byte
		want    string
	}{
		"unknown request":     {[]byte{'X'}, "unknown request"},
		"unknown environment": {resetRequest(1, 0), "no environment 1"},
		"view before reset":   {[]byte{'V', 0, 0, 0, 0}, "call Reset"},
		"step before reset":   {[]byte{'S', 0}, "call Reset"},
		"bad action":          {append(resetRequest(0, 1), 'S', 10), "invalid action"},
	} {
		var out bytes.Buffer
		err := serve(bytes.NewReader(tt.request), &out, rl.DefaultConfig(), 1)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error %v, want %q", name, err, tt.want)
		}
		if !strings.Contains(out.String(), tt.want) {
			t.Errorf("%s: the client was not told", name)
		}
	}
	if err := serve(bytes.NewReader([]byte{'R', 0}), &bytes.Buffer{}, rl.DefaultConfig(), 1); err == nil {
		t.Error("a request cut short was accepted")
	}
}

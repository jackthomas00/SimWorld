// Command simworld-rl serves reinforcement learning environments to another
// process over stdin and stdout. The Python package in python/ starts it.
//
// It first writes one line of JSON describing the environments (hello), then
// answers requests until stdin closes. All numbers are little-endian:
//
//	'R' env:u32 seed:u64   start an episode in one environment
//	                       -> 0, observation
//	'S' action:u8 (one per environment)
//	                       step every environment
//	                       -> 0, observations, rewards, terminated, truncated
//	'V' env:u32            look at one environment's whole world, to draw it
//	                       -> 0, food in every cell, x, y, energy, alive
//
// Observations, rewards and everything in a view are float32 and the flags are
// bytes, each grouped by environment. A request that fails is answered with 1, a u32 length and a
// message, after which the process exits. An environment whose episode ended
// must be reset before the next step.
package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"

	"github.com/jackthomas00/simworld/internal/rl"
)

const protocolVersion = 2

type hello struct {
	Protocol        int   `json:"protocol"`
	Envs            int   `json:"envs"`
	ObservationSize int   `json:"observation_size"`
	Actions         int   `json:"actions"`
	ViewRadius      int32 `json:"view_radius"`
	MaxSteps        int   `json:"max_steps"`
	Width           int32 `json:"width"`
	Height          int32 `json:"height"`
}

func main() {
	envs := flag.Int("envs", 1, "number of environments")
	flag.Parse()
	if err := serve(os.Stdin, os.Stdout, rl.DefaultConfig(), *envs); err != nil {
		fmt.Fprintln(os.Stderr, "simworld-rl:", err)
		os.Exit(1)
	}
}

func serve(r io.Reader, w io.Writer, config rl.Config, n int) error {
	if n < 1 {
		return fmt.Errorf("need at least one environment: %d", n)
	}
	envs := make([]*rl.Env, n)
	for i := range envs {
		env, err := rl.NewEnv(config)
		if err != nil {
			return err
		}
		envs[i] = env
	}

	in, out := bufio.NewReader(r), bufio.NewWriter(w)
	if err := json.NewEncoder(out).Encode(hello{
		Protocol: protocolVersion, Envs: n, ObservationSize: config.ObservationSize(),
		Actions: rl.NumActions, ViewRadius: config.ViewRadius, MaxSteps: config.MaxSteps,
		Width: config.Width, Height: config.Height,
	}); err != nil {
		return err
	}

	actions := make([]byte, n)
	var reply []byte
	for {
		if err := out.Flush(); err != nil {
			return err
		}
		kind, err := in.ReadByte()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}

		var failed error
		switch kind {
		case 'R':
			var body [12]byte
			if _, err := io.ReadFull(in, body[:]); err != nil {
				return err
			}
			reply, failed = reset(envs, binary.LittleEndian.Uint32(body[:]), binary.LittleEndian.Uint64(body[4:]), reply[:0])
		case 'S':
			if _, err := io.ReadFull(in, actions); err != nil {
				return err
			}
			reply, failed = step(envs, actions, reply[:0])
		case 'V':
			var body [4]byte
			if _, err := io.ReadFull(in, body[:]); err != nil {
				return err
			}
			reply, failed = view(envs, binary.LittleEndian.Uint32(body[:]), reply[:0])
		default:
			failed = fmt.Errorf("unknown request %q", kind)
		}
		if failed != nil {
			message := failed.Error()
			out.WriteByte(1)
			out.Write(binary.LittleEndian.AppendUint32(nil, uint32(len(message))))
			out.WriteString(message)
			return errors.Join(failed, out.Flush())
		}
		out.WriteByte(0)
		out.Write(reply)
	}
}

func reset(envs []*rl.Env, i uint32, seed uint64, reply []byte) ([]byte, error) {
	if uint64(i) >= uint64(len(envs)) {
		return nil, fmt.Errorf("no environment %d", i)
	}
	obs, err := envs[i].Reset(seed)
	if err != nil {
		return nil, fmt.Errorf("reset environment %d: %w", i, err)
	}
	return appendFloats(reply, obs...), nil
}

func view(envs []*rl.Env, i uint32, reply []byte) ([]byte, error) {
	if uint64(i) >= uint64(len(envs)) {
		return nil, fmt.Errorf("no environment %d", i)
	}
	v, err := envs[i].View()
	if err != nil {
		return nil, fmt.Errorf("view environment %d: %w", i, err)
	}
	var alive float32
	if v.Alive {
		alive = 1
	}
	reply = appendFloats(reply, v.Food...)
	return appendFloats(reply, float32(v.X), float32(v.Y), float32(v.Energy), alive), nil
}

func step(envs []*rl.Env, actions, reply []byte) ([]byte, error) {
	results := make([]rl.StepResult, len(envs))
	for i, env := range envs {
		result, err := env.Step(rl.Action(actions[i]))
		if err != nil {
			return nil, fmt.Errorf("step environment %d: %w", i, err)
		}
		results[i] = result
		reply = appendFloats(reply, result.Observation...)
	}
	for _, r := range results {
		reply = appendFloats(reply, float32(r.Reward))
	}
	for _, r := range results {
		reply = appendFlag(reply, r.Terminated)
	}
	for _, r := range results {
		reply = appendFlag(reply, r.Truncated)
	}
	return reply, nil
}

func appendFloats(b []byte, values ...float32) []byte {
	for _, v := range values {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	return b
}

func appendFlag(b []byte, set bool) []byte {
	if set {
		return append(b, 1)
	}
	return append(b, 0)
}

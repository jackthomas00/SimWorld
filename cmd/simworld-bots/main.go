// Command simworld-bots load-tests the game server with simulated players
// (see internal/game/bots) and prints what they measured.
//
// With -url it targets a running server (cmd/simworld-game). Without it, it
// starts a fresh in-process server for each run, which allows sweeping tick
// rates: every combination of -hz and -bots is one run, and each run ends
// with a markdown table row for docs/game-history.md.
//
//	go run ./cmd/simworld-bots -hz 2,5,10 -bots 10,100 -duration 20s
//	go run ./cmd/simworld-bots -url http://localhost:8090 -bots 50 -latency 40ms -jitter 20ms
//
// In-process runs share the machine between the server and the bots, so
// heavy runs measure both; -url against a server on another machine
// separates them.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/jackthomas00/simworld/internal/game"
	"github.com/jackthomas00/simworld/internal/game/bots"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("simworld-bots", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		url      = fs.String("url", "", "game server to test; empty starts an in-process server per run")
		botList  = fs.String("bots", "10", "bots per run: a list, e.g. 10,50,200")
		hzList   = fs.String("hz", "5", "in-process only: tick rates to run, e.g. 2,5,10")
		size     = fs.Int("size", 64, "in-process only: world width and height")
		seed     = fs.Uint64("seed", 3, "in-process only: world seed; also seeds the bots")
		duration = fs.Duration("duration", 20*time.Second, "length of each run")
		ticks    = fs.Int("ticks", 0, "in-process only: length of each run in ticks instead of -duration, so runs at different rates cover the same ticks of the world")
		latency  = fs.Duration("latency", 0, "one-way latency added to each direction")
		radii    = fs.String("radius", "7", "in-process only: view radii to run, e.g. -1,7 (-1 sends the whole world)")
		fullUpd  = fs.Bool("full-updates", false, "in-process only: send whole windows every tick instead of changes")
		village  = fs.Bool("village", true, "in-process only: build the villages, in the first of which players without a bed start")
		jitter   = fs.Duration("jitter", 0, "up to this much extra latency per message")
	)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	usage := func(format string, a ...any) int {
		fmt.Fprintf(stderr, format+"\n", a...)
		return 2
	}
	if fs.NArg() > 0 {
		return usage("unexpected arguments: %v", fs.Args())
	}
	botCounts, err := parseList(*botList, strconv.Atoi)
	if err != nil {
		return usage("-bots: %v", err)
	}
	rates, err := parseList(*hzList, func(s string) (float64, error) { return strconv.ParseFloat(s, 64) })
	if err != nil {
		return usage("-hz: %v", err)
	}
	radiusList, err := parseList(*radii, strconv.Atoi)
	if err != nil {
		return usage("-radius: %v", err)
	}
	for _, r := range radiusList {
		if r == 0 || r < -1 {
			return usage("-radius values must be positive, or -1 for the whole world")
		}
	}
	if *url != "" {
		explicit := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
		for _, name := range []string{"hz", "size", "ticks", "radius", "full-updates", "village"} {
			if explicit[name] {
				return usage("-%s sets up the in-process server; it cannot be used with -url", name)
			}
		}
		rates = []float64{0}  // the server's own rate
		radiusList = []int{0} // the server's own view
	}
	if *size < 4 || *duration <= 0 || *ticks < 0 {
		return usage("-size must be at least 4, -duration positive and -ticks not negative")
	}
	for _, r := range rates {
		if *url == "" && r <= 0 {
			return usage("-hz values must be positive")
		}
	}
	for _, n := range botCounts {
		if n <= 0 {
			return usage("-bots values must be positive")
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var rows []string
	for _, hz := range rates {
		for _, radius := range radiusList {
			for _, n := range botCounts {
				if ctx.Err() != nil {
					break
				}
				target, finish := *url, func() error { return nil }
				if target == "" {
					target, finish, err = serve(ctx, *seed, int32(*size), *village, hz, game.Options{ViewRadius: radius, FullUpdates: *fullUpd})
					if err != nil {
						fmt.Fprintln(stderr, err)
						return 1
					}
				}
				length := *duration
				if *ticks > 0 {
					length = time.Duration(float64(*ticks) / hz * float64(time.Second))
				}
				mode := viewLabel(radius, *fullUpd)
				fmt.Fprintf(stdout, "== %d bots, %s, %s, latency %s ± %s, %s\n", n, rateLabel(hz), mode, *latency, *jitter, length)
				r, err := bots.Run(ctx, bots.Config{URL: target, Bots: n, Duration: length, Latency: *latency, Jitter: *jitter, Seed: *seed})
				if err != nil {
					fmt.Fprintln(stderr, err)
					finish()
					return 1
				}
				st, stErr := fetchStats(target)
				if err := finish(); err != nil {
					fmt.Fprintln(stderr, err)
					return 1
				}
				fmt.Fprint(stdout, r.Summary())
				if stErr != nil {
					fmt.Fprintf(stdout, "server stats unavailable: %v\n", stErr)
				} else {
					fmt.Fprintf(stdout, "server: %d ticks, %d late; per tick step %.0fµs (max %d), persist %.0fµs (max %d), build %.0fµs (max %d), push %.0fµs (max %d); %d events of %.2f KB, %.1fµs each to encode; %d dropped\n",
						st.Ticks, st.LateTicks, st.Step.Mean, st.Step.Max, st.Persist.Mean, st.Persist.Max, st.Build.Mean, st.Build.Max, st.Push.Mean, st.Push.Max,
						st.EventsSent, st.EventBytes/1e3, st.EncodeMicro, st.DroppedEvents)
				}
				fmt.Fprintln(stdout)
				rows = append(rows, row(hz, mode, n, *latency, r, st))
			}
		}
	}
	fmt.Fprintln(stdout, "| Tick rate | View | Bots | Latency | Ticks/s seen | Missed | KB/bot/tick | MB/s out | p50 | p99 | Missed a tick | Step µs | Push µs | Encode µs/event | Late ticks |")
	fmt.Fprintln(stdout, "| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |")
	for _, r := range rows {
		fmt.Fprintln(stdout, r)
	}
	return 0
}

// serve starts a fresh in-process game server recording to a temporary
// directory. finish stops it and removes the recording.
func serve(ctx context.Context, seed uint64, size int32, village bool, hz float64, opts game.Options) (string, func() error, error) {
	settings := game.DefaultWorldSettings()
	if !village {
		settings.Villages = 0
	}
	w, err := game.NewWorld(seed, size, settings)
	if err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp("", "simworld-bots-")
	if err != nil {
		return "", nil, err
	}
	opts.Dir = dir
	srv, err := game.New(w, opts)
	if err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	ts := httptest.NewServer(srv.Handler())
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- srv.Run(runCtx, time.Duration(float64(time.Second)/hz)) }()
	return ts.URL, func() error {
		cancel()
		err := <-done
		ts.Close()
		os.RemoveAll(dir)
		return err
	}, nil
}

func fetchStats(url string) (game.Stats, error) {
	var st game.Stats
	res, err := http.Get(url + "/game/stats")
	if err != nil {
		return st, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return st, fmt.Errorf("status %d", res.StatusCode)
	}
	return st, json.NewDecoder(res.Body).Decode(&st)
}

func row(hz float64, mode string, n int, latency time.Duration, r bots.Report, st game.Stats) string {
	var late uint64
	for lag, count := range r.TickLag {
		if lag > 1 {
			late += count
		}
	}
	var resolved uint64
	for _, count := range r.TickLag {
		resolved += count
	}
	missedTick := "–"
	if resolved > 0 {
		missedTick = fmt.Sprintf("%.1f%%", 100*float64(late)/float64(resolved))
	}
	ms := func(d time.Duration) string { return strconv.FormatInt(d.Milliseconds(), 10) + " ms" }
	return fmt.Sprintf("| %s | %s | %d | %s | %.2f | %d | %.2f | %.2f | %s | %s | %s | %.0f | %.0f | %.1f | %d |",
		rateLabel(hz), mode, n, latency, r.TickRate, r.MissedTicks, r.BytesPerTick/1e3, r.Downstream/1e6,
		ms(r.Latency.P50), ms(r.Latency.P99), missedTick, st.Step.Mean, st.Push.Mean, st.EncodeMicro, st.LateTicks)
}

func viewLabel(radius int, full bool) string {
	switch {
	case radius == 0:
		return "server's"
	case radius < 0:
		return "whole world"
	case full:
		return fmt.Sprintf("%dx%d, full", 2*radius+1, 2*radius+1)
	}
	return fmt.Sprintf("%dx%d, changes", 2*radius+1, 2*radius+1)
}

func rateLabel(hz float64) string {
	if hz == 0 {
		return "server's"
	}
	return strconv.FormatFloat(hz, 'g', -1, 64) + " Hz"
}

func parseList[T any](s string, parse func(string) (T, error)) ([]T, error) {
	var out []T
	for _, part := range strings.Split(s, ",") {
		v, err := parse(strings.TrimSpace(part))
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

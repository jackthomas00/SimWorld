// Package bots runs simulated players against a game server (internal/game)
// to measure it under load. Bots use only the public HTTP and server-sent
// events API, with their own copy of the wire types, as any client would.
//
// Each bot joins, reads the event stream and keeps one input in flight:
// after a tick it decides (run from a predator it can see close by, else eat
// if hungry and a herbivore or a plant is in reach, else take wood from a tree or stone from an outcrop
// in reach while there is room for it, else now and then plant a seed or
// build a wall or a door, else step to a random free neighbor, doors included; one that is boxed in
// takes a wall down), sends the input, and waits for its
// outcome before deciding again. Optional one-way latency, with jitter, is
// added to both directions.
//
// Bot behavior depends on timing, so runs are not reproducible; the server's
// recording of a run is, as for any session.
package bots

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Config describes one load run.
type Config struct {
	URL      string // the game server, e.g. http://localhost:8090
	Bots     int
	Duration time.Duration
	// Latency is added to each direction: before an input is sent and
	// before a received event is seen. Jitter adds up to that much more,
	// uniformly, per message.
	Latency time.Duration
	Jitter  time.Duration
	// Hungry is the energy below which a bot eats when it can. Zero means
	// three quarters of what the server calls well fed.
	Hungry int64
	Seed   uint64
	// Client is used for every request; nil builds one with enough idle
	// connections for every bot.
	Client *http.Client
}

// Report is what one run measured. Latencies are end to end: from the bot
// deciding an input to it seeing that input's outcome, including both
// directions of latency and the wait for the tick.
type Report struct {
	Bots     int
	Duration time.Duration

	// TickRate is the rate at which ticks were seen, from the first to the
	// last tick any bot saw.
	TickRate float64
	// MissedTicks are ticks a bot never saw because the server replaced
	// an unread event with a newer one.
	MissedTicks uint64
	TicksSeen   uint64 // summed over bots

	// BytesPerTick is what one bot received per tick seen, on average.
	BytesPerTick float64
	// Downstream is the total rate of event bytes to all bots.
	Downstream float64 // bytes per second

	Inputs   uint64
	Latency  Percentiles
	TickLag  map[int]uint64 // ticks from decision to outcome: 1 means the next tick
	Outcomes map[string]uint64
	TimedOut uint64 // inputs with no outcome after InputTimeout
	Deaths   uint64
	Errors   []string // the first few request errors, if any
	Failures uint64   // requests that failed
}

// Percentiles of a duration sample.
type Percentiles struct {
	P50, P90, P99, Max time.Duration
}

// InputTimeout is how long a bot waits for an input's outcome before giving
// up on it and deciding again.
const InputTimeout = 3 * time.Second

// Run runs cfg.Bots bots for cfg.Duration and reports what they measured.
func Run(ctx context.Context, cfg Config) (Report, error) {
	if cfg.Bots <= 0 || cfg.Duration <= 0 {
		return Report{}, errors.New("bots: need at least one bot and a positive duration")
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Transport: &http.Transport{
			MaxIdleConns:        cfg.Bots * 2,
			MaxIdleConnsPerHost: cfg.Bots * 2,
		}}
	}

	ctx, cancel := context.WithTimeout(ctx, cfg.Duration)
	defer cancel()
	shared := &totals{outcomes: map[string]uint64{}, tickLag: map[int]uint64{}}
	var wg sync.WaitGroup
	for i := range cfg.Bots {
		b := &bot{
			cfg:    cfg,
			client: client,
			rng:    rand.New(rand.NewPCG(cfg.Seed, uint64(i))),
			totals: shared,
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			b.run(ctx)
		}()
	}
	wg.Wait()
	return shared.report(cfg), nil
}

// totals collects every bot's measurements.
type totals struct {
	mu          sync.Mutex
	latencies   []time.Duration
	tickLag     map[int]uint64
	outcomes    map[string]uint64
	timedOut    uint64
	deaths      uint64
	ticksSeen   uint64
	missed      uint64
	bytes       uint64
	firstTick   uint64
	firstAt     time.Time
	lastTick    uint64
	lastAt      time.Time
	failures    uint64
	errors      []string
	inputs      uint64
	sawAnyTicks bool
}

func (t *totals) fail(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.failures++
	if len(t.errors) < 5 {
		t.errors = append(t.errors, err.Error())
	}
}

func (t *totals) report(cfg Config) Report {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := Report{
		Bots:        cfg.Bots,
		Duration:    cfg.Duration,
		MissedTicks: t.missed,
		TicksSeen:   t.ticksSeen,
		Inputs:      t.inputs,
		TickLag:     t.tickLag,
		Outcomes:    t.outcomes,
		TimedOut:    t.timedOut,
		Deaths:      t.deaths,
		Errors:      t.errors,
		Failures:    t.failures,
		Downstream:  float64(t.bytes) / cfg.Duration.Seconds(),
	}
	if t.ticksSeen > 0 {
		r.BytesPerTick = float64(t.bytes) / float64(t.ticksSeen)
	}
	if span := t.lastAt.Sub(t.firstAt); t.sawAnyTicks && span > 0 {
		r.TickRate = float64(t.lastTick-t.firstTick) / span.Seconds()
	}
	if n := len(t.latencies); n > 0 {
		slices.Sort(t.latencies)
		at := func(q float64) time.Duration { return t.latencies[min(n-1, int(q*float64(n)))] }
		r.Latency = Percentiles{P50: at(0.50), P90: at(0.90), P99: at(0.99), Max: t.latencies[n-1]}
	}
	return r
}

// Wire types: the parts of the game server's events a bot reads.

// tickEvent is a window: whole on a stream's first event (Full), and after
// that only what changed. Energy is exact only for the bot's own creature
// and plants near it; elsewhere the server sends coarse values a bot does
// not need.
type tickEvent struct {
	Tick       uint64      `json:"tick"`
	Width      int32       `json:"width"`
	Height     int32       `json:"height"`
	Full       bool        `json:"full"`
	Creatures  []creature  `json:"creatures"`
	Plants     []plant     `json:"plants"`
	Structures []structure `json:"structures"`
	Removed    []uint64    `json:"removed"`
}

// The creature kinds a bot cares about (sim.EntityKind).
const (
	kindHerbivore = 2
	kindPredator  = 3
)

// The structure kinds a bot cares about (sim.StructureKind).
const (
	structureTree    = 1
	structureDoor    = 3
	structureOutcrop = 4
	structureBed     = 5
)

// doorOdds is how many of the things a bot builds are doors, one in so many,
// where it has the wood.
const doorOdds = 3

// buildOdds is how rarely a bot that could build does: once in so many
// decisions. Often enough to load the server with walls, and rarely enough to
// leave room to walk.
const buildOdds = 8

// plantOdds is how rarely a bot with a seed plants it.
const plantOdds = 8

// wary is how near a predator may come before a bot runs: one step more than
// predators see.
const wary = 4

type creature struct {
	ID     uint64 `json:"id"`
	Kind   uint8  `json:"kind"`
	X      int32  `json:"x"`
	Y      int32  `json:"y"`
	Energy *int64 `json:"energy"`
	Wood   int64  `json:"wood"`
	Stone  int64  `json:"stone"`
	Seeds  int64  `json:"seeds"`
}

type plant struct {
	ID     uint64 `json:"id"`
	X      int32  `json:"x"`
	Y      int32  `json:"y"`
	Energy *int64 `json:"energy"`
}

type structure struct {
	ID   uint64 `json:"id"`
	Kind uint8  `json:"kind"`
	X    int32  `json:"x"`
	Y    int32  `json:"y"`
}

type youEvent struct {
	Tick     uint64    `json:"tick"`
	Creature uint64    `json:"creature"`
	Outcomes []outcome `json:"outcomes"`
}

type outcome struct {
	Input    string `json:"input"`
	Result   string `json:"result"`
	Accepted bool   `json:"accepted"`
}

type position struct {
	X int32 `json:"x"`
	Y int32 `json:"y"`
}

type event struct {
	name string
	data []byte
	at   time.Time // when the bot sees it, latency included
}

type bot struct {
	cfg    Config
	client *http.Client
	rng    *rand.Rand
	totals *totals
	token  string

	// From /game/rules.
	bite, hungry    int64
	carry, wallWood int64 // zero when the world has no building
	doorWood        int64 // zero when the world has no doors
	bedWood         int64 // with bedStone, zero when the world has no beds
	bedStone        int64
	hearthWood      int64 // the same for hearths
	hearthStone     int64
	stoneCarry      int64 // zero when the world has no stone
	// From /game/terrain: a bit per cell, set where there is water.
	water      []byte
	waterWidth int32

	creature uint64
	lastTick uint64
	// What the bot knows of the world: its window, kept from events.
	width, height int32
	creatures     map[uint64]creature
	plants        map[uint64]plant
	structures    map[uint64]structure

	// The input in flight, if any.
	pending     string // "move", "feed", "gather", "build" or "plant"
	decidedAt   time.Time
	decidedTick uint64
}

func (b *bot) delay() time.Duration {
	d := b.cfg.Latency
	if b.cfg.Jitter > 0 {
		d += time.Duration(b.rng.Int64N(int64(b.cfg.Jitter)))
	}
	return d
}

func (b *bot) run(ctx context.Context) {
	if err := b.join(ctx); err != nil {
		if ctx.Err() == nil {
			b.totals.fail(err)
		}
		return
	}
	defer b.leave()

	events := make(chan event, 64)
	go b.read(ctx, events)
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			if wait := time.Until(ev.at); wait > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
			}
			b.handle(ctx, ev)
		}
	}
}

func (b *bot) join(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.cfg.URL+"/game/join", nil)
	if err != nil {
		return err
	}
	res, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("join: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		return fmt.Errorf("join: status %d", res.StatusCode)
	}
	var j struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(res.Body).Decode(&j); err != nil {
		return fmt.Errorf("join: %w", err)
	}
	b.token = j.Token
	if err := b.readRules(ctx); err != nil {
		return err
	}
	return b.readTerrain(ctx)
}

// readRules asks the server how much a bot may eat and when it is hungry.
func (b *bot) readRules(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.cfg.URL+"/game/rules", nil)
	if err != nil {
		return err
	}
	res, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("rules: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("rules: status %d", res.StatusCode)
	}
	var r struct {
		Bite int64 `json:"bite"`
		Full int64 `json:"full"`

		Carry       int64 `json:"carry"`
		WallWood    int64 `json:"wallWood"`
		DoorWood    int64 `json:"doorWood"`
		BedWood     int64 `json:"bedWood"`
		BedStone    int64 `json:"bedStone"`
		HearthWood  int64 `json:"hearthWood"`
		HearthStone int64 `json:"hearthStone"`

		StoneCarry int64 `json:"stoneCarry"`
	}
	if err := json.NewDecoder(res.Body).Decode(&r); err != nil {
		return fmt.Errorf("rules: %w", err)
	}
	b.bite, b.hungry = r.Bite, b.cfg.Hungry
	b.carry, b.wallWood, b.doorWood = r.Carry, r.WallWood, r.DoorWood
	b.bedWood, b.bedStone = r.BedWood, r.BedStone
	b.hearthWood, b.hearthStone = r.HearthWood, r.HearthStone
	b.stoneCarry = r.StoneCarry
	if b.hungry == 0 {
		b.hungry = r.Full * 3 / 4
	}
	return nil
}

// readTerrain asks the server where the water is.
func (b *bot) readTerrain(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.cfg.URL+"/game/terrain", nil)
	if err != nil {
		return err
	}
	res, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("terrain: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("terrain: status %d", res.StatusCode)
	}
	var t struct {
		Width int32  `json:"width"`
		Water []byte `json:"water"`
	}
	if err := json.NewDecoder(res.Body).Decode(&t); err != nil {
		return fmt.Errorf("terrain: %w", err)
	}
	b.water, b.waterWidth = t.Water, t.Width
	return nil
}

// wet reports whether a cell is under water.
func (b *bot) wet(p position) bool {
	if len(b.water) == 0 || p.X < 0 || p.Y < 0 || p.X >= b.waterWidth {
		return false
	}
	i := int(p.Y)*int(b.waterWidth) + int(p.X)
	return i/8 < len(b.water) && b.water[i/8]>>(i%8)&1 == 1
}

// leave ends the session so repeated runs against one server start clean.
func (b *bot) leave() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.cfg.URL+"/game/leave", nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+b.token)
	if res, err := b.client.Do(req); err == nil {
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
	}
}

// read parses the event stream and queues each event to be seen after the
// downstream latency.
func (b *bot) read(ctx context.Context, out chan<- event) {
	defer close(out)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.cfg.URL+"/game/events?token="+b.token, nil)
	if err != nil {
		return
	}
	res, err := b.client.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			b.totals.fail(fmt.Errorf("events: %w", err))
		}
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b.totals.fail(fmt.Errorf("events: status %d", res.StatusCode))
		return
	}
	r := bufio.NewReaderSize(res.Body, 64<<10)
	var name string
	var data []byte
	var size int
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, io.EOF) {
				b.totals.fail(fmt.Errorf("events: %w", err))
			}
			return
		}
		size += len(line)
		line = bytes.TrimRight(line, "\n")
		switch {
		case len(line) == 0:
			b.totals.mu.Lock()
			b.totals.bytes += uint64(size)
			b.totals.mu.Unlock()
			ev := event{name: name, data: data, at: time.Now().Add(b.delay())}
			name, data, size = "", nil, 0
			select {
			case out <- ev:
			case <-ctx.Done():
				return
			}
		case bytes.HasPrefix(line, []byte("event: ")):
			name = string(line[len("event: "):])
		case bytes.HasPrefix(line, []byte("data: ")):
			data = line[len("data: "):]
		}
	}
}

func (b *bot) handle(ctx context.Context, ev event) {
	switch ev.name {
	case "tick":
		var head tickEvent
		if err := json.Unmarshal(ev.data, &head); err != nil {
			b.totals.fail(fmt.Errorf("tick event: %w", err))
			return
		}
		b.apply(head)
		t := b.totals
		t.mu.Lock()
		t.ticksSeen++
		if b.lastTick != 0 && head.Tick > b.lastTick+1 {
			t.missed += head.Tick - b.lastTick - 1
		}
		if !t.sawAnyTicks || head.Tick < t.firstTick {
			t.firstTick, t.firstAt, t.sawAnyTicks = head.Tick, ev.at, true
		}
		if head.Tick >= t.lastTick {
			t.lastTick, t.lastAt = head.Tick, ev.at
		}
		t.mu.Unlock()
		b.lastTick = head.Tick

	case "you":
		var y youEvent
		if err := json.Unmarshal(ev.data, &y); err != nil {
			b.totals.fail(fmt.Errorf("you event: %w", err))
			return
		}
		b.onYou(ctx, y, ev.at)
	}
}

func (b *bot) onYou(ctx context.Context, y youEvent, at time.Time) {
	t := b.totals
	t.mu.Lock()
	if b.creature != 0 && y.Creature != b.creature {
		t.deaths++
	}
	// The server sends one result per input kind.
	results := map[string]string{}
	for _, o := range y.Outcomes {
		if o.Input == "join" || o.Input == "release" {
			continue
		}
		results[o.Input] = o.Result
	}
	for input, result := range results {
		t.outcomes[input+": "+result]++
	}
	_, resolved := results[b.pending]
	if resolved {
		t.latencies = append(t.latencies, at.Sub(b.decidedAt))
		t.tickLag[int(y.Tick-b.decidedTick)]++
	}
	if b.pending != "" && !resolved && at.Sub(b.decidedAt) > InputTimeout {
		t.timedOut++
		resolved = true
	}
	t.mu.Unlock()

	if resolved || y.Creature != b.creature {
		b.pending = ""
	}
	b.creature = y.Creature
	if b.creature != 0 && b.pending == "" {
		b.decide(ctx, y.Tick)
	}
}

// apply updates the bot's picture of its window from one event.
func (b *bot) apply(e tickEvent) {
	if e.Full || b.creatures == nil {
		b.creatures, b.plants = map[uint64]creature{}, map[uint64]plant{}
		b.structures = map[uint64]structure{}
	}
	b.width, b.height = e.Width, e.Height
	for _, id := range e.Removed {
		delete(b.creatures, id)
		delete(b.plants, id)
		delete(b.structures, id)
	}
	for _, c := range e.Creatures {
		b.creatures[c.ID] = c
	}
	for _, p := range e.Plants {
		b.plants[p.ID] = p
	}
	for _, s := range e.Structures {
		b.structures[s.ID] = s
	}
}

func (b *bot) decide(ctx context.Context, tick uint64) {
	mine, ok := b.creatures[b.creature]
	if !ok || mine.Energy == nil {
		return // the window predates the creature
	}
	me := &mine
	taken := make(map[position]bool, len(b.creatures))
	var predators []position
	for _, c := range b.creatures {
		at := position{c.X, c.Y}
		taken[at] = true
		if c.Kind == kindPredator && distance(at, position{me.X, me.Y}) <= wary {
			predators = append(predators, at)
		}
	}
	// What keeps a person out: water, and every structure but a door or a
	// bed. Their cells are free to walk into, but not to build on.
	filled := make(map[position]bool, len(b.structures))
	built := make(map[position]bool, len(b.structures))
	for _, s := range b.structures {
		built[position{s.X, s.Y}] = true
		filled[position{s.X, s.Y}] = s.Kind != structureDoor && s.Kind != structureBed
	}
	for dy := int32(-1); dy <= 1; dy++ {
		for dx := int32(-1); dx <= 1; dx++ {
			if p := (position{me.X + dx, me.Y + dy}); b.wet(p) {
				filled[p] = true
			}
		}
	}
	// Two structures that keep people out, beside a diagonal, close it (the
	// engine's corner rule).
	open := func(x, y int32) bool {
		return x == me.X || y == me.Y || !filled[position{me.X, y}] || !filled[position{x, me.Y}]
	}
	w := struct{ Width, Height int32 }{b.width, b.height}

	var input any
	kind := ""
	if *me.Energy < b.hungry && len(predators) == 0 {
		var prey uint64
		for _, c := range b.creatures {
			if c.Kind == kindHerbivore && abs(c.X-me.X) <= 1 && abs(c.Y-me.Y) <= 1 && open(c.X, c.Y) && (prey == 0 || c.ID < prey) {
				prey = c.ID
			}
		}
		var best *plant
		for _, p := range b.plants {
			if abs(p.X-me.X) <= 1 && abs(p.Y-me.Y) <= 1 && p.Energy != nil && *p.Energy > 0 && open(p.X, p.Y) &&
				(best == nil || *p.Energy > *best.Energy || *p.Energy == *best.Energy && p.ID < best.ID) {
				best = &p
			}
		}
		if prey != 0 {
			kind = "feed"
			input = map[string]any{"feed": map[string]any{"target": prey}}
		} else if best != nil {
			kind = "feed"
			input = map[string]any{"feed": map[string]any{"target": best.ID, "amount": min(b.bite, *best.Energy)}}
		}
	}
	if kind == "" {
		var free []position
		for dy := int32(-1); dy <= 1; dy++ {
			for dx := int32(-1); dx <= 1; dx++ {
				p := position{me.X + dx, me.Y + dy}
				if (dx != 0 || dy != 0) && p.X >= 0 && p.Y >= 0 && p.X < w.Width && p.Y < w.Height && !taken[p] && !filled[p] && open(p.X, p.Y) {
					free = append(free, p)
				}
			}
		}
		// What it can gather from with the lowest ID in reach: a tree or
		// outcrop it has room for, or anything built if boxed in.
		gathers := func(s structure) bool {
			switch s.Kind {
			case structureTree:
				return me.Wood < b.carry
			case structureOutcrop:
				return me.Stone < b.stoneCarry
			}
			return len(free) == 0
		}
		var source uint64
		for _, s := range b.structures {
			if distance(position{s.X, s.Y}, position{me.X, me.Y}) <= 1 && open(s.X, s.Y) && (source == 0 || s.ID < source) && gathers(s) {
				source = s.ID
			}
		}
		switch {
		case b.wallWood > 0 && source != 0 && len(predators) == 0:
			kind = "gather"
			input = map[string]any{"gather": map[string]any{"target": source}}
		case len(free) == 0:
			return // boxed in by creatures: try again next tick
		case me.Seeds > 0 && len(predators) == 0 && b.rng.IntN(plantOdds) == 0:
			grown := make(map[position]bool, len(b.plants))
			for _, p := range b.plants {
				grown[position{p.X, p.Y}] = true
			}
			ground := slices.DeleteFunc(slices.Clone(free), func(p position) bool { return built[p] || grown[p] })
			if len(ground) == 0 {
				break
			}
			kind = "plant"
			input = map[string]any{"plant": ground[b.rng.IntN(len(ground))]}
		case b.wallWood > 0 && me.Wood >= b.wallWood && len(predators) == 0 && b.rng.IntN(buildOdds) == 0:
			ground := slices.DeleteFunc(slices.Clone(free), func(p position) bool { return built[p] })
			if len(ground) == 0 {
				break
			}
			at := ground[b.rng.IntN(len(ground))]
			build := map[string]any{"x": at.X, "y": at.Y}
			if b.hearthStone > 0 && me.Wood >= b.hearthWood && me.Stone >= b.hearthStone && b.rng.IntN(2) == 0 {
				build["hearth"] = true
			} else if b.bedStone > 0 && me.Wood >= b.bedWood && me.Stone >= b.bedStone {
				build["bed"] = true
			} else if b.doorWood > 0 && me.Wood >= b.doorWood && b.rng.IntN(doorOdds) == 0 {
				build["door"] = true
			}
			kind = "build"
			input = map[string]any{"build": build}
		case len(predators) > 0:
			// Keep only the cells farthest from the nearest predator.
			safety := func(p position) int32 {
				nearest := int32(math.MaxInt32)
				for _, q := range predators {
					nearest = min(nearest, distance(p, q))
				}
				return nearest
			}
			best := int32(0)
			for _, p := range free {
				best = max(best, safety(p))
			}
			free = slices.DeleteFunc(free, func(p position) bool { return safety(p) < best })
		}
		if kind == "" {
			kind = "move"
			input = map[string]any{"move": free[b.rng.IntN(len(free))]}
		}
	}

	body, _ := json.Marshal(input)
	b.pending, b.decidedAt, b.decidedTick = kind, time.Now(), tick
	b.totals.mu.Lock()
	b.totals.inputs++
	b.totals.mu.Unlock()
	delay := b.delay()
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.cfg.URL+"/game/input", bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Authorization", "Bearer "+b.token)
		req.Header.Set("Content-Type", "application/json")
		res, err := b.client.Do(req)
		if err != nil {
			if ctx.Err() == nil {
				b.totals.fail(fmt.Errorf("input: %w", err))
			}
			return
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		// 409: the creature died before the input arrived. The bot learns
		// that from the next you event.
		if res.StatusCode != http.StatusAccepted && res.StatusCode != http.StatusConflict {
			b.totals.fail(fmt.Errorf("input: status %d", res.StatusCode))
		}
	}()
}

func abs(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// Summary formats the report as a few readable lines.
func (r Report) Summary() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "bots %d for %s: %.2f ticks/s seen, %d missed of %d seen\n", r.Bots, r.Duration, r.TickRate, r.MissedTicks, r.TicksSeen)
	fmt.Fprintf(&sb, "downstream: %.1f KB per bot per tick, %.2f MB/s in all\n", r.BytesPerTick/1e3, r.Downstream/1e6)
	fmt.Fprintf(&sb, "inputs %d: latency p50 %s p90 %s p99 %s max %s, %d timed out\n",
		r.Inputs, r.Latency.P50.Round(time.Millisecond), r.Latency.P90.Round(time.Millisecond),
		r.Latency.P99.Round(time.Millisecond), r.Latency.Max.Round(time.Millisecond), r.TimedOut)
	lags := slices.Sorted(maps.Keys(r.TickLag))
	var parts []string
	for _, l := range lags {
		parts = append(parts, fmt.Sprintf("%d:%d", l, r.TickLag[l]))
	}
	fmt.Fprintf(&sb, "ticks to outcome (1 = made the next tick): %s\n", strings.Join(parts, " "))
	keys := slices.Sorted(maps.Keys(r.Outcomes))
	parts = parts[:0]
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %d", k, r.Outcomes[k]))
	}
	fmt.Fprintf(&sb, "outcomes: %s; deaths %d\n", strings.Join(parts, ", "), r.Deaths)
	if r.Failures > 0 {
		fmt.Fprintf(&sb, "request failures %d, first: %s\n", r.Failures, strings.Join(r.Errors, "; "))
	}
	return sb.String()
}

func distance(a, b position) int32 { return max(abs(a.X-b.X), abs(a.Y-b.Y)) }

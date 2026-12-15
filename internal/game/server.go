// Package game is the G1 game server (see docs/game.md): players join over
// HTTP, each controls one herbivore in a live world, and every tick's state
// is pushed to them as server-sent events.
//
// One goroutine owns the world, as in internal/scheduler. HTTP handlers never
// touch it: they queue inputs on sessions, and each tick takes whatever is
// queued. The tick itself is the input deadline: an input that arrives
// before a tick runs goes into it, a later one into the next.
//
// Every tick is recorded in an input log next to periodic checkpoints, so a
// whole session replays offline to the same hash at every tick.
package game

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackthomas00/simworld/internal/checkpoint"
	"github.com/jackthomas00/simworld/internal/inputlog"
	"github.com/jackthomas00/simworld/internal/sim"
)

// LogFile is the input log's name inside Options.Dir.
const LogFile = "inputs.jsonl"

// CheckpointFile names the checkpoint of a tick inside Options.Dir.
func CheckpointFile(tick sim.Tick) string {
	return fmt.Sprintf("checkpoint-%08d.json", tick)
}

// Options configures a Server.
type Options struct {
	// Dir holds the input log and checkpoints. It is created if needed and
	// must not already hold an input log.
	Dir string
	// CheckpointEvery is the number of ticks between checkpoints. Zero
	// means 100. A checkpoint is always written when the server starts.
	CheckpointEvery int
	// SyncEvery is the number of ticks between log syncs, which bounds how
	// many ticks a crash can lose. Zero means every tick.
	SyncEvery int
	// IdleTicks ends a session that has had no open event stream and sent
	// no input for this many ticks, releasing its creature. Without it a
	// closed tab would hold a creature, and re-join after every death,
	// forever. Zero means 150 (30 seconds at 5 ticks a second).
	IdleTicks int
	// ViewRadius is how far from a player's creature their window reaches
	// (see view.go). Zero means DefaultViewRadius; negative sends the
	// whole world.
	ViewRadius int
	// FullUpdates sends each player their whole window every tick rather
	// than what changed in it. It exists to measure what changes save.
	FullUpdates bool
}

// Server runs one world for its players.
type Server struct {
	world *sim.World
	opts  Options
	rules playRules // never changes
	log   *inputlog.Writer

	closeOnce sync.Once
	closeErr  error

	mu         sync.Mutex
	sessions   map[string]*session // by token
	nextPlayer sim.PlayerID
	subs       map[*subscriber]struct{}
	view       *tickView // the latest tick, which new subscribers start from
	frameTick  sim.Tick  // the tick view shows
	stats      Stats

	// Updated by stream goroutines as they encode and send events.
	eventsSent  atomic.Uint64
	eventBytes  atomic.Uint64
	encodeNanos atomic.Uint64
}

type session struct {
	token    string
	player   sim.PlayerID
	creature sim.EntityID // zero while the player has no creature
	leaving  bool
	streams  int      // open event streams
	lastSeen sim.Tick // the latest tick at which the player was active

	// What the player asked for since the last tick. A newer input of the
	// same kind replaces an older one: a player gets one move, one feed and
	// one birth per tick, and the last one sent wins.
	move      *sim.Position
	feed      *feedRequest
	reproduce *sim.Position
	sentMove  *sim.Position // the move submitted to the tick being run

	outcomes []outcomeJSON // results of this player's inputs in the last tick
}

type subscriber struct {
	s  *session
	ch chan push
}

// push is what a subscriber is sent after a tick: the tick's view, shared
// by every subscriber, the creature whose window to cut from it, and the
// subscriber's own you event.
type push struct {
	view     *tickView
	creature sim.EntityID
	you      []byte
}

// New starts serving w. The world must be checkpointable (built with
// WithBehavior), since sessions are recorded as a checkpoint plus the log.
func New(w *sim.World, opts Options) (*Server, error) {
	if opts.CheckpointEvery <= 0 {
		opts.CheckpointEvery = 100
	}
	if opts.SyncEvery <= 0 {
		opts.SyncEvery = 1
	}
	if opts.IdleTicks <= 0 {
		opts.IdleTicks = 150
	}
	if opts.ViewRadius == 0 {
		opts.ViewRadius = DefaultViewRadius
	}
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("game: %w", err)
	}
	cp, err := w.Checkpoint()
	if err != nil {
		return nil, fmt.Errorf("game: %w", err)
	}
	log, err := inputlog.Create(filepath.Join(opts.Dir, LogFile), w.ID())
	if err != nil {
		return nil, fmt.Errorf("game: %w", err)
	}
	if err := checkpoint.Save(filepath.Join(opts.Dir, CheckpointFile(cp.State.Tick)), cp); err != nil {
		log.Close()
		return nil, fmt.Errorf("game: %w", err)
	}

	var behavior sim.BehaviorRules // a world without AI has none
	if cp.Behavior != nil {
		behavior = *cp.Behavior
	}
	s := &Server{
		world:    w,
		opts:     opts,
		rules:    newPlayRules(cp.Rules, behavior),
		log:      log,
		sessions: map[string]*session{},
		subs:     map[*subscriber]struct{}{},
	}
	state := w.State()
	s.frameTick = state.Tick
	s.view = newTickView(s.rules, w.Config(), state, state.Hash())
	return s, nil
}

// Run ticks every interval until ctx ends or a tick fails, then closes the
// log. A failed tick leaves the world unchanged, but the server stops: the
// same failure would repeat on every tick.
func (s *Server) Run(ctx context.Context, interval time.Duration) error {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return s.Close()
		case due := <-t.C:
			if err := s.Tick(); err != nil {
				s.Close()
				return err
			}
			if time.Since(due) > interval {
				s.mu.Lock()
				s.stats.LateTicks++
				s.mu.Unlock()
			}
		}
	}
}

// Close syncs and closes the input log. Calls after the first return the
// first call's result.
func (s *Server) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.log.Close() })
	return s.closeErr
}

// Tick runs one tick with every queued input. Only one goroutine may call it.
func (s *Server) Tick() error {
	s.mu.Lock()
	inputs := s.collectInputs()
	s.mu.Unlock()

	start := time.Now()
	rec, report, err := s.world.StepRecorded(inputs)
	if err != nil {
		return fmt.Errorf("game: tick %d: %w", s.world.Tick(), err)
	}
	stepped := time.Now()
	if err := s.log.Append(rec); err != nil {
		return fmt.Errorf("game: %w", err)
	}
	tick := rec.Tick + 1
	if int(tick)%s.opts.SyncEvery == 0 {
		if err := s.log.Sync(); err != nil {
			return fmt.Errorf("game: %w", err)
		}
	}
	if int(tick)%s.opts.CheckpointEvery == 0 {
		cp, err := s.world.Checkpoint()
		if err != nil {
			return fmt.Errorf("game: %w", err)
		}
		if err := checkpoint.Save(filepath.Join(s.opts.Dir, CheckpointFile(tick)), cp); err != nil {
			return fmt.Errorf("game: %w", err)
		}
	}

	persisted := time.Now()

	state := s.world.State()
	view := newTickView(s.rules, s.world.Config(), state, rec.Hash)
	built := time.Now()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyReport(report, state)
	s.view, s.frameTick = view, tick
	for sub := range s.subs {
		if !sub.send(push{view, sub.s.creature, youEvent(sub.s, tick)}) {
			s.stats.DroppedEvents++
		}
	}
	s.stats.Ticks++
	s.stats.Step.add(micros(stepped.Sub(start)))
	s.stats.Persist.add(micros(persisted.Sub(stepped)))
	s.stats.Build.add(micros(built.Sub(persisted)))
	s.stats.Push.add(micros(time.Since(built)))
	return nil
}

// collectInputs turns every session's queue into this tick's inputs and
// clears the queues. A player without a creature joins, and keeps joining
// every tick until a herbivore is free, including after their creature
// dies. Idle sessions leave. The caller holds s.mu.
func (s *Server) collectInputs() sim.TickInputs {
	var in sim.TickInputs
	for _, ses := range s.sessions {
		if ses.streams == 0 && int(s.frameTick-ses.lastSeen) >= s.opts.IdleTicks {
			ses.leaving = true
		}
		switch {
		case ses.leaving:
			if ses.creature != 0 {
				in.Releases = append(in.Releases, sim.Release{Player: ses.player})
			}
		case ses.creature == 0:
			in.Joins = append(in.Joins, sim.Join{Player: ses.player})
		default:
			if ses.move != nil {
				in.Move = append(in.Move, sim.PlayerMove{Player: ses.player, Intent: sim.MoveIntent{ActorID: ses.creature, To: *ses.move}})
			}
			if ses.feed != nil {
				in.Feed = append(in.Feed, sim.PlayerFeed{Player: ses.player, Intent: sim.FeedIntent{ActorID: ses.creature, TargetID: ses.feed.Target, Amount: ses.feed.Amount}})
			}
			if ses.reproduce != nil {
				in.Reproduce = append(in.Reproduce, sim.PlayerReproduce{Player: ses.player, Intent: sim.ReproductionIntent{ParentID: ses.creature, To: *ses.reproduce}})
			}
		}
		ses.sentMove = nil
		if ses.creature != 0 && !ses.leaving {
			ses.sentMove = ses.move
		}
		ses.move, ses.feed, ses.reproduce = nil, nil, nil
	}
	return in
}

// applyReport updates sessions from a committed tick: assigned and released
// creatures, deaths, departures, and each player's outcomes. The caller
// holds s.mu.
func (s *Server) applyReport(report sim.TickReport, state sim.WorldState) {
	byPlayer := make(map[sim.PlayerID]*session, len(s.sessions))
	for _, ses := range s.sessions {
		ses.outcomes = nil
		byPlayer[ses.player] = ses
	}
	note := func(player sim.PlayerID, kind string, r sim.InputResult) {
		if ses := byPlayer[player]; ses != nil {
			ses.outcomes = append(ses.outcomes, outcomeJSON{Input: kind, Result: r.String(), Accepted: r == sim.InputAccepted})
		}
	}
	for _, o := range report.Joins {
		if ses := byPlayer[o.Input.Player]; ses != nil && o.Accepted() {
			ses.creature = o.Creature
		}
		// A failed join repeats every tick until a herbivore is free; it is
		// not worth reporting each time.
		if o.Result != sim.InputRejectedNoCreatureAvailable {
			note(o.Input.Player, "join", o.Result)
		}
	}
	for _, o := range report.Releases {
		if ses := byPlayer[o.Input.Player]; ses != nil && o.Accepted() {
			ses.creature = 0
		}
		note(o.Input.Player, "release", o.Result)
	}
	for _, o := range report.Move {
		note(o.Input.Player, "move", o.Result)
		if ses := byPlayer[o.Input.Player]; ses != nil && o.Accepted() && ses.sentMove != nil {
			// The report covers only the input checks. A move that passed
			// them can still lose in the movement phase: the cell was taken,
			// or a lower ID moved into it first. The creature not being
			// where it asked to go is how the game layer finds out.
			if c, ok := state.Creatures[o.Input.Intent.ActorID]; ok && c.IsAlive() && c.Position != *ses.sentMove {
				ses.outcomes = append(ses.outcomes, outcomeJSON{Input: "move", Result: moveBlocked})
			}
		}
	}
	for _, o := range report.Feed {
		note(o.Input.Player, "feed", o.Result)
	}
	for _, o := range report.Reproduce {
		note(o.Input.Player, "reproduce", o.Result)
	}

	for token, ses := range s.sessions {
		if ses.creature != 0 {
			if c, ok := state.Creatures[ses.creature]; !ok || !c.IsAlive() || c.Controller != ses.player {
				ses.creature = 0 // died; the player joins again next tick
			}
		}
		if ses.leaving && ses.creature == 0 {
			delete(s.sessions, token)
			for sub := range s.subs {
				if sub.s == ses {
					close(sub.ch)
					delete(s.subs, sub)
				}
			}
		}
	}
}

// send delivers an event without ever blocking the tick: a subscriber that
// has not read the previous event loses it and gets this one instead. It
// reports whether nothing was lost.
func (sub *subscriber) send(b push) bool {
	select {
	case sub.ch <- b:
		return true
	default:
	}
	select {
	case <-sub.ch:
	default:
	}
	sub.ch <- b
	return false
}

// moveBlocked is the outcome of a move that passed the input checks but did
// not happen.
const moveBlocked = "blocked"

var errNoSession = errors.New("unknown or expired session")

// join creates a session. Its player joins the world at the next tick.
func (s *Server) join() (*session, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextPlayer++
	ses := &session{token: hex.EncodeToString(b), player: s.nextPlayer, lastSeen: s.frameTick}
	s.sessions[ses.token] = ses
	return ses, nil
}

func (s *Server) session(token string) (*session, bool) {
	ses, ok := s.sessions[token]
	return ses, ok && !ses.leaving
}

// worldJSON encodes the whole world, for GET /game/state.
func worldJSON(config sim.WorldConfig, state sim.WorldState, hash sim.StateHash) ([]byte, error) {
	t := tickJSON{
		Tick:      state.Tick,
		Hash:      hash.String(),
		Width:     config.Width,
		Height:    config.Height,
		Creatures: make([]creatureJSON, 0, len(state.CreatureIDs)),
		Plants:    make([]plantJSON, 0, len(state.PlantIDs)),
	}
	for _, id := range state.CreatureIDs {
		c := state.Creatures[id]
		t.Creatures = append(t.Creatures, creatureJSON{ID: id, Kind: c.Kind, X: c.Position.X, Y: c.Position.Y, Energy: c.Energy, Controller: c.Controller})
	}
	for _, id := range state.PlantIDs {
		p := state.Plants[id]
		t.Plants = append(t.Plants, plantJSON{ID: id, X: p.Position.X, Y: p.Position.Y, Energy: p.Energy})
	}
	data, err := json.Marshal(t)
	if err != nil {
		return nil, fmt.Errorf("game: encode tick: %w", err)
	}
	return data, nil
}

// youEvent encodes the per-player part of a tick's push.
func youEvent(ses *session, tick sim.Tick) []byte {
	data, _ := json.Marshal(youJSON{Tick: tick, Player: ses.player, Creature: ses.creature, Outcomes: ses.outcomes})
	return sseEvent("you", data)
}

func sseEvent(name string, data []byte) []byte {
	b := make([]byte, 0, len(name)+len(data)+16)
	b = append(b, "event: "...)
	b = append(b, name...)
	b = append(b, "\ndata: "...)
	b = append(b, data...)
	return append(b, "\n\n"...)
}

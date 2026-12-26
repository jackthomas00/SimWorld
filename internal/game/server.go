// Package game is the G1 game server (see docs/game-history.md): players join over
// HTTP, each controls one person in a live world, and every tick's state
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
	// RespawnTicks is how long a player who died waits for a new person,
	// which is when the client says what killed them. Zero means
	// DefaultRespawnTicks; negative means the next tick.
	RespawnTicks int
	// ViewRadius is how far from a player's creature their window reaches
	// (see view.go). Zero means DefaultViewRadius; negative sends the
	// whole world.
	ViewRadius int
	// FullUpdates sends each player their whole window every tick rather
	// than what changed in it. It exists to measure what changes save.
	FullUpdates bool
	// Villagers is how many people the server plays itself (see villagers.go).
	// in each village, so there are none in a world without one, and no more than
	// a village has beds.
	Villagers int
}

// DefaultRespawnTicks is 2 seconds at 5 ticks a second.
const DefaultRespawnTicks = 10

// Server runs one world for its players.
type Server struct {
	world    *sim.World
	opts     Options
	rules    playRules   // never changes
	terrain  terrainJSON // never changes
	villages villages    // never changes
	log      *inputlog.Writer

	closeOnce sync.Once
	closeErr  error

	mu         sync.Mutex
	sessions   map[string]*session // by token
	nextPlayer sim.PlayerID
	villagers  []*villager
	crews      []*crew // one for each village, or none
	subs       map[*subscriber]struct{}
	view       *tickView      // the latest tick, which new subscribers start from
	frameTick  sim.Tick       // the tick view shows
	state      sim.WorldState // the same tick, for turning held keys into moves; read-only
	homes      homes          // the rooms of state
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
	// one gather, build, plant or store per tick, and the last one sent wins.
	move   *sim.Position
	feed   *feedRequest
	gather *gatherRequest
	build  *buildRequest
	plant  *sim.Position
	store  *storeRequest
	craft  bool
	// swapped is whether the store was asked for a swap at the village's price,
	// which is no deed to remember.
	swapped bool
	hold    holding

	bed     sim.EntityID // the bed this player built last, zero without one
	grazing sim.EntityID // the plant eaten last, which the eat key sticks to
	born    sim.Tick     // when the person appeared
	rejoin  sim.Tick     // after a death, the first tick to join again in

	// What happened to this player in the last tick.
	outcomes []outcomeJSON
	refused  []outcomeJSON // inputs that never reached the engine, for the next outcomes
	bites    []biteJSON
	died     string
	lived    sim.Tick // with died, how long the person lasted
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
	if opts.RespawnTicks == 0 {
		opts.RespawnTicks = DefaultRespawnTicks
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
	terrain, err := newTerrain(cp.Config, cp.Rules.Environment.Fertility)
	if err != nil {
		return nil, fmt.Errorf("game: %w", err)
	}
	villages, err := villagesOf(cp.Config, cp.Rules.Environment.Fertility, cp.State)
	if err != nil {
		return nil, fmt.Errorf("game: %w", err)
	}
	for _, v := range villages {
		terrain.Villages = append(terrain.Villages, namedZone{v.name, v.zone, v.roofed(), v.store})
	}
	log, err := inputlog.Create(filepath.Join(opts.Dir, LogFile), w.ID())
	if err != nil {
		return nil, fmt.Errorf("game: %w", err)
	}
	if err := checkpoint.Save(filepath.Join(opts.Dir, CheckpointFile(cp.State.Tick)), cp); err != nil {
		log.Close()
		return nil, fmt.Errorf("game: %w", err)
	}

	var behavior sim.BehaviorRules
	if cp.Behavior != nil {
		behavior = *cp.Behavior
	}

	s := &Server{
		world:    w,
		opts:     opts,
		rules:    newPlayRules(cp.Rules, behavior),
		terrain:  terrain,
		villages: villages,
		log:      log,
		sessions: map[string]*session{},
		subs:     map[*subscriber]struct{}{},
	}
	state := w.State()
	s.frameTick, s.state = state.Tick, state
	s.view = newTickView(s.rules, w.Config(), state, state.Hash())
	s.homes.update(w.Config(), state)
	s.crews = newCrews(opts.Villagers, villages, s.homes.rooms, w.Config().Seed)
	for _, cr := range s.crews {
		s.villagers = append(s.villagers, cr.all...)
	}
	s.planCrews(s.ground())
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
	s.view, s.frameTick, s.state = view, tick, state
	s.homes.update(s.world.Config(), state)
	s.notice(report)
	view.describe(state, s.villagers) // before any stream gets the view
	for sub := range s.subs {
		if !sub.send(push{view, sub.s.creature, s.youEvent(sub.s)}) {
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

// ground is the latest tick, for deciding on inputs. The caller holds s.mu.
func (s *Server) ground() ground {
	return ground{view: s.view, state: s.state, rules: s.rules, villages: s.villages}
}

// collectInputs turns every session's queue into this tick's inputs and
// clears the queues. A player without a person joins, and keeps joining every
// tick until there is a free cell. One who died first waits RespawnTicks.
// Idle sessions leave. The caller holds s.mu.
func (s *Server) collectInputs() sim.TickInputs {
	var in sim.TickInputs
	g := s.ground()
	s.planCrews(g)
	given := map[sim.Position]bool{} // cells joins of this tick already name
	for _, ses := range s.sessions {
		if ses.streams == 0 {
			ses.hold.letGo()
		}
		g.act(ses)
		if ses.streams == 0 && int(s.frameTick-ses.lastSeen) >= s.opts.IdleTicks {
			ses.leaving = true
		}
		switch {
		case ses.leaving:
			if ses.creature != 0 {
				in.Releases = append(in.Releases, sim.Release{Player: ses.player})
			}
		case ses.creature == 0 && s.frameTick < ses.rejoin:
			// Just died: still reading why.
		case ses.creature == 0:
			in.Joins = append(in.Joins, sim.Join{Player: ses.player, At: s.spawnCell(g, ses, given)})
		default:
			s.answer(g, ses)
			s.addIntents(&in, g, ses)
		}
		ses.forget()
	}
	for _, v := range s.villagers {
		switch {
		case v.gone():
		case v.ses.creature == 0:
			in.Joins = append(in.Joins, sim.Join{Player: v.ses.player, At: g.freeCell(v.house, given)})
		default:
			v.decide(g)
			s.addIntents(&in, g, v.ses)
		}
		v.ses.forget()
	}
	return in
}

// addIntents adds what a session with a person asked for. The caller holds s.mu.
func (s *Server) addIntents(in *sim.TickInputs, g ground, ses *session) {
	if ses.move != nil {
		in.Move = append(in.Move, sim.PlayerMove{Player: ses.player, Intent: sim.MoveIntent{ActorID: ses.creature, To: *ses.move}})
	}
	if ses.feed != nil && !(ses.move != nil && g.plant(ses.feed.Target)) {
		in.Feed = append(in.Feed, sim.PlayerFeed{Player: ses.player, Intent: sim.FeedIntent{ActorID: ses.creature, TargetID: ses.feed.Target, Amount: ses.feed.Amount}})
	}
	s.keepVillage(ses)
	if ses.gather != nil {
		in.Gather = append(in.Gather, sim.PlayerGather{Player: ses.player, Intent: sim.GatherIntent{ActorID: ses.creature, TargetID: ses.gather.Target}})
	}
	if ses.build != nil {
		in.Build = append(in.Build, sim.PlayerBuild{Player: ses.player, Intent: ses.build.intent(ses.creature)})
	}
	if ses.plant != nil {
		in.Plant = append(in.Plant, sim.PlayerPlant{Player: ses.player, Intent: sim.PlantIntent{ActorID: ses.creature, To: *ses.plant}})
	}
	if ses.craft {
		in.Make = append(in.Make, sim.PlayerMake{Player: ses.player, Intent: sim.MakeIntent{ActorID: ses.creature}})
	}
	if u := ses.store; u != nil {
		in.Store = append(in.Store, sim.PlayerStore{Player: ses.player, Intent: sim.StoreIntent{ActorID: ses.creature, StoreID: u.Target, Food: u.Food, Wood: u.Wood, Stone: u.Stone}})
	}
}

// forget clears what was asked for, once a tick has taken it.
func (ses *session) forget() {
	ses.move, ses.feed, ses.gather, ses.build, ses.plant, ses.store, ses.craft = nil, nil, nil, nil, nil, nil, false
}

// everyone returns the sessions of players and villagers. The caller holds s.mu.
func (s *Server) everyone() []*session {
	all := make([]*session, 0, len(s.sessions)+len(s.villagers))
	for _, ses := range s.sessions {
		all = append(all, ses)
	}
	for _, v := range s.villagers {
		all = append(all, v.ses)
	}
	return all
}

// keepVillage drops work that would change the village, before the engine sees
// it. The caller holds s.mu.
func (s *Server) keepVillage(ses *session) {
	refuse := func(input, why string, target sim.EntityID) {
		ses.refused = append(ses.refused, outcomeJSON{Input: input, Result: why, Target: target})
	}
	if ses.gather != nil {
		st, ok := s.state.Structures[ses.gather.Target]
		if ok && !natural(st.Kind) && s.villages.owns(st.Position) {
			refuse("gather", refusedVillageGather, st.ID)
			ses.gather = nil
		}
	}
	if ses.build != nil && s.villages.covers(sim.Position{X: ses.build.X, Y: ses.build.Y}) {
		refuse("build", refusedVillageBuild, 0)
		ses.build = nil
	}
}

// applyReport updates sessions from a committed tick: new and removed people,
// deaths, departures, and each player's outcomes. The caller
// holds s.mu.
func (s *Server) applyReport(report sim.TickReport, state sim.WorldState) {
	everyone := s.everyone()
	byPlayer := make(map[sim.PlayerID]*session, len(everyone))
	for _, ses := range everyone {
		ses.outcomes, ses.refused, ses.bites, ses.died, ses.lived = ses.refused, nil, nil, "", 0
		byPlayer[ses.player] = ses
	}
	note := func(player sim.PlayerID, kind, result string, happened bool) {
		if ses := byPlayer[player]; ses != nil {
			ses.outcomes = append(ses.outcomes, outcomeJSON{Input: kind, Result: result, Accepted: happened})
		}
	}
	for _, o := range report.Joins {
		if ses := byPlayer[o.Input.Player]; ses != nil && o.Accepted() {
			ses.creature, ses.born = o.Creature, state.Tick
		}
		// A failed join repeats every tick until a cell is free; it is
		// not worth reporting each time.
		if o.Result != sim.InputRejectedNoFreeCell {
			note(o.Input.Player, "join", o.Result.String(), o.Accepted())
		}
	}
	for _, o := range report.Releases {
		if ses := byPlayer[o.Input.Player]; ses != nil && o.Accepted() {
			ses.creature = 0
		}
		note(o.Input.Player, "release", o.Result.String(), o.Accepted())
	}
	for _, o := range report.Move {
		note(o.Input.Player, "move", o.Reason(), o.Succeeded())
	}
	for _, o := range report.Feed {
		note(o.Input.Player, "feed", o.Reason(), o.Succeeded())
		if ses := byPlayer[o.Input.Player]; ses != nil {
			last := &ses.outcomes[len(ses.outcomes)-1]
			last.Target, last.Gained = o.Input.Intent.TargetID, o.Gained
		}
	}
	for _, o := range report.Gather {
		note(o.Input.Player, "gather", o.Reason(), o.Succeeded())
		if ses := byPlayer[o.Input.Player]; ses != nil {
			last := &ses.outcomes[len(ses.outcomes)-1]
			last.Target, last.Gained = o.Input.Intent.TargetID, o.Gained
			st, ok := s.state.Structures[last.Target]
			last.Stone, last.Food = o.Gained > 0 && ok && st.Wood == 0, !ok
		}
	}
	for _, o := range report.Build {
		note(o.Input.Player, "build", o.Reason(), o.Succeeded())
		if ses := byPlayer[o.Input.Player]; ses != nil && o.Succeeded() && o.Input.Intent.Kind == sim.StructureBed {
			ses.bed = bedAt(state, o.Input.Intent.To)
		}
	}
	for _, o := range report.Plant {
		note(o.Input.Player, "plant", o.Reason(), o.Succeeded())
	}
	for _, o := range report.Make {
		note(o.Input.Player, "make", o.Reason(), o.Succeeded())
	}
	for _, o := range report.Store {
		note(o.Input.Player, "store", o.Reason(), o.Succeeded())
	}
	for _, b := range report.Bites {
		if ses := byPlayer[b.Player]; ses != nil {
			ses.bites = append(ses.bites, biteJSON{By: b.Predator, Killed: b.Killed})
		}
	}

	for _, ses := range everyone {
		if ses.creature != 0 {
			if c, ok := state.Creatures[ses.creature]; !ok || !c.IsAlive() || c.Controller != ses.player {
				ses.creature, ses.hold.pressed = 0, nil
				ses.died, ses.lived = "hunger", state.Tick-ses.born
				if n := len(ses.bites); n > 0 && ses.bites[n-1].Killed {
					ses.died = "predator"
				}
				if s.opts.RespawnTicks > 0 {
					ses.rejoin = state.Tick + sim.Tick(s.opts.RespawnTicks)
				}
			}
		}
		if ses.leaving && ses.creature == 0 {
			delete(s.sessions, ses.token)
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
		Tick:       state.Tick,
		Hash:       hash.String(),
		Width:      config.Width,
		Height:     config.Height,
		Creatures:  make([]creatureJSON, 0, len(state.CreatureIDs)),
		Plants:     make([]plantJSON, 0, len(state.PlantIDs)),
		Structures: make([]structureJSON, 0, len(state.StructureIDs)),
	}
	for _, id := range state.CreatureIDs {
		c := state.Creatures[id]
		t.Creatures = append(t.Creatures, creatureJSON{ID: id, Kind: c.Kind, X: c.Position.X, Y: c.Position.Y, Energy: c.Energy, Health: c.Health, Controller: c.Controller})
	}
	for _, id := range state.PlantIDs {
		p := state.Plants[id]
		t.Plants = append(t.Plants, plantJSON{ID: id, X: p.Position.X, Y: p.Position.Y, Energy: p.Energy})
	}
	for _, id := range state.StructureIDs {
		st := state.Structures[id]
		t.Structures = append(t.Structures, structureJSON{ID: id, Kind: st.Kind, X: st.Position.X, Y: st.Position.Y, Wood: st.Wood, Stone: st.Stone, Food: st.Food})
	}
	data, err := json.Marshal(t)
	if err != nil {
		return nil, fmt.Errorf("game: encode tick: %w", err)
	}
	return data, nil
}

// youEvent encodes the per-player part of the latest tick's push. The caller
// holds s.mu.
func (s *Server) youEvent(ses *session) []byte {
	data, _ := json.Marshal(youJSON{Tick: s.frameTick, Player: ses.player, Creature: ses.creature, Outcomes: ses.outcomes, Bites: ses.bites, Died: ses.died, Lived: ses.lived, Bed: s.bedOf(ses), Villages: s.stockFor(ses), Minds: s.minds(ses), Shut: s.shutTo(ses)})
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

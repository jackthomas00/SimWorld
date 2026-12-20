package sim

// MaxRoom is the most cells an enclosed space may have to count as a room. The
// bound keeps looking for one cheap, and the open world from being one.
const MaxRoom = 100

// Rooms finds the rooms of one state: spaces that no animal can walk into or
// out of, because structures, water and the edge of the world close them off.
// A bed does not close anything here, although it keeps animals out: standing
// on open ground with a bed beside you is not being in a room.
//
// Rooms are derived and not state. The tick uses them only to keep immigrants
// from appearing in one. What else a room is for is up to callers.
type Rooms struct {
	config WorldConfig
	closed structureCells
}

// NewRooms reads the structures of state, which may change afterwards.
func NewRooms(config WorldConfig, state WorldState) *Rooms {
	return newRooms(config, newStructureCells(config, &state))
}

func newRooms(config WorldConfig, cells structureCells) *Rooms {
	closed := structureCells{water: cells.water, kinds: make(map[Position]StructureKind, len(cells.kinds))}
	for p, kind := range cells.kinds {
		if kind != StructureBed {
			closed.kinds[p] = kind
		}
	}
	return &Rooms{config: config, closed: closed}
}

// At returns the cells of the room p is in, p first and then nearer ones before
// farther ones. It is nil when p is in no room: when a wall, door or anything
// else fills it, or when more than MaxRoom cells can be reached from it.
func (r *Rooms) At(p Position) []Position {
	const animal = KindHerbivore // every animal is blocked alike
	if !p.InBounds(r.config.Width, r.config.Height) || r.closed.blocks(animal, p) {
		return nil
	}
	room := []Position{p}
	seen := map[Position]bool{p: true}
	for i := 0; i < len(room); i++ {
		for _, o := range neighborOffsets {
			q := Position{X: room[i].X + o[0], Y: room[i].Y + o[1]}
			if seen[q] || !q.InBounds(r.config.Width, r.config.Height) || r.closed.blocks(animal, q) || r.closed.cornerBlocked(animal, room[i], q) {
				continue
			}
			if len(room) == MaxRoom {
				return nil
			}
			seen[q] = true
			room = append(room, q)
		}
	}
	return room
}

// lookup returns a function that reports whether a cell is in a room. It
// remembers the answers, and is only good while the structures stay as they are.
func (r *Rooms) lookup() func(Position) bool {
	known := map[Position]bool{}
	return func(p Position) bool {
		in, ok := known[p]
		if !ok {
			room := r.At(p)
			in = room != nil
			known[p] = in
			for _, q := range room {
				known[q] = true
			}
		}
		return in
	}
}

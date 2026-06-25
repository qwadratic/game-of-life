package ca

import (
	"context"
	"sync"
)

// Sender delivers a Border to its destination tile, wherever that tile lives
// (same goroutine pool or a remote node). It must be safe for concurrent use.
type Sender interface {
	Send(b Border)
}

// Worker drives one tile through the conservative-asynchronous loop. It owns
// its tile's interior cells and advances generation-by-generation, blocking
// only until every existing neighbour has delivered its halo for the current
// generation.
type Worker struct {
	Coord  TileCoord
	T, R   int
	rule   Rule
	sender Sender

	// neighbours that exist, keyed by the local direction toward them.
	dests map[Offset]TileCoord
	// the ring sides on which halos are expected (== existing neighbour dirs).
	expect []Offset

	inbox  chan Border
	maxGen uint64

	mu       sync.Mutex
	interior []Cell // current generation's cells
	gen      uint64

	doneOnce sync.Once
	done     chan struct{}
}

// NewWorker builds a worker for the given tile. interior must have length T*T
// (row-major); it is the generation-0 state.
func NewWorker(coord TileCoord, t, r int, rule Rule, topo Topology, sender Sender, interior []Cell, maxGen uint64) *Worker {
	w := &Worker{
		Coord: coord, T: t, R: r, rule: rule, sender: sender,
		dests:    map[Offset]TileCoord{},
		inbox:    make(chan Border, 256),
		maxGen:   maxGen,
		interior: interior,
		done:     make(chan struct{}),
	}
	for _, d := range tileDirs(r) {
		if dst, ok := topo.Neighbor(coord, d); ok {
			w.dests[d] = dst
			w.expect = append(w.expect, d)
		}
	}
	return w
}

// tileDirs returns the set of tile-adjacency directions a tile must exchange
// halos with. For halo radius r within a single ring of tiles this is always
// the 8 Moore directions (a tile's cells can only reach immediately-adjacent
// tiles as long as r <= tile size, which the engine requires).
func tileDirs(r int) []Offset { return MooreOffsets() }

// Deliver hands a halo to the worker's inbox. Used by the local transport and
// the network receiver.
func (w *Worker) Deliver(b Border) { w.inbox <- b }

// Done is closed once the worker has reached maxGen.
func (w *Worker) Done() <-chan struct{} { return w.done }

// Snapshot returns a copy of the tile's current interior and its generation.
func (w *Worker) Snapshot() (gen uint64, cells []Cell) {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]Cell, len(w.interior))
	copy(out, w.interior)
	return w.gen, out
}

// Run executes the worker until it reaches maxGen, then drains its inbox
// (absorbing late halos from neighbours that are finishing) until ctx is
// cancelled.
func (w *Worker) Run(ctx context.Context) {
	q := w.rule.Quiescent()
	// halos[gen][side] = strip
	halos := map[uint64]map[Offset][]Cell{}

	store := func(b Border) {
		m := halos[b.Gen]
		if m == nil {
			m = map[Offset][]Cell{}
			halos[b.Gen] = m
		}
		m[b.Side] = b.Cells
	}
	complete := func(g uint64) bool {
		m := halos[g]
		if len(m) < len(w.expect) {
			return false
		}
		for _, s := range w.expect {
			if _, ok := m[s]; !ok {
				return false
			}
		}
		return true
	}

	w.sendBorders(0)

	for w.gen < w.maxGen {
		for !complete(w.gen) {
			select {
			case <-ctx.Done():
				return
			case b := <-w.inbox:
				store(b)
			}
		}
		padded := buildPadded(w.interior, w.T, w.R, q, halos[w.gen])
		next := stepInterior(padded, w.T, w.R, w.rule)

		w.mu.Lock()
		w.interior = next
		w.gen++
		w.mu.Unlock()

		delete(halos, w.gen-1)
		w.sendBorders(w.gen)
	}

	w.doneOnce.Do(func() { close(w.done) })

	// keep absorbing late halos so finishing neighbours never block on send.
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.inbox:
		}
	}
}

// sendBorders pushes this tile's generation-g border to every existing
// neighbour. The Side carried is the ring side on the *receiver* where the
// strip lands, which is the direction opposite to the one we send along.
func (w *Worker) sendBorders(g uint64) {
	for d, dst := range w.dests {
		strip := extractStrip(w.interior, w.T, w.R, d)
		w.sender.Send(Border{
			Src:   w.Coord,
			Dst:   dst,
			Side:  d.neg(),
			Gen:   g,
			Cells: strip,
		})
	}
}

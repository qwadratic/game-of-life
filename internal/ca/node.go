package ca

import (
	"context"
	"sort"
	"sync"
)

// RemoteTransport delivers a halo to a tile owned by another node. The engine
// ships an in-process implementation (for single-process clusters and tests)
// and an HTTP implementation (for genuine multi-machine runs); both satisfy
// this interface, so the simulation core is transport-agnostic.
type RemoteTransport interface {
	SendRemote(node int, b Border)
}

// Config is the shared world description. Every node in a cluster is
// constructed from an identical Config (only the node ID differs).
type Config struct {
	Topo      Topology
	Rule      Rule
	TileSize  int // cells per tile edge (T); must be >= halo radius
	MaxGen    uint64
	Placement Placement
}

// Node owns the subset of tiles assigned to it by the placement, runs their
// workers, and routes halos either locally or out to peers via a
// RemoteTransport. It implements Sender for its workers.
type Node struct {
	ID     int
	cfg    Config
	r      int // halo radius
	remote RemoteTransport

	mu      sync.RWMutex
	workers map[TileCoord]*Worker
}

// NewNode constructs a node and instantiates a worker for every tile the
// placement assigns to this node, seeded from initial. initial maps global
// cell coordinates to their generation-0 state; absent cells are quiescent.
func NewNode(id int, cfg Config, remote RemoteTransport, initial map[[2]int]Cell) *Node {
	n := &Node{
		ID:      id,
		cfg:     cfg,
		r:       Radius(cfg.Rule),
		remote:  remote,
		workers: map[TileCoord]*Worker{},
	}
	tx, ty := cfg.Topo.Dims()
	t := cfg.TileSize
	q := cfg.Rule.Quiescent()
	for gx := 0; gx < tx; gx++ {
		for gy := 0; gy < ty; gy++ {
			tc := TileCoord{gx, gy}
			if cfg.Placement.NodeFor(tc) != id {
				continue
			}
			interior := make([]Cell, t*t)
			if q != 0 {
				for i := range interior {
					interior[i] = q
				}
			}
			for ly := 0; ly < t; ly++ {
				for lx := 0; lx < t; lx++ {
					if v, ok := initial[[2]int{gx*t + lx, gy*t + ly}]; ok {
						interior[ly*t+lx] = v
					}
				}
			}
			n.workers[tc] = NewWorker(tc, t, n.r, cfg.Rule, cfg.Topo, n, interior, cfg.MaxGen)
		}
	}
	return n
}

// Send routes a halo: in-process if the destination tile is local, otherwise
// to the owning peer via the remote transport.
func (n *Node) Send(b Border) {
	target := n.cfg.Placement.NodeFor(b.Dst)
	if target == n.ID {
		n.DeliverLocal(b)
		return
	}
	n.remote.SendRemote(target, b)
}

// DeliverLocal hands a halo to the local worker that owns the destination
// tile. It is exported so transports can inject inbound network halos.
func (n *Node) DeliverLocal(b Border) {
	n.mu.RLock()
	w := n.workers[b.Dst]
	n.mu.RUnlock()
	if w != nil {
		w.Deliver(b)
	}
}

// Run starts every worker and blocks until all of them reach MaxGen (or ctx is
// cancelled). Workers keep draining their inboxes after finishing, so the
// caller should cancel ctx once the whole cluster is done.
func (n *Node) Run(ctx context.Context) {
	for _, w := range n.workers {
		go w.Run(ctx)
	}
	// Wait until all local workers have hit MaxGen. The worker goroutines then
	// keep draining their inboxes until ctx is cancelled, so finishing
	// neighbours never block on a send.
	for _, w := range n.workers {
		select {
		case <-ctx.Done():
			return
		case <-w.Done():
		}
	}
}

// LocalDone is closed-equivalent: it blocks until every local worker reaches
// MaxGen.
func (n *Node) LocalDone(ctx context.Context) {
	for _, w := range n.workers {
		select {
		case <-ctx.Done():
			return
		case <-w.Done():
		}
	}
}

// Snapshot returns the generation and interior of every tile this node owns.
func (n *Node) Snapshot() map[TileCoord]TileSnapshot {
	out := map[TileCoord]TileSnapshot{}
	n.mu.RLock()
	defer n.mu.RUnlock()
	for tc, w := range n.workers {
		g, cells := w.Snapshot()
		out[tc] = TileSnapshot{Gen: g, Cells: cells}
	}
	return out
}

// TileSnapshot is a tile's state at a point in time.
type TileSnapshot struct {
	Gen   uint64
	Cells []Cell
}

// OwnedTiles lists the tiles this node owns, in deterministic order.
func (n *Node) OwnedTiles() []TileCoord {
	n.mu.RLock()
	defer n.mu.RUnlock()
	out := make([]TileCoord, 0, len(n.workers))
	for tc := range n.workers {
		out = append(out, tc)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Y != out[j].Y {
			return out[i].Y < out[j].Y
		}
		return out[i].X < out[j].X
	})
	return out
}

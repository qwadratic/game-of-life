package ca

// Placement maps a tile to the node that owns it. It must be a pure,
// deterministic function shared by every node so that any node can route a
// halo to any tile without coordination.
type Placement interface {
	NodeFor(t TileCoord) int
	NumNodes() int
}

// ModPlacement spreads tiles across N nodes by a simple linear hash. This
// distributes load evenly; locality-aware placement (giving each node a
// contiguous band, to keep most halos in-process) is a drop-in alternative.
type ModPlacement struct {
	TX, N int
}

func (p ModPlacement) NodeFor(t TileCoord) int {
	return mod(t.X+t.Y*p.TX, p.N)
}

func (p ModPlacement) NumNodes() int { return p.N }

// BandPlacement assigns each node a contiguous vertical band of tile columns,
// maximising in-process halo exchange.
type BandPlacement struct {
	TX, N int
}

func (p BandPlacement) NodeFor(t TileCoord) int {
	w := (p.TX + p.N - 1) / p.N
	if w == 0 {
		w = 1
	}
	return min(t.X/w, p.N-1)
}

func (p BandPlacement) NumNodes() int { return p.N }

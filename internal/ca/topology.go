package ca

// Topology defines the surface: the grid of tiles and how tiles are adjacent.
// All wrapping/boundary behaviour lives here, so the stencil step itself is
// surface-agnostic (it just reads its halo ring, which the engine fills with
// neighbour data or with Quiescent cells at a hard boundary).
type Topology interface {
	// Dims returns the world size measured in tiles.
	Dims() (tx, ty int)
	// Neighbor returns the tile adjacent to t in direction d, and whether it
	// exists (false at a hard boundary).
	Neighbor(t TileCoord, d Offset) (TileCoord, bool)
}

// Torus wraps both axes: every tile has all 8 neighbours. With TX or TY == 1
// a tile becomes its own neighbour on that axis; the Border.Side field keeps
// such self-halos unambiguous.
type Torus struct{ TX, TY int }

func (s Torus) Dims() (int, int) { return s.TX, s.TY }

func (s Torus) Neighbor(t TileCoord, d Offset) (TileCoord, bool) {
	return TileCoord{mod(t.X+d.DX, s.TX), mod(t.Y+d.DY, s.TY)}, true
}

// Bounded is a finite rectangle with hard, permanently-dead edges. Tiles at
// the border simply have fewer neighbours.
type Bounded struct{ TX, TY int }

func (s Bounded) Dims() (int, int) { return s.TX, s.TY }

func (s Bounded) Neighbor(t TileCoord, d Offset) (TileCoord, bool) {
	nx, ny := t.X+d.DX, t.Y+d.DY
	if nx < 0 || nx >= s.TX || ny < 0 || ny >= s.TY {
		return TileCoord{}, false
	}
	return TileCoord{nx, ny}, true
}

func mod(a, m int) int {
	r := a % m
	if r < 0 {
		r += m
	}
	return r
}

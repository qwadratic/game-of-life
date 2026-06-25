// Package ca implements a distributed, asynchronous cellular-automaton engine.
//
// The world is decomposed into fixed-size tiles. Each tile is driven by a
// worker that advances its local block of cells one generation at a time using
// the classic ghost-cell (halo) stencil. Workers are coupled only to their
// neighbours: a tile can advance from generation g to g+1 as soon as it has
// received the border ("halo") cells of every existing neighbour for
// generation g. This is conservative asynchronous simulation
// (Chandy-Misra-Bryant): there is no global barrier, tiles drift apart in
// generation, and that drift is the parallelism.
//
// Because adjacent tiles can never differ by more than one generation, each
// worker only buffers a couple of generations of halos -> O(1) memory per
// tile. The result is identical to a synchronous simulator regardless of
// scheduling, so the engine is deterministic.
package ca

// Cell is the packed state of a single cell. Bit 0 is the "alive" bit used by
// totalistic rules; higher bits are available for multi-state rules
// (Generations) and arbitrary per-cell memory.
type Cell uint32

// Offset is a relative displacement, used both for neighbourhood offsets
// (cell granularity) and for tile-adjacency directions (tile granularity).
type Offset struct{ DX, DY int }

func (o Offset) neg() Offset { return Offset{-o.DX, -o.DY} }

// TileCoord identifies a tile within the world.
type TileCoord struct{ X, Y int }

// MooreOffsets is the 8-cell Moore neighbourhood (range 1).
func MooreOffsets() []Offset {
	out := make([]Offset, 0, 8)
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			if dx == 0 && dy == 0 {
				continue
			}
			out = append(out, Offset{dx, dy})
		}
	}
	return out
}

// VonNeumannOffsets is the 4-cell von Neumann neighbourhood (range 1).
func VonNeumannOffsets() []Offset {
	return []Offset{{0, -1}, {-1, 0}, {1, 0}, {0, 1}}
}

// Border is a halo message: the strip of a source tile's interior cells that
// is adjacent to a destination tile, tagged with the generation it belongs to.
// Side is the ring side of the *destination* on which the strip is placed,
// which disambiguates delivery even when a tile is its own neighbour (a 1-wide
// torus axis).
type Border struct {
	Src   TileCoord
	Dst   TileCoord
	Side  Offset
	Gen   uint64
	Cells []Cell
}

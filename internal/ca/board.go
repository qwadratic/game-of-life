package ca

import "strings"

// Pattern is a set of live (or non-quiescent) cells in global cell coordinates.
type Pattern map[[2]int]Cell

// Cells returns the live coordinates of a few well-known Life patterns, placed
// with their top-left at (x,y).
func Blinker(x, y int) Pattern {
	return Pattern{{x, y}: 1, {x + 1, y}: 1, {x + 2, y}: 1}
}

func Glider(x, y int) Pattern {
	rel := [][2]int{{1, 0}, {2, 1}, {0, 2}, {1, 2}, {2, 2}}
	p := Pattern{}
	for _, c := range rel {
		p[[2]int{x + c[0], y + c[1]}] = 1
	}
	return p
}

// Merge overlays b onto a (b wins on conflict) and returns a.
func (a Pattern) Merge(b Pattern) Pattern {
	for k, v := range b {
		a[k] = v
	}
	return a
}

// Board is a dense global grid, used for assembly and rendering.
type Board struct {
	W, H  int
	Cells []Cell
}

func (b Board) At(x, y int) Cell { return b.Cells[y*b.W+x] }

// AssembleBoard stitches per-tile snapshots into one global board of size
// (tx*T) x (ty*T).
func AssembleBoard(tx, ty, t int, snaps map[TileCoord]TileSnapshot) Board {
	w, h := tx*t, ty*t
	b := Board{W: w, H: h, Cells: make([]Cell, w*h)}
	for tc, s := range snaps {
		for ly := 0; ly < t; ly++ {
			for lx := 0; lx < t; lx++ {
				gx, gy := tc.X*t+lx, tc.Y*t+ly
				b.Cells[gy*w+gx] = s.Cells[ly*t+lx]
			}
		}
	}
	return b
}

// Render draws the board as ASCII: '#' for state 1, a digit for higher states,
// '.' for dead.
func (b Board) Render() string {
	var sb strings.Builder
	for y := 0; y < b.H; y++ {
		for x := 0; x < b.W; x++ {
			c := b.At(x, y)
			switch {
			case c == 0:
				sb.WriteByte('.')
			case c == 1:
				sb.WriteByte('#')
			default:
				sb.WriteByte(byte('0' + c%10))
			}
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// Live counts non-zero cells.
func (b Board) Live() int {
	n := 0
	for _, c := range b.Cells {
		if c != 0 {
			n++
		}
	}
	return n
}

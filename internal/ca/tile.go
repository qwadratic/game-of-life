package ca

// This file contains the pure, single-tile stencil mechanics: how to extract
// the border strip sent to a neighbour, how to place a received halo into the
// ghost ring, and how to advance the tile's interior by one generation. None
// of it knows about scheduling, transport or topology wrapping.

// axisRange returns the [lo,hi) span of interior indices that a strip in
// direction sign occupies along one axis, for tile size t and halo radius r.
//
//	sign < 0 : the r cells nearest the low edge   -> [0, r)
//	sign > 0 : the r cells nearest the high edge  -> [t-r, t)
//	sign == 0: the whole axis                     -> [0, t)
func axisRange(sign, t, r int) (lo, hi int) {
	switch {
	case sign < 0:
		return 0, r
	case sign > 0:
		return t - r, t
	default:
		return 0, t
	}
}

// ringRange returns the [lo,hi) span of padded-grid indices for the ghost-ring
// block on the given side, for tile size t and halo radius r. The padded grid
// has width t+2r with the interior occupying [r, r+t).
func ringRange(sign, t, r int) (lo, hi int) {
	switch {
	case sign < 0:
		return 0, r
	case sign > 0:
		return r + t, t + 2*r
	default:
		return r, r + t
	}
}

// extractStrip pulls the block of interior cells adjacent to the neighbour in
// direction d, row-major (y then x, increasing).
func extractStrip(interior []Cell, t, r int, d Offset) []Cell {
	xlo, xhi := axisRange(d.DX, t, r)
	ylo, yhi := axisRange(d.DY, t, r)
	out := make([]Cell, 0, (xhi-xlo)*(yhi-ylo))
	for y := ylo; y < yhi; y++ {
		for x := xlo; x < xhi; x++ {
			out = append(out, interior[y*t+x])
		}
	}
	return out
}

// buildPadded constructs the (t+2r)^2 work grid: quiescent everywhere, the
// interior copied into the centre, and each received halo placed into its ring
// block. Missing halos (hard boundaries) are left quiescent.
func buildPadded(interior []Cell, t, r int, q Cell, halos map[Offset][]Cell) []Cell {
	p := t + 2*r
	g := make([]Cell, p*p)
	if q != 0 {
		for i := range g {
			g[i] = q
		}
	}
	for y := 0; y < t; y++ {
		copy(g[(y+r)*p+r:(y+r)*p+r+t], interior[y*t:(y+1)*t])
	}
	for side, strip := range halos {
		xlo, xhi := ringRange(side.DX, t, r)
		ylo, yhi := ringRange(side.DY, t, r)
		i := 0
		for y := ylo; y < yhi; y++ {
			for x := xlo; x < xhi; x++ {
				if i < len(strip) {
					g[y*p+x] = strip[i]
				}
				i++
			}
		}
	}
	return g
}

// stepInterior advances the interior one generation using the padded grid.
func stepInterior(padded []Cell, t, r int, rule Rule) []Cell {
	p := t + 2*r
	offs := rule.Offsets()
	out := make([]Cell, t*t)
	nbrs := make([]Cell, len(offs))
	for y := 0; y < t; y++ {
		for x := 0; x < t; x++ {
			px, py := x+r, y+r
			self := padded[py*p+px]
			for i, o := range offs {
				nbrs[i] = padded[(py+o.DY)*p+(px+o.DX)]
			}
			out[y*t+x] = rule.Next(self, nbrs)
		}
	}
	return out
}

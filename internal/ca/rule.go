package ca

import (
	"fmt"
	"strconv"
	"strings"
)

// Rule is the cellular-automaton transition function. It is intentionally
// general: Next receives the cell's own state and the states of its
// neighbours in Offsets() order, so it can express totalistic, outer-
// totalistic, multi-state and non-totalistic (configuration-dependent) rules
// alike.
type Rule interface {
	// Next returns the cell's next state. neighbours[i] corresponds to
	// Offsets()[i]; cells outside the world report Quiescent().
	Next(self Cell, neighbours []Cell) Cell
	// Offsets is the neighbourhood. Its maximum Chebyshev radius determines
	// the halo width required by the engine.
	Offsets() []Offset
	// Quiescent is the background state (cells that have never been touched).
	Quiescent() Cell
}

// Radius returns the Chebyshev radius of a neighbourhood, i.e. the halo width
// a rule needs.
func Radius(r Rule) int {
	w := 0
	for _, o := range r.Offsets() {
		w = max(w, abs(o.DX), abs(o.DY))
	}
	if w == 0 {
		w = 1
	}
	return w
}

// Totalistic2 is a two-state outer-totalistic ("Life-like") rule defined by
// birth and survival counts, e.g. Conway's Life is B3/S23.
type Totalistic2 struct {
	Born    uint16 // bit n set => a dead cell with n live neighbours is born
	Survive uint16 // bit n set => a live cell with n live neighbours survives
	Nbhd    []Offset
}

func (r Totalistic2) Offsets() []Offset { return r.Nbhd }
func (r Totalistic2) Quiescent() Cell   { return 0 }

func (r Totalistic2) Next(self Cell, nbrs []Cell) Cell {
	n := 0
	for _, c := range nbrs {
		if c&1 == 1 {
			n++
		}
	}
	if self&1 == 1 {
		if r.Survive&(1<<uint(n)) != 0 {
			return 1
		}
		return 0
	}
	if r.Born&(1<<uint(n)) != 0 {
		return 1
	}
	return 0
}

// Generations is a multi-state rule (Conway's "Generations" family, e.g.
// Brian's Brain = B2/S/3): state 0 is dead, 1 is alive, and 2..States-1 are
// "dying" refractory states that decay deterministically back to dead. Only
// state-1 ("alive") neighbours count toward birth/survival.
type Generations struct {
	Born    uint16
	Survive uint16
	States  int // total number of states, >= 3
	Nbhd    []Offset
}

func (r Generations) Offsets() []Offset { return r.Nbhd }
func (r Generations) Quiescent() Cell   { return 0 }

func (r Generations) Next(self Cell, nbrs []Cell) Cell {
	n := 0
	for _, c := range nbrs {
		if c == 1 {
			n++
		}
	}
	switch {
	case self == 0:
		if r.Born&(1<<uint(n)) != 0 {
			return 1
		}
		return 0
	case self == 1:
		if r.Survive&(1<<uint(n)) != 0 {
			return 1
		}
		return 2 // begin dying
	default:
		nxt := self + 1
		if int(nxt) >= r.States {
			return 0
		}
		return nxt
	}
}

// ParseLife parses a Golly-style rule string into a Rule using the given
// neighbourhood. Forms:
//
//	"B3/S23"        -> Totalistic2 (Conway)
//	"B36/S23"       -> Totalistic2 (HighLife)
//	"B2/S/3"        -> Generations with 3 states (Brian's Brain)
//	"B357/S1358/C5" -> Generations with 5 states
func ParseLife(s string, nbhd []Offset) (Rule, error) {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, "/")
	if len(parts) < 2 || len(parts) > 3 {
		return nil, fmt.Errorf("rule %q: want B.../S... or B.../S.../C n", s)
	}
	born, err := parseCounts(parts[0], 'B')
	if err != nil {
		return nil, err
	}
	surv, err := parseCounts(parts[1], 'S')
	if err != nil {
		return nil, err
	}
	if len(parts) == 2 {
		return Totalistic2{Born: born, Survive: surv, Nbhd: nbhd}, nil
	}
	states, err := parseStates(parts[2])
	if err != nil {
		return nil, err
	}
	return Generations{Born: born, Survive: surv, States: states, Nbhd: nbhd}, nil
}

func parseCounts(field string, prefix byte) (uint16, error) {
	if len(field) == 0 || field[0] != prefix {
		return 0, fmt.Errorf("expected %q-prefixed field, got %q", string(prefix), field)
	}
	var mask uint16
	for _, c := range field[1:] {
		if c < '0' || c > '8' {
			return 0, fmt.Errorf("invalid neighbour count %q in %q", string(c), field)
		}
		mask |= 1 << uint(c-'0')
	}
	return mask, nil
}

func parseStates(field string) (int, error) {
	field = strings.TrimPrefix(strings.TrimPrefix(field, "C"), "G")
	n, err := strconv.Atoi(field)
	if err != nil || n < 3 {
		return 0, fmt.Errorf("invalid state count %q (need integer >= 3)", field)
	}
	return n, nil
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

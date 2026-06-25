package ca

import (
	"context"
	"math/rand"
	"net/http/httptest"
	"sync"
	"testing"
)

// --- reference synchronous simulator (ground truth) ------------------------

func refStep(cur []Cell, w, h int, rule Rule, wrap bool) []Cell {
	offs := rule.Offsets()
	q := rule.Quiescent()
	out := make([]Cell, w*h)
	nb := make([]Cell, len(offs))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			for i, o := range offs {
				nx, ny := x+o.DX, y+o.DY
				if wrap {
					nb[i] = cur[mod(ny, h)*w+mod(nx, w)]
				} else if nx < 0 || nx >= w || ny < 0 || ny >= h {
					nb[i] = q
				} else {
					nb[i] = cur[ny*w+nx]
				}
			}
			out[y*w+x] = rule.Next(cur[y*w+x], nb)
		}
	}
	return out
}

func refRun(initial Pattern, w, h int, rule Rule, gens uint64, wrap bool) Board {
	cur := make([]Cell, w*h)
	q := rule.Quiescent()
	if q != 0 {
		for i := range cur {
			cur[i] = q
		}
	}
	for k, v := range initial {
		if k[0] >= 0 && k[0] < w && k[1] >= 0 && k[1] < h {
			cur[k[1]*w+k[0]] = v
		}
	}
	for g := uint64(0); g < gens; g++ {
		cur = refStep(cur, w, h, rule, wrap)
	}
	return Board{W: w, H: h, Cells: cur}
}

// --- cluster harness -------------------------------------------------------

func runInProc(cfg Config, initial Pattern) Board {
	nodes, _ := NewCluster(cfg, map[[2]int]Cell(initial))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	for _, n := range nodes {
		wg.Add(1)
		go func(n *Node) { defer wg.Done(); n.Run(ctx) }(n)
	}
	wg.Wait() // each Run returns once its local workers hit MaxGen
	snaps := map[TileCoord]TileSnapshot{}
	for _, n := range nodes {
		for tc, s := range n.Snapshot() {
			snaps[tc] = s
		}
	}
	tx, ty := cfg.Topo.Dims()
	return AssembleBoard(tx, ty, cfg.TileSize, snaps)
}

func boardsEqual(t *testing.T, got, want Board, msg string) {
	t.Helper()
	if got.W != want.W || got.H != want.H {
		t.Fatalf("%s: size %dx%d != %dx%d", msg, got.W, got.H, want.W, want.H)
	}
	for i := range got.Cells {
		if got.Cells[i] != want.Cells[i] {
			x, y := i%got.W, i/got.W
			t.Fatalf("%s: mismatch at (%d,%d): got %d want %d\n--- got ---\n%s--- want ---\n%s",
				msg, x, y, got.Cells[i], want.Cells[i], got.Render(), want.Render())
		}
	}
}

func conway(nbhd []Offset) Rule { return Totalistic2{Born: 1 << 3, Survive: 1<<2 | 1<<3, Nbhd: nbhd} }

// --- tests -----------------------------------------------------------------

func TestBlinkerOscillatesOnTorus(t *testing.T) {
	cfg := Config{
		Topo: Torus{TX: 1, TY: 1}, Rule: conway(MooreOffsets()),
		TileSize: 6, MaxGen: 2, Placement: ModPlacement{TX: 1, N: 1},
	}
	got := runInProc(cfg, Blinker(1, 2))
	want := refRun(Blinker(1, 2), 6, 6, conway(MooreOffsets()), 2, true)
	boardsEqual(t, got, want, "blinker period 2")
	if got.Live() != 3 {
		t.Fatalf("blinker should have 3 live cells, got %d", got.Live())
	}
}

func TestGliderCrossesTileBoundary(t *testing.T) {
	// 4x4 tiles of 5 => 20x20 torus; glider travels across several tile seams.
	cfg := Config{
		Topo: Torus{TX: 4, TY: 4}, Rule: conway(MooreOffsets()),
		TileSize: 5, MaxGen: 24, Placement: ModPlacement{TX: 4, N: 3},
	}
	got := runInProc(cfg, Glider(1, 1))
	want := refRun(Glider(1, 1), 20, 20, conway(MooreOffsets()), 24, true)
	boardsEqual(t, got, want, "glider across boundaries")
}

func TestMatchesReferenceManyConfigs(t *testing.T) {
	rules := map[string]Rule{
		"conway-moore": conway(MooreOffsets()),
		"highlife":     Totalistic2{Born: 1<<3 | 1<<6, Survive: 1<<2 | 1<<3, Nbhd: MooreOffsets()},
		"vonneumann":   Totalistic2{Born: 1 << 1, Survive: 1<<0 | 1<<1, Nbhd: VonNeumannOffsets()},
		"brians-brain": Generations{Born: 1 << 2, Survive: 0, States: 3, Nbhd: MooreOffsets()},
	}
	for name, rule := range rules {
		for _, surf := range []string{"torus", "bounded"} {
			for _, nNodes := range []int{1, 3} {
				t.Run(name+"/"+surf+"/n"+itoa(nNodes), func(t *testing.T) {
					const tx, ty, ts = 4, 3, 5
					w, h := tx*ts, ty*ts
					rng := rand.New(rand.NewSource(int64(len(name)) + int64(nNodes)*7))
					initial := Pattern{}
					for i := 0; i < w*h/3; i++ {
						initial[[2]int{rng.Intn(w), rng.Intn(h)}] = 1
					}
					var topo Topology
					wrap := surf == "torus"
					if wrap {
						topo = Torus{TX: tx, TY: ty}
					} else {
						topo = Bounded{TX: tx, TY: ty}
					}
					cfg := Config{Topo: topo, Rule: rule, TileSize: ts, MaxGen: 17,
						Placement: ModPlacement{TX: tx, N: nNodes}}
					got := runInProc(cfg, clone(initial))
					want := refRun(clone(initial), w, h, rule, 17, wrap)
					boardsEqual(t, got, want, name+"/"+surf)
				})
			}
		}
	}
}

func TestHTTPTransportDistributed(t *testing.T) {
	const tx, ty, ts = 4, 4, 5
	const N = 3
	w, h := tx*ts, ty*ts
	rule := conway(MooreOffsets())
	cfg := Config{Topo: Torus{TX: tx, TY: ty}, Rule: rule, TileSize: ts, MaxGen: 20,
		Placement: ModPlacement{TX: tx, N: N}}

	rng := rand.New(rand.NewSource(99))
	initial := Pattern{}
	for i := 0; i < w*h/3; i++ {
		initial[[2]int{rng.Intn(w), rng.Intn(h)}] = 1
	}

	// build transports + nodes, then stand up real HTTP servers and wire peers.
	transports := make([]*HTTPTransport, N)
	nodes := make([]*Node, N)
	servers := make([]*httptest.Server, N)
	for i := 0; i < N; i++ {
		transports[i] = NewHTTPTransport(map[int]string{})
		nodes[i] = NewNode(i, cfg, transports[i], map[[2]int]Cell(clone(initial)))
		transports[i].Attach(nodes[i])
		servers[i] = httptest.NewServer(transports[i].Handler())
	}
	defer func() {
		for _, s := range servers {
			s.Close()
		}
	}()
	for i := 0; i < N; i++ {
		for j := 0; j < N; j++ {
			if i != j {
				transports[i].peers[j] = servers[j].URL
			}
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	for _, n := range nodes {
		wg.Add(1)
		go func(n *Node) { defer wg.Done(); n.Run(ctx) }(n)
	}
	wg.Wait()

	snaps := map[TileCoord]TileSnapshot{}
	for _, n := range nodes {
		for tc, s := range n.Snapshot() {
			snaps[tc] = s
		}
	}
	got := AssembleBoard(tx, ty, ts, snaps)
	want := refRun(clone(initial), w, h, rule, 20, true)
	boardsEqual(t, got, want, "http distributed vs reference")
}

func clone(p Pattern) Pattern {
	out := Pattern{}
	for k, v := range p {
		out[k] = v
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

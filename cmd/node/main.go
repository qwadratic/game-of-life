// Command node runs a distributed cellular-automaton cluster built on the ca
// engine. It can run the whole cluster inside one process (--single, handy for
// a quick demo) or act as a single networked node that exchanges halos with
// peers over HTTP (the real distributed mode).
//
// Single-process demo:
//
//	node --single --nodes 4 --tiles 6x6 --tilesize 8 \
//	     --rule B3/S23 --gens 60 --pattern glider@2,2 --print
//
// Distributed (run one per host/port; node 0 prints and tears down):
//
//	node --id 0 --listen :8000 --peers 0=http://h0:8000,1=http://h1:8001 \
//	     --tiles 8x8 --tilesize 16 --rule B3/S23 --gens 200 \
//	     --pattern random:0.2 --seed 7 --print
//	node --id 1 --listen :8001 --peers 0=http://h0:8000,1=http://h1:8001 \
//	     --tiles 8x8 --tilesize 16 --rule B3/S23 --gens 200 \
//	     --pattern random:0.2 --seed 7
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qwadratic/game-of-life/internal/ca"
)

func main() {
	var (
		single   = flag.Bool("single", false, "run the whole cluster in one process")
		id       = flag.Int("id", 0, "this node's id (distributed mode)")
		listen   = flag.String("listen", ":8000", "listen address (distributed mode)")
		peersArg = flag.String("peers", "", "comma list id=url for all nodes (distributed mode)")
		nodes    = flag.Int("nodes", 1, "number of nodes (single mode)")
		tilesArg = flag.String("tiles", "4x4", "world size in tiles, TXxTY")
		tileSize = flag.Int("tilesize", 8, "cells per tile edge")
		surface  = flag.String("surface", "torus", "torus|bounded")
		ruleArg  = flag.String("rule", "B3/S23", "rule, e.g. B3/S23 or B2/S/3")
		nbhdArg  = flag.String("nbhd", "moore", "moore|vonneumann")
		gens     = flag.Uint64("gens", 50, "generations to run")
		patArg   = flag.String("pattern", "glider@1,1", "blinker@x,y | glider@x,y | random:density")
		seed     = flag.Int64("seed", 1, "rng seed for random pattern")
		print    = flag.Bool("print", false, "gather and print the final board")
	)
	flag.Parse()

	tx, ty, err := parseDims(*tilesArg)
	must(err)
	nbhd := ca.MooreOffsets()
	if *nbhdArg == "vonneumann" {
		nbhd = ca.VonNeumannOffsets()
	}
	rule, err := ca.ParseLife(*ruleArg, nbhd)
	must(err)
	var topo ca.Topology = ca.Torus{TX: tx, TY: ty}
	if *surface == "bounded" {
		topo = ca.Bounded{TX: tx, TY: ty}
	}
	w, h := tx**tileSize, ty**tileSize
	initial, err := parsePattern(*patArg, w, h, *seed)
	must(err)

	if *single {
		runSingle(*nodes, tx, topo, rule, *tileSize, *gens, initial, *print)
		return
	}
	runDistributed(*id, *listen, *peersArg, tx, topo, rule, *tileSize, *gens, initial, *print)
}

func runSingle(n, tx int, topo ca.Topology, rule ca.Rule, ts int, gens uint64, initial ca.Pattern, print bool) {
	cfg := ca.Config{Topo: topo, Rule: rule, TileSize: ts, MaxGen: gens,
		Placement: ca.ModPlacement{TX: tx, N: n}}
	start := time.Now()
	cluster, _ := ca.NewCluster(cfg, map[[2]int]ca.Cell(initial))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	for _, nd := range cluster {
		wg.Add(1)
		go func(nd *ca.Node) { defer wg.Done(); nd.Run(ctx) }(nd)
	}
	wg.Wait()
	dur := time.Since(start)

	snaps := map[ca.TileCoord]ca.TileSnapshot{}
	for _, nd := range cluster {
		for tc, s := range nd.Snapshot() {
			snaps[tc] = s
		}
	}
	tyy := ttY(topo)
	board := ca.AssembleBoard(tx, tyy, ts, snaps)
	log.Printf("done: %d nodes, %d gens, %dx%d cells in %s (%d live)",
		n, gens, board.W, board.H, dur, board.Live())
	if print {
		fmt.Print(board.Render())
	}
}

func runDistributed(id int, listen, peersArg string, tx int, topo ca.Topology, rule ca.Rule, ts int, gens uint64, initial ca.Pattern, print bool) {
	peers, err := parsePeers(peersArg)
	must(err)
	n := len(peers)
	if n == 0 {
		log.Fatal("distributed mode requires --peers")
	}
	cfg := ca.Config{Topo: topo, Rule: rule, TileSize: ts, MaxGen: gens,
		Placement: ca.ModPlacement{TX: tx, N: n}}

	transport := ca.NewHTTPTransport(map[int]string{})
	node := ca.NewNode(id, cfg, transport, map[[2]int]ca.Cell(initial))
	transport.Attach(node)
	for pid, url := range peers {
		if pid != id {
			transport.SetPeer(pid, url)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	transport.OnShutdown(cancel)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	go func() { <-sig; cancel() }()

	go func() {
		if err := transport.Serve(ctx, listen); err != nil {
			log.Printf("serve: %v", err)
		}
	}()

	log.Printf("node %d listening on %s, owns %d tiles", id, listen, len(node.OwnedTiles()))
	start := time.Now()
	node.Run(ctx) // returns once local workers reach MaxGen
	log.Printf("node %d reached gen %d in %s", id, gens, time.Since(start))

	if print {
		gatherAndPrint(peers, tx, ttY(topo), ts, gens, node)
		client := &http.Client{Timeout: 3 * time.Second}
		for pid, url := range peers {
			if pid != id {
				ca.PostShutdown(client, url)
			}
		}
		cancel()
		return
	}
	<-ctx.Done() // serve until coordinator shuts us down
}

func gatherAndPrint(peers map[int]string, tx, ty, ts int, gens uint64, self *ca.Node) {
	client := &http.Client{Timeout: 3 * time.Second}
	snaps := map[ca.TileCoord]ca.TileSnapshot{}
	for tc, s := range self.Snapshot() {
		snaps[tc] = s
	}
	deadline := time.Now().Add(30 * time.Second)
	for pid, url := range peers {
		if pid == self.ID {
			continue
		}
		for {
			entries, err := ca.FetchSnapshot(client, url)
			if err == nil && allAtGen(entries, gens) {
				for _, e := range entries {
					snaps[e.Coord] = e.Snap
				}
				break
			}
			if time.Now().After(deadline) {
				log.Printf("timed out gathering from node %d", pid)
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	board := ca.AssembleBoard(tx, ty, ts, snaps)
	log.Printf("final board %dx%d, %d live", board.W, board.H, board.Live())
	fmt.Print(board.Render())
}

func allAtGen(entries []ca.SnapEntry, gens uint64) bool {
	for _, e := range entries {
		if e.Snap.Gen < gens {
			return false
		}
	}
	return len(entries) > 0
}

// --- small parsing helpers --------------------------------------------------

func ttY(topo ca.Topology) int { _, ty := topo.Dims(); return ty }

func parseDims(s string) (int, int, error) {
	p := strings.Split(strings.ToLower(s), "x")
	if len(p) != 2 {
		return 0, 0, fmt.Errorf("dims %q: want TXxTY", s)
	}
	tx, err1 := strconv.Atoi(p[0])
	ty, err2 := strconv.Atoi(p[1])
	if err1 != nil || err2 != nil || tx < 1 || ty < 1 {
		return 0, 0, fmt.Errorf("dims %q: invalid", s)
	}
	return tx, ty, nil
}

func parsePeers(s string) (map[int]string, error) {
	out := map[int]string{}
	if strings.TrimSpace(s) == "" {
		return out, nil
	}
	for _, kv := range strings.Split(s, ",") {
		parts := strings.SplitN(kv, "=", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("peer %q: want id=url", kv)
		}
		id, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil {
			return nil, fmt.Errorf("peer %q: bad id", kv)
		}
		out[id] = strings.TrimSpace(parts[1])
	}
	return out, nil
}

func parsePattern(s string, w, h int, seed int64) (ca.Pattern, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "random:") {
		d, err := strconv.ParseFloat(strings.TrimPrefix(s, "random:"), 64)
		if err != nil || d < 0 || d > 1 {
			return nil, fmt.Errorf("random density %q invalid", s)
		}
		rng := rand.New(rand.NewSource(seed))
		p := ca.Pattern{}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if rng.Float64() < d {
					p[[2]int{x, y}] = 1
				}
			}
		}
		return p, nil
	}
	name, x, y, err := parseAt(s)
	if err != nil {
		return nil, err
	}
	switch name {
	case "blinker":
		return ca.Blinker(x, y), nil
	case "glider":
		return ca.Glider(x, y), nil
	default:
		return nil, fmt.Errorf("unknown pattern %q", name)
	}
}

func parseAt(s string) (string, int, int, error) {
	at := strings.SplitN(s, "@", 2)
	name := at[0]
	x, y := 1, 1
	if len(at) == 2 {
		xy := strings.SplitN(at[1], ",", 2)
		if len(xy) != 2 {
			return "", 0, 0, fmt.Errorf("pattern coord %q: want x,y", at[1])
		}
		var e1, e2 error
		x, e1 = strconv.Atoi(strings.TrimSpace(xy[0]))
		y, e2 = strconv.Atoi(strings.TrimSpace(xy[1]))
		if e1 != nil || e2 != nil {
			return "", 0, 0, fmt.Errorf("pattern coord %q invalid", at[1])
		}
	}
	return name, x, y, nil
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

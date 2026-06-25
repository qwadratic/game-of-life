# Distributed Cellular-Automaton Engine

A generalized Game-of-Life-style engine that runs as **distributed asynchronous
workers**. It is the off-chain successor to the original TON/Solidity cell
contract in [`Solidity/`](Solidity/), which modelled each cell as an on-chain
account in a serial linked list. Here the world is decomposed into **tiles**,
each driven by a worker, coupled only to its neighbours, and spread across as
many processes/machines as you like.

## Design in one paragraph

The world is split into fixed-size tiles. Each tile advances generation by
generation using a **ghost-cell (halo) stencil**: to compute generation `g+1`
it needs its own cells at `g` plus the border cells of every neighbour at `g`.
A tile advances the instant those halos arrive — there is **no global barrier**
(conservative asynchronous / Chandy–Misra–Bryant simulation). Adjacent tiles
therefore never differ by more than one generation, so each worker buffers only
~2 generations of halos → **O(1) memory per tile**, and the result is identical
to a synchronous simulator regardless of scheduling, i.e. **deterministic**.

## How it covers the five requirements

| # | Requirement | Where it lives |
|---|---|---|
| 1 | **Surfaces** (torus, bounded, …) | `Topology` interface — `Torus`, `Bounded` today; Möbius/Klein/cylinder are added by implementing `Neighbor` (+ a strip flip). Wrapping is isolated here; the stencil is surface-agnostic. |
| 2 | **Any life-like / other CA** | `Rule` interface — `Totalistic2` (B/S), `Generations` (multi-state). `ParseLife` reads `B3/S23`, `B36/S23`, `B2/S/3`, … Non-totalistic rules drop in because `Next` already receives the ordered neighbour vector. |
| 3 | **Arbitrary memory bits** | `Cell` is a packed `uint32`; bit 0 is "alive", higher bits carry multi-state / per-cell memory the rule reads and writes. |
| 4 | **Async "advance if you can"** | `Worker.Run` blocks only until all neighbour halos for the current generation arrive, then steps. Tiles drift apart in generation; that drift is the parallelism. |
| 5 | **Multithreaded + distributed** | One goroutine per tile (multi-core via `GOMAXPROCS`); `Placement` shards tiles across nodes; `RemoteTransport` has an in-process impl and an **HTTP impl** for genuine multi-machine runs. No global hotspot — the serial linked list of the on-chain version is gone. |

## Layout

```
internal/ca/
  types.go      Cell, Offset, TileCoord, Border (halo message)
  rule.go       Rule + Totalistic2, Generations, ParseLife
  topology.go   Topology + Torus, Bounded
  tile.go       pure stencil: strip extraction, ghost ring, one step
  worker.go     conservative-async per-tile loop
  node.go       owns a shard of tiles, routes halos local/remote
  placement.go  tile -> node mapping (Mod, Band)
  cluster.go    in-process multi-node transport
  http.go       HTTP transport (gob over POST) + snapshot/shutdown
  board.go      patterns + global board assembly + ASCII render
cmd/node/       CLI: single-process cluster or one networked node
```

## Run it

Single process, whole cluster in-process:

```bash
go run ./cmd/node --single --nodes 4 --tiles 6x6 --tilesize 8 \
    --rule B3/S23 --gens 60 --pattern glider@2,2 --print
```

Genuinely distributed (one process per node; node 0 prints and tears down):

```bash
PEERS=0=http://127.0.0.1:8400,1=http://127.0.0.1:8401,2=http://127.0.0.1:8402
go run ./cmd/node --id 1 --listen 127.0.0.1:8401 --peers $PEERS \
    --tiles 4x4 --tilesize 6 --rule B3/S23 --gens 16 --pattern glider@1,1 &
go run ./cmd/node --id 2 --listen 127.0.0.1:8402 --peers $PEERS \
    --tiles 4x4 --tilesize 6 --rule B3/S23 --gens 16 --pattern glider@1,1 &
go run ./cmd/node --id 0 --listen 127.0.0.1:8400 --peers $PEERS \
    --tiles 4x4 --tilesize 6 --rule B3/S23 --gens 16 --pattern glider@1,1 --print
```

## Tests

```bash
go test -race ./internal/ca/
```

The suite checks blinker oscillation and a glider crossing tile seams, and —
most importantly — replays many configs (Conway/HighLife/von-Neumann/Brian's
Brain × torus/bounded × 1 and 3 nodes, plus the **real HTTP transport**)
against a synchronous reference simulator and requires bit-for-bit equality.

## Roadmap (not yet built)

- **Endless plane**: dynamic tile spawn/retire as activity moves, with the
  membrane/retirement handshake (a quiescent tile self-destructs after sending
  its dead halo and is re-instantiated on demand).
- **Non-orientable surfaces**: Möbius/Klein via halo strip transforms.
- **Larger neighbourhoods (range > 1)**: the stencil already takes a radius;
  needs wider strips and `radius <= tile size`.
- **Table-driven rules** (`OuterTotalisticK`, non-totalistic) loaded from a
  shared rule table.
- **Live visualization**: stream per-tile snapshots to a renderer (consistent
  cut at a chosen generation, since tiles run at different generations).

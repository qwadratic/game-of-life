package ca

import "sync"

// InProc is a RemoteTransport that wires several nodes inside one process,
// delivering "remote" halos by a direct call into the target node. It lets a
// single binary run a whole cluster (and lets tests exercise multi-node
// routing without sockets) while using the exact same code paths as the HTTP
// transport.
type InProc struct {
	mu    sync.RWMutex
	nodes map[int]*Node
}

func NewInProc() *InProc { return &InProc{nodes: map[int]*Node{}} }

func (t *InProc) Register(n *Node) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.nodes[n.ID] = n
}

func (t *InProc) SendRemote(node int, b Border) {
	t.mu.RLock()
	n := t.nodes[node]
	t.mu.RUnlock()
	if n != nil {
		n.DeliverLocal(b)
	}
}

// NewCluster builds an in-process cluster of cfg.Placement.NumNodes() nodes,
// seeded with the given initial cells, all wired through one InProc transport.
func NewCluster(cfg Config, initial map[[2]int]Cell) ([]*Node, *InProc) {
	tr := NewInProc()
	num := cfg.Placement.NumNodes()
	nodes := make([]*Node, num)
	for i := 0; i < num; i++ {
		nodes[i] = NewNode(i, cfg, tr, initial)
		tr.Register(nodes[i])
	}
	return nodes, tr
}

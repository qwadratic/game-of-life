package ca

import (
	"bytes"
	"context"
	"encoding/gob"
	"fmt"
	"net/http"
	"time"
)

// SnapEntry is one tile's snapshot keyed by coordinate, used by the /snapshot
// endpoint and the gather client.
type SnapEntry struct {
	Coord TileCoord
	Snap  TileSnapshot
}

// HTTPTransport is the genuine multi-machine RemoteTransport: it ships halos to
// peers as gob-encoded POSTs and serves an HTTP endpoint that injects inbound
// halos into the local node. One HTTPTransport instance backs one node.
type HTTPTransport struct {
	peers      map[int]string // node ID -> base URL, e.g. "http://host:port"
	client     *http.Client
	node       *Node // set via Attach before serving
	onShutdown func()
}

// NewHTTPTransport creates a transport that can reach the given peers.
func NewHTTPTransport(peers map[int]string) *HTTPTransport {
	return &HTTPTransport{
		peers:  peers,
		client: &http.Client{Timeout: 5 * time.Second},
	}
}

// Attach binds the local node so inbound halos can be delivered.
func (t *HTTPTransport) Attach(n *Node) { t.node = n }

// OnShutdown registers a callback invoked when a peer hits the /shutdown
// endpoint (used to tear the cluster down once results are gathered).
func (t *HTTPTransport) OnShutdown(f func()) { t.onShutdown = f }

// SetPeer registers a peer's base URL.
func (t *HTTPTransport) SetPeer(id int, url string) { t.peers[id] = url }

// SendRemote POSTs a halo to the owning peer, retrying with backoff so that a
// peer which has not finished booting yet does not drop halos.
func (t *HTTPTransport) SendRemote(node int, b Border) {
	url, ok := t.peers[node]
	if !ok {
		return
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(b); err != nil {
		return
	}
	body := buf.Bytes()
	backoff := 50 * time.Millisecond
	for attempt := 0; attempt < 6; attempt++ {
		resp, err := t.client.Post(url+"/border", "application/octet-stream", bytes.NewReader(body))
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(backoff)
		backoff *= 2
	}
}

// Handler returns the HTTP handler exposing /border and /snapshot for this
// node. /snapshot is JSON-friendly via gob for simple cross-node gathering.
func (t *HTTPTransport) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/border", func(w http.ResponseWriter, r *http.Request) {
		var b Border
		if err := gob.NewDecoder(r.Body).Decode(&b); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		t.node.DeliverLocal(b)
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/snapshot", func(w http.ResponseWriter, r *http.Request) {
		snap := t.node.Snapshot()
		out := make([]SnapEntry, 0, len(snap))
		for tc, s := range snap {
			out = append(out, SnapEntry{tc, s})
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		gob.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/shutdown", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if t.onShutdown != nil {
			t.onShutdown()
		}
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	return mux
}

// FetchSnapshot pulls one peer's tile snapshots.
func FetchSnapshot(client *http.Client, baseURL string) ([]SnapEntry, error) {
	resp, err := client.Get(baseURL + "/snapshot")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out []SnapEntry
	if err := gob.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// PostShutdown asks a peer to shut down.
func PostShutdown(client *http.Client, baseURL string) {
	resp, err := client.Post(baseURL+"/shutdown", "text/plain", nil)
	if err == nil {
		resp.Body.Close()
	}
}

// Serve runs the node's HTTP server until ctx is cancelled.
func (t *HTTPTransport) Serve(ctx context.Context, addr string) error {
	srv := &http.Server{Addr: addr, Handler: t.Handler()}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		srv.Shutdown(shutCtx)
	}()
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

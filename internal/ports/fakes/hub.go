package fakes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"sync"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Hub is an in-memory learning hub (PLAN R109): like GitHub without a sha, it creates files
// and refuses (ErrConflict) to replace one.
type Hub struct {
	mu      sync.Mutex
	Files   map[string][]byte
	Err     error // every call fails with it
	Creates int
	Configs []ports.HubConfig
}

func (h *Hub) sha(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:20])
}

// Put stores a file as another system would have uploaded it.
func (h *Hub) Put(path string, data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.Files == nil {
		h.Files = map[string][]byte{}
	}
	h.Files[path] = slices.Clone(data)
}

// Create adds a file; ErrConflict when the path exists.
func (h *Hub) Create(_ context.Context, cfg ports.HubConfig, path string, content []byte, _ string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.Configs = append(h.Configs, cfg)
	if h.Err != nil {
		return h.Err
	}
	if _, ok := domain.ParseHubPath(path); !ok {
		return domain.ErrInvalid
	}
	if h.Files == nil {
		h.Files = map[string][]byte{}
	}
	if _, ok := h.Files[path]; ok {
		return domain.ErrConflict
	}
	h.Files[path] = slices.Clone(content)
	h.Creates++
	return nil
}

// List returns every file under learnings/.
func (h *Hub) List(_ context.Context, cfg ports.HubConfig) ([]ports.HubFile, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.Configs = append(h.Configs, cfg)
	if h.Err != nil {
		return nil, h.Err
	}
	var out []ports.HubFile
	for p, d := range h.Files {
		if strings.HasPrefix(p, domain.HubDir+"/") {
			out = append(out, ports.HubFile{Path: p, SHA: h.sha(d), Size: int64(len(d))})
		}
	}
	slices.SortFunc(out, func(a, b ports.HubFile) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// Read returns a file's content.
func (h *Hub) Read(_ context.Context, _ ports.HubConfig, f ports.HubFile) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.Err != nil {
		return nil, h.Err
	}
	d, ok := h.Files[f.Path]
	if !ok || h.sha(d) != f.SHA {
		return nil, domain.ErrNotFound
	}
	return slices.Clone(d), nil
}

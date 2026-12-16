package payloadcache

import (
	"math"
	"sync"

	"epsgen/internal/config"
)

type Renderer struct {
	cfg   config.PlaceholderCacheConfig
	mu    sync.RWMutex
	pools map[string][][]byte
}

func New(cfg config.PlaceholderCacheConfig) *Renderer {
	cfg = config.NormalizePlaceholderCache(cfg)
	return &Renderer{
		cfg:   cfg,
		pools: map[string][][]byte{},
	}
}

func (r *Renderer) Render(key string, seed int64, build func(seed int64) string) string {
	if r == nil || r.cfg.Mode != "dynamic" {
		return build(seed)
	}
	pool := r.pool(key, func(dst []byte, seed int64) []byte {
		return append(dst, build(seed)...)
	})
	return string(pool[positiveIndex(seed, len(pool))])
}

func (r *Renderer) Append(key string, seed int64, dst []byte, build func(dst []byte, seed int64) []byte) []byte {
	if r == nil || r.cfg.Mode != "dynamic" {
		return build(dst, seed)
	}
	pool := r.pool(key, build)
	return append(dst, pool[positiveIndex(seed, len(pool))]...)
}

func (r *Renderer) pool(key string, build func(dst []byte, seed int64) []byte) [][]byte {
	if key == "" {
		key = "_"
	}
	r.mu.RLock()
	pool := r.pools[key]
	r.mu.RUnlock()
	if len(pool) > 0 {
		return pool
	}
	return r.buildPool(key, build)
}

func (r *Renderer) buildPool(key string, build func(dst []byte, seed int64) []byte) [][]byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	if pool := r.pools[key]; len(pool) > 0 {
		return pool
	}
	size := r.cfg.PoolSize
	if size <= 0 {
		size = 50
	}
	pool := make([][]byte, size)
	for i := range pool {
		pool[i] = build(pool[i], int64(i+1)*7919)
	}
	r.pools[key] = pool
	return pool
}

func positiveIndex(seed int64, size int) int {
	if size <= 1 {
		return 0
	}
	if seed == math.MinInt64 {
		seed = 0
	}
	if seed < 0 {
		seed = -seed
	}
	return int(seed % int64(size))
}

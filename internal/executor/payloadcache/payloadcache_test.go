package payloadcache

import (
	"testing"

	"epsgen/internal/config"
)

func TestRendererUniqueBuildsEveryTime(t *testing.T) {
	renderer := New(config.PlaceholderCacheConfig{Mode: "unique"})
	count := 0
	for i := 0; i < 3; i++ {
		got := renderer.Render("source", int64(i), func(seed int64) string {
			count++
			return "payload"
		})
		if got != "payload" {
			t.Fatalf("Render() = %q", got)
		}
	}
	if count != 3 {
		t.Fatalf("build count = %d, want 3", count)
	}
}

func TestRendererDynamicBuildsPoolOnce(t *testing.T) {
	renderer := New(config.PlaceholderCacheConfig{Mode: "dynamic", PoolSize: 3})
	count := 0
	first := renderer.Render("source", 1, func(seed int64) string {
		count++
		return "payload"
	})
	for i := 0; i < 10; i++ {
		got := renderer.Render("source", int64(i), func(seed int64) string {
			count++
			return "other"
		})
		if got != first && got != "payload" {
			t.Fatalf("Render() = %q, want cached payload", got)
		}
	}
	if count != 3 {
		t.Fatalf("build count = %d, want pool size 3", count)
	}
}

package config_test

import (
	"runtime"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

func TestEmbedConcurrencyDefaultsToTheCPUsUpToFour(t *testing.T) {
	c, err := config.Load(baseEnv(t), noFiles)
	if err != nil {
		t.Fatal(err)
	}
	if want := min(runtime.GOMAXPROCS(0), 4); c.EmbedConcurrency != want {
		t.Fatalf("default EMBED_CONCURRENCY = %d, want %d (GOMAXPROCS %d, at most 4)", c.EmbedConcurrency, want, runtime.GOMAXPROCS(0))
	}
	c, err = config.Load(baseEnv(t).with("EMBED_CONCURRENCY", ""), noFiles)
	if err != nil || c.EmbedConcurrency != min(runtime.GOMAXPROCS(0), 4) {
		t.Fatalf("empty means unset: %v, %d", err, c.EmbedConcurrency)
	}
}

func TestEmbedConcurrencyTakesOneToSixteen(t *testing.T) {
	for _, v := range []struct {
		raw  string
		want int
	}{{"1", 1}, {"3", 3}, {"16", 16}} {
		c, err := config.Load(baseEnv(t).with("EMBED_CONCURRENCY", v.raw), noFiles)
		if err != nil || c.EmbedConcurrency != v.want {
			t.Errorf("EMBED_CONCURRENCY=%s: %v, %d", v.raw, err, c.EmbedConcurrency)
		}
	}
	for _, raw := range []string{"0", "17", "-1", "2.5", "four"} {
		_, err := config.Load(baseEnv(t).with("EMBED_CONCURRENCY", raw), noFiles)
		if err == nil || !strings.Contains(err.Error(), "  EMBED_CONCURRENCY: must be an integer from 1 to 16") {
			t.Errorf("EMBED_CONCURRENCY=%s: %v", raw, err)
		}
	}
}

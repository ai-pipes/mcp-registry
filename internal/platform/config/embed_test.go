package config_test

import (
	"runtime"
	"strconv"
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

func TestEmbedIndexConcurrencyDefaultsToOne(t *testing.T) {
	for _, env := range []env{baseEnv(t), baseEnv(t).with("EMBED_INDEX_CONCURRENCY", ""), baseEnv(t).with("EMBED_CONCURRENCY", "1")} {
		c, err := config.Load(env, noFiles)
		if err != nil || c.EmbedIndexConcurrency != 1 {
			t.Fatalf("default EMBED_INDEX_CONCURRENCY: %v, %d, want 1", err, c.EmbedIndexConcurrency)
		}
	}
}

// The index lane takes 1..EMBED_CONCURRENCY-1 slots, so one is always left for queries; with one
// slot the only valid value is 1 (the slot is shared, queries first).
func TestEmbedIndexConcurrencyLeavesOneSlotForQueries(t *testing.T) {
	ok := []struct{ total, index string }{{"4", "1"}, {"4", "3"}, {"16", "15"}, {"2", "1"}, {"1", "1"}}
	for _, v := range ok {
		c, err := config.Load(baseEnv(t).with("EMBED_CONCURRENCY", v.total, "EMBED_INDEX_CONCURRENCY", v.index), noFiles)
		if err != nil || strconv.Itoa(c.EmbedIndexConcurrency) != v.index {
			t.Errorf("EMBED_CONCURRENCY=%s EMBED_INDEX_CONCURRENCY=%s: %v, %d", v.total, v.index, err, c.EmbedIndexConcurrency)
		}
	}
	bad := []struct{ total, index, msg string }{
		{"4", "4", "from 1 to 3"},
		{"4", "0", "from 1 to 3"},
		{"1", "2", "from 1 to 1"},
		{"2", "2", "from 1 to 1"},
		{"16", "16", "from 1 to 15"},
		{"4", "two", "from 1 to 3"},
	}
	for _, v := range bad {
		_, err := config.Load(baseEnv(t).with("EMBED_CONCURRENCY", v.total, "EMBED_INDEX_CONCURRENCY", v.index), noFiles)
		if err == nil || !strings.Contains(err.Error(), "  EMBED_INDEX_CONCURRENCY: must be an integer "+v.msg) {
			t.Errorf("EMBED_CONCURRENCY=%s EMBED_INDEX_CONCURRENCY=%s: %v", v.total, v.index, err)
		}
	}
}

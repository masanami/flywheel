package codex

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestEstimateCountsEachTokenOnce(t *testing.T) {
	table := PriceTable{Models: map[string]Rate{"example": {Input: 2, Cached: 0.1, CacheWrite: 2.5, Output: 10}}}
	got := table.EstimateStandard("example", Usage{Input: 1000000, Cached: 500000, CacheWrite: 200000, Output: 100000, Reasoning: 80000, Total: 1100000})
	if got.USD == nil || math.Abs(*got.USD-2.15) > 1e-9 {
		t.Fatalf("estimate = %+v, want 2.15 USD", got)
	}
	if v := table.EstimateStandard("unknown", Usage{}); v.USD != nil {
		t.Fatal("missing price reported as known")
	}
	if v := table.EstimateStandard("example", Usage{Input: 30, Cached: 31}); v.USD != nil {
		t.Fatal("invalid counts reported as known")
	}
}

func TestPriceOverride(t *testing.T) {
	wd := t.TempDir()
	if err := os.Mkdir(filepath.Join(wd, ".flywheel"), 0700); err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"as_of":"test","models":{"custom":{"input":5,"cached_input":0.5,"cache_write":6,"output":20}}}`)
	if err := os.WriteFile(filepath.Join(wd, ".flywheel", "provider-prices.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	table, err := LoadPrices(wd)
	if err != nil {
		t.Fatal(err)
	}
	e := table.EstimateStandard("custom", Usage{Input: 1000000, Total: 1000000})
	if e.USD == nil || *e.USD != 5 || e.PriceAsOf != "test" {
		t.Fatalf("got %+v", e)
	}
}

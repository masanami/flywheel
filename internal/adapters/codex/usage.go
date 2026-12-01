package codex

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
)

//go:embed prices.json
var defaultPrices []byte

// Usage is one tokenUsage/updated breakdown. Input includes cached reads and
// writes; output includes reasoning. Do not double-count those subsets.
type Usage struct {
	Input      int64 `json:"inputTokens"`
	Cached     int64 `json:"cachedInputTokens"`
	CacheWrite int64 `json:"cacheWriteInputTokens"`
	Output     int64 `json:"outputTokens"`
	Reasoning  int64 `json:"reasoningOutputTokens"`
	Total      int64 `json:"totalTokens"`
}

// Delta computes incremental usage from a previous cumulative snapshot.
func (u Usage) Delta(prev Usage) (Usage, bool) {
	d := Usage{Input: u.Input - prev.Input, Cached: u.Cached - prev.Cached, CacheWrite: u.CacheWrite - prev.CacheWrite, Output: u.Output - prev.Output, Reasoning: u.Reasoning - prev.Reasoning, Total: u.Total - prev.Total}
	return d, d.Valid()
}

// Valid rejects inconsistent or negative token counts.
func (u Usage) Valid() bool {
	return u.Input >= 0 && u.Cached >= 0 && u.CacheWrite >= 0 && u.Output >= 0 && u.Reasoning >= 0 && u.Total >= 0 && u.Cached <= u.Input && u.CacheWrite <= u.Input-u.Cached && u.Reasoning <= u.Output
}

// Rate is USD per million tokens at Standard speed. The default cache write
// rate is the published 30-minute retention rate (an estimate if retention
// differs). Store the applied rate alongside usage to make estimates reproducible.
type Rate struct {
	Input      float64 `json:"input"`
	Cached     float64 `json:"cached_input"`
	CacheWrite float64 `json:"cache_write"`
	Output     float64 `json:"output"`
}

// PriceTable maps model identifiers to API-equivalent rates.
type PriceTable struct {
	Source string          `json:"source"`
	AsOf   string          `json:"as_of"`
	Models map[string]Rate `json:"models"`
}

// LoadPrices reads a workspace override or the embedded default rates.
func LoadPrices(workspace string) (PriceTable, error) {
	raw := defaultPrices
	if workspace != "" {
		b, err := os.ReadFile(filepath.Join(workspace, ".flywheel", "provider-prices.json"))
		if err == nil {
			raw = b
		} else if !os.IsNotExist(err) {
			return PriceTable{}, err
		}
	}
	var t PriceTable
	if err := json.Unmarshal(raw, &t); err != nil {
		return t, err
	}
	for m, r := range t.Models {
		if m == "" || !r.valid() {
			return t, fmt.Errorf("invalid Codex price for model %q", m)
		}
	}
	return t, nil
}

func (r Rate) valid() bool {
	return positive(r.Input) && positive(r.Cached) && positive(r.CacheWrite) && positive(r.Output)
}
func positive(v float64) bool { return v > 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }

// Estimate records the measured usage and applied rate, if known.
type Estimate struct {
	Model     string   `json:"model"`
	Usage     Usage    `json:"usage"`
	Rate      *Rate    `json:"rate,omitempty"`
	USD       *float64 `json:"estimated_usd,omitempty"`
	PriceAsOf string   `json:"price_as_of,omitempty"`
}

// EstimateStandard leaves an unknown price or invalid accounting unknown.
// Non-standard speeds must use their actual rates, not silently use Standard.
func (t PriceTable) EstimateStandard(model string, u Usage) Estimate {
	e := Estimate{Model: model, Usage: u, PriceAsOf: t.AsOf}
	r, ok := t.Models[model]
	if !ok || !u.Valid() || !r.valid() {
		return e
	}
	usd := (float64(u.Input-u.Cached-u.CacheWrite)*r.Input + float64(u.Cached)*r.Cached + float64(u.CacheWrite)*r.CacheWrite + float64(u.Output)*r.Output) / 1e6
	if math.IsInf(usd, 0) || math.IsNaN(usd) {
		return e
	}
	e.Rate = &r
	e.USD = &usd
	return e
}

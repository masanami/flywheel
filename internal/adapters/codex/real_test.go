package codex

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Deliberately opt-in: this test uses the locally authenticated Codex plan and
// performs two tiny inference turns in an isolated temporary directory.
func TestRealCodexStructuredAndResume(t *testing.T) {
	if os.Getenv("FLYWHEEL_CODEX_REAL_TEST") != "1" {
		t.Skip("opt-in authenticated Codex test")
	}
	bin, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prices, err := LoadPrices("")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	schema := json.RawMessage(`{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"],"additionalProperties":false}`)
	run := func(resume string, previous *Usage, prompt string) RunResult {
		t.Helper()
		c, err := Start(bin, dir, nil, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		out, err := c.Run(ctx, RunOptions{ThreadParams: ReadOnlyThreadParams(dir), ResumeID: resume, Prompt: prompt, Schema: schema, Prices: prices, PreviousUsage: previous, BudgetUSD: 2})
		if err != nil {
			t.Fatal(err)
		}
		if out.BudgetExceeded {
			t.Fatal("unexpected budget stop")
		}
		var ans struct {
			Answer string `json:"answer"`
		}
		if err := json.Unmarshal([]byte(out.Text), &ans); err != nil || ans.Answer != "ok" {
			t.Fatalf("invalid structured result: %v", err)
		}
		if out.Usage == nil || !out.Usage.Total.Valid() || out.Usage.Total.Total <= 0 {
			t.Fatal("no token count")
		}
		t.Logf("model=%s total=%d last=%d estimated=%v", out.Thread.Model, out.Usage.Total.Total, out.Usage.Last.Total, out.Estimate != nil && out.Estimate.USD != nil)
		return out
	}
	first := run("", nil, "Reply only with answer=ok as required by the JSON schema. Do not use any tools.")
	second := run(first.Thread.Thread.ID, &first.Usage.Total, "Again reply with answer=ok. Do not use any tools.")
	if second.Thread.Thread.ID != first.Thread.Thread.ID {
		t.Fatal("resume changed thread")
	}
	if second.Usage.Total.Total < first.Usage.Total.Total {
		t.Fatal("resumed cumulative counters decreased")
	}
}

// Exercise a real product schema with conditional constraints, not only the
// small protocol example. This does not inspect or modify a repository.
func TestRealCodexReviewOutput(t *testing.T) {
	if os.Getenv("FLYWHEEL_CODEX_REAL_TEST") != "1" {
		t.Skip("opt-in authenticated Codex test")
	}
	bin, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	schema, err := os.ReadFile("../../flow/assets/files/workflows/schemas/self-review-result.json")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prices, err := LoadPrices("")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := Start(bin, dir, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r, err := c.Run(ctx, RunOptions{ThreadParams: ReadOnlyThreadParams(dir), Prompt: "This is a synthetic schema test, not a repository review. Return clean, self_review complete, codex_review off, summary test, and empty findings, residual_findings and unverified. Do not use tools.", Schema: schema, Prices: prices, BudgetUSD: 2})
	if err != nil {
		t.Fatal(err)
	}
	var obj struct {
		Outcome string `json:"outcome"`
	}
	if err := json.Unmarshal([]byte(r.Text), &obj); err != nil || obj.Outcome != "clean" {
		t.Fatalf("review response invalid: %v", err)
	}
	if r.Estimate == nil || r.Estimate.USD == nil {
		t.Fatal("cost estimate unavailable for default model")
	}
	t.Logf("model=%s estimate=%.4f USD", r.Thread.Model, *r.Estimate.USD)
}

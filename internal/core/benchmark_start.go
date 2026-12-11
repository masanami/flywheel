package core

// このファイルは、ベンチマークを始める・再開する指示の確かめと、進み具合の読み方を持つ（docs/features/benchmark.md「CLI（S1）」）。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// BenchmarkStartConfirmation は、ベンチマークを始めた指示の記録。作業ログは作らないので、評価の場所の started-by.json に残す。
type BenchmarkStartConfirmation struct {
	Method  Verification `json:"method"`
	Actor   string       `json:"actor"`
	Session string       `json:"session,omitempty"`
	Quote   string       `json:"quote,omitempty"`
}

const (
	benchmarkStartedByFile = "started-by.json"
	// benchmarkResumedByFile は再開した指示の記録（1 回 1 行の JSON）。
	benchmarkResumedByFile = "resumed-by.jsonl"
)

// ConfirmBenchmarkStart は、ベンチマークを始める・再開してよい利用者の明示の指示かを確かめる。受けるのは端末での確認と、
// 会話で受けた指示の記録（relayed）だけ。費用を使う操作なので、ほかの経路（対話の欄の印だけ）は受けない。
func ConfirmBenchmarkStart(v Verifier, summary, expected string) (BenchmarkStartConfirmation, error) {
	method := v.Method()
	if method != VerificationTTYConfirm && method != VerificationRelayed {
		return BenchmarkStartConfirmation{}, fmt.Errorf("%w: a benchmark starts or resumes only from a terminal or with --relayed --session --quote", ErrVerificationRejected)
	}
	actor, err := v.Confirm(summary, expected)
	if err != nil {
		return BenchmarkStartConfirmation{}, err
	}
	c := BenchmarkStartConfirmation{Method: method, Actor: actor}
	if method == VerificationRelayed {
		e := v.Evidence()
		if strings.TrimSpace(e.Session) == "" || strings.TrimSpace(e.Quote) == "" {
			return BenchmarkStartConfirmation{}, fmt.Errorf("%w: a relayed start needs the session and the quote", ErrVerificationRejected)
		}
		c.Session, c.Quote = e.Session, e.Quote
	}
	return c, nil
}

// RecordBenchmarkStart は実行 id を始めた指示を評価の場所に残す。
func (s *Store) RecordBenchmarkStart(id string, c BenchmarkStartConfirmation) error {
	place, err := s.BenchmarkWorkspace(id)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(place, benchmarkStartedByFile), append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("%w: record who started %s: %w", ErrStoreError, id, err)
	}
	return nil
}

// RecordBenchmarkResume は実行 id を再開した指示を評価の場所に足す。
func (s *Store) RecordBenchmarkResume(id string, c BenchmarkStartConfirmation) error {
	place, err := s.BenchmarkWorkspace(id)
	if err != nil {
		return err
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(place, benchmarkResumedByFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		_, werr := f.Write(append(data, '\n'))
		err = errors.Join(werr, f.Close())
	}
	if err != nil {
		return fmt.Errorf("%w: record who resumed %s: %w", ErrStoreError, id, err)
	}
	return nil
}

// BenchmarkTrialCount は回す試行の数（フロー × 題材 × 回数）と、その内訳を返す。
func BenchmarkTrialCount(sets BenchmarkSetSource, flows []string, setName string) (total, cases, repeats int, err error) {
	if err := validateBenchmarkFlowNames(flows); err != nil {
		return 0, 0, 0, err
	}
	set, err := loadBenchmarkSet(sets, setName)
	if err != nil {
		return 0, 0, 0, err
	}
	return len(flows) * len(set.Cases) * set.Repeats, len(set.Cases), set.Repeats, nil
}

// BenchmarkFlowProgress はフローごとの終わった試行（通過・未通過）の数と全部の数。
type BenchmarkFlowProgress struct {
	Flow     string
	Finished int
	Total    int
}

// FlowProgress は選んだ順にフローごとの進み具合を返す。Trials を読んだ実行（GetBenchmarkRun）で使う。
func (r *BenchmarkRun) FlowProgress() []BenchmarkFlowProgress {
	out := make([]BenchmarkFlowProgress, len(r.Flows))
	index := map[string]int{}
	for i, f := range r.Flows {
		out[i].Flow, index[f] = f, i
	}
	for _, t := range r.Trials {
		i, ok := index[t.Flow]
		if !ok {
			continue
		}
		out[i].Total++
		if t.Result == BenchmarkTrialPassed || t.Result == BenchmarkTrialFailed {
			out[i].Finished++
		}
	}
	return out
}

// CurrentTrial はいま回している試行（実行中で、始まっていて結果の無いもの）を返す。無ければ nil。
func (r *BenchmarkRun) CurrentTrial() *BenchmarkTrial {
	if r.State != BenchmarkStateRunning {
		return nil
	}
	for i := range r.Trials {
		if r.Trials[i].StartedAt != nil && r.Trials[i].Result == "" {
			return &r.Trials[i]
		}
	}
	return nil
}

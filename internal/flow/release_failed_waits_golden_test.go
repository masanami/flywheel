package flow

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// goldenReleaseFailedWaitsFile は、上げるフロー（merge-to-default）が、検査の失敗の待ち（promotion-failed・linux-ci-failed）で
// 契約の状態の出力に実際に出す requested_action の実物（フローを実際に動かして取る）。
// core の試験（internal/core/release_question_golden_test.go）が同じファイルを読み、反映の段の入力にする。更新は FLYWHEEL_UPDATE_GOLDEN=1。
const goldenReleaseFailedWaitsFile = "testdata/release-failed-waits.json"

// requestedActionRaw は status の出力の requested_action の生の JSON。
func (f *fixture) requestedActionRaw(id string) json.RawMessage {
	f.t.Helper()
	env, out, _ := f.env()
	if code := Status(env, id); code != ExitOK {
		f.t.Fatalf("status exit %d", code)
	}
	var doc struct {
		RequestedAction json.RawMessage `json:"requested_action"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		f.t.Fatal(err)
	}
	return doc.RequestedAction
}

func TestReleaseFailedWaitsGolden(t *testing.T) {
	got := map[string]json.RawMessage{}

	p := newPromotionRun(t, false)
	p.fixer(1, true)
	p.start()
	p.failedWait()
	got["promotion-failed"] = p.f.requestedActionRaw(p.id)

	// やり直す回数（上限 2）を 2 回使い切った後の待ち。「もう一度検査する」の効果が「選ぶと失敗で終わる」旨の印（exhausted）つきで出る。
	r := newPromotionRun(t, false)
	r.start()
	for i := 1; i <= 2; i++ {
		r.failedWait()
		r.answer("rerun")
		r.f.waitState(r.id, "waiting")
		r.f.waitRunnerExit(r.id)
	}
	r.failedWait()
	got["promotion-failed-rerun-exhausted"] = r.f.requestedActionRaw(r.id)

	q := newLinuxCIPromotionRun(t, false)
	q.passGate()
	q.fixer(1, false)
	q.armLinuxCI("failure")
	q.start()
	q.f.waitGate(q.id, "linux-ci-failed")
	got["linux-ci-failed"] = q.f.requestedActionRaw(q.id)

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(got); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("FLYWHEEL_UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(filepath.FromSlash(goldenReleaseFailedWaitsFile), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(filepath.FromSlash(goldenReleaseFailedWaitsFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, buf.Bytes()) {
		t.Errorf("the failed waits of merge-to-default differ from %s (update with FLYWHEEL_UPDATE_GOLDEN=1 and check core's release_question_golden_test.go):\n%s", goldenReleaseFailedWaitsFile, buf.String())
	}
}

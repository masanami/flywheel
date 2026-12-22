package invoker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 上げるフロー（merge-to-default）を実際に動かして取った、検査の失敗の待ちの requested_action
// （internal/flow の TestReleaseFailedWaitsGolden が固定する internal/flow/testdata/release-failed-waits.json）を、契約の読み取りに通す。
// core の試験（internal/core/release_question_golden_test.go）が同じファイルを、反映の段の入力にする。
func TestDecodeContractStatus_ReleaseFailedWaitsFromTheRealFlow(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "flow", "testdata", "release-failed-waits.json"))
	if err != nil {
		t.Fatal(err)
	}
	var waits map[string]json.RawMessage
	if err := json.Unmarshal(raw, &waits); err != nil {
		t.Fatal(err)
	}
	for _, gate := range []string{"promotion-failed", "linux-ci-failed"} {
		t.Run(gate, func(t *testing.T) {
			ra, ok := waits[gate]
			if !ok {
				t.Fatalf("golden has no %q", gate)
			}
			st, ok := decodeContractStatus([]byte(`{"contract_version":1,"run_id":"r","state":"waiting","summary":"s","requested_action":` + string(ra) + `,"artifacts":[],"cost_usd":null}`))
			if !ok {
				t.Fatal("the real wait was not read")
			}
			a := st.RequestedAction
			if a == nil || a.Kind != "answer" || !slices.Equal(a.Options, []string{"fix", "rerun", "abort"}) {
				t.Fatalf("requested_action = %+v", a)
			}
			if !strings.Contains(a.Text, " Detail: ") || !strings.Contains(a.Text, "[gate "+gate+", unit main; choices: fix|rerun|abort]") {
				t.Errorf("text = %q", a.Text)
			}
			if a.RunRecordBasis != (gate == "linux-ci-failed") {
				t.Errorf("run_record_basis = %v for %s", a.RunRecordBasis, gate)
			}
			if a.OwnerText == nil || a.OwnerText.Options["fix"].Label == "" {
				t.Errorf("owner_text = %+v", a.OwnerText)
			}
			if !slices.Equal(a.NoteOptions, []string{"fix"}) {
				t.Errorf("note_options = %v, want [fix]", a.NoteOptions)
			}
		})
	}
}

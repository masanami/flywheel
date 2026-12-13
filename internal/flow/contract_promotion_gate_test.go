package flow

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

func promotionOutput(result, ref string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"result":%q,"verified_ref":%q,"message":"m"}`, result, ref))
}

// 昇格前の検査の最後に終わった実行の、結果と検査したコミットを契約へ写す。取り込みで検査し直している間は、前の実行の記録を出す。
func TestContractPromotionGateCarriesTheLastFinishedRunsRecord(t *testing.T) {
	t.Parallel()
	l := newEvlog(t, "promotion-gate")
	l.start("promotion-gate", 1)
	b, err := json.Marshal(l.doc())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "promotion_gate") {
		t.Errorf("promotion_gate key must be omitted while the step is running: %s", b)
	}
	l.finish(runstate.StepFinished{Step: "promotion-gate", Attempt: 1, Outcome: "pass", Output: promotionOutput("pass", "aaa111")})
	l.goTo("promotion-gate", "promotion-gate")
	l.start("promotion-gate", 2)
	if g := l.doc().PromotionGate; g == nil || g.CommitSHA != "aaa111" {
		t.Fatalf("promotion_gate = %+v, want the finished run's record", g)
	}
	l.finish(runstate.StepFinished{Step: "promotion-gate", Attempt: 2, Outcome: "pass", Output: promotionOutput("pass", "bbb222")})
	b, err = json.Marshal(l.doc())
	if err != nil {
		t.Fatal(err)
	}
	if want := `"promotion_gate":{"attempt":2,"commit_sha":"bbb222","detail":"m","result":"pass"}`; !strings.Contains(string(b), want) {
		t.Errorf("contract JSON lacks %s: %s", want, b)
	}
}

// 最後の実行の出力が読めないときは、前の実行へ遡らない。
func TestContractPromotionGateDoesNotFallBackWhenTheLastIsUnreadable(t *testing.T) {
	t.Parallel()
	l := newEvlog(t, "promotion-gate")
	l.start("promotion-gate", 1)
	l.finish(runstate.StepFinished{Step: "promotion-gate", Attempt: 1, Outcome: "pass", Output: promotionOutput("pass", "aaa111")})
	l.goTo("promotion-gate", "promotion-gate")
	l.start("promotion-gate", 2)
	l.finish(runstate.StepFinished{Step: "promotion-gate", Attempt: 2, Outcome: "error", Output: json.RawMessage(`{"result":"pass"}`)})
	if g := l.doc().PromotionGate; g != nil {
		t.Fatalf("promotion_gate = %+v, want none", g)
	}
}

package core

import (
	"bytes"
	"encoding/json"
)

// observationOutputKeys は、状態の確認の run.output に残す契約の出力の欄。state・summary・requested_action・artifacts と、
// 契約の版・run の識別・費用（契約の出力の識別と費用の欄）。steps は今のステップだけに絞って別に残す。
// graph・definition・flow・facts・quality_gate・linux_ci・promotion_gate は contract_run の列に保存済みなので残さない。
var observationOutputKeys = []string{"contract_version", "run_id", "state", "summary", "requested_action", "artifacts", "cost_usd"}

// slimObservationOutput は、状態の確認で読めた契約の出力の生の JSON（raw）から、observationOutputKeys の欄と今のステップだけを
// 残した JSON を返す。ステップの全履歴は contract_run_step に、図は contract_run.definition_graph に別に保存されている。
// 今のステップは steps のうち終わっていないもの（ended_at が無い・null のもの）の全部で、1 件も無ければ seq が最大の 1 件だけ。
// raw に steps が無い（配列でない・要素が読めない）ときは steps の欄を作らない。
// raw が JSON のオブジェクトとして読めないときは ok=false（呼び出し側は生の出力をそのまま保存する）。
func slimObservationOutput(raw []byte) (string, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return "", false
	}
	kept := make(map[string]json.RawMessage, len(observationOutputKeys)+1)
	for _, k := range observationOutputKeys {
		if v, ok := fields[k]; ok {
			kept[k] = v
		}
	}
	if steps, ok := currentSteps(fields["steps"]); ok {
		kept["steps"] = steps
	}
	b, err := json.Marshal(kept)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// currentSteps は steps の配列から今のステップだけを残した配列を返す。配列として読めない・要素が読めないときは ok=false。
func currentSteps(raw json.RawMessage) (json.RawMessage, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var elems []json.RawMessage
	if err := json.Unmarshal(raw, &elems); err != nil || elems == nil {
		return nil, false
	}
	type stepHead struct {
		Seq     int     `json:"seq"`
		EndedAt *string `json:"ended_at"`
	}
	picked := make([]json.RawMessage, 0, len(elems))
	latest := -1
	var latestSeq int
	for i, e := range elems {
		var h stepHead
		if err := json.Unmarshal(e, &h); err != nil {
			return nil, false
		}
		if h.EndedAt == nil {
			picked = append(picked, e)
		}
		if latest < 0 || h.Seq > latestSeq {
			latest, latestSeq = i, h.Seq
		}
	}
	if len(picked) == 0 && latest >= 0 {
		picked = append(picked, elems[latest])
	}
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, e := range picked {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(e)
	}
	buf.WriteByte(']')
	return json.RawMessage(buf.Bytes()), true
}

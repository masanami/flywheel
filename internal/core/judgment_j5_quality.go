package core

// 完了の検証（J5）の入力に、フローの品質ゲートの記録を、検証する版（PR の head）と照らして載せる（#1520）。
//
// form: cli の接続ツールの委譲では子の報告の本文が届かず、PR の本文が報告の代わりになる。PR の本文の品質ゲートの節は、
// 最初に提出した時点の結果のままで、レビュー対応の後の版の結果を載せない。フローの品質ゲートのステップ（id quality）が
// 回すたびに記録する、版（コミット）・コマンド・結果は、契約の出力の quality_gate として届く（contract_run.quality_gate）。
// 報告ではなく機械の記録なので、「照合の結果」の側に載せ、自己申告より優先して読ませる。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// j5QualityRecord は、検証する委譲の契約の実行（最後の 1 件）が残した、フローの名前と品質ゲートの記録。
type j5QualityRecord struct {
	// Flow は契約の出力の flow（フローの名前）。外部の委譲先など、フローでない実行は空。
	Flow string
	// Gate は品質ゲートの最後の記録。無ければ nil。
	Gate *ContractQualityGate
}

// loadJ5QualityRecord は、課題 cid の検証する委譲の契約の実行の品質ゲートの記録を読む。課題の単位の確かめ（challengeScope）は
// 上げる依頼（reflect）の実行、それ以外は検証するタスク t の契約の実行（loadTaskContractFacts と同じ実行）。無ければ nil。
// 記録が壊れていても検証を止めない（記録が無いものとして扱う）。
func loadJ5QualityRecord(ctx context.Context, tx *sql.Tx, cid int64, t *Task, challengeScope bool) (*j5QualityRecord, error) {
	var flow, raw sql.NullString
	var err error
	if challengeScope {
		err = tx.QueryRowContext(ctx, `SELECT flow, quality_gate FROM contract_run WHERE challenge_id = ? AND kind = ? ORDER BY id DESC LIMIT 1`,
			cid, contractRunKindReflect).Scan(&flow, &raw)
	} else {
		if t == nil {
			return nil, nil
		}
		id := taskIDPtr(t)
		if id == nil {
			return nil, nil
		}
		err = tx.QueryRowContext(ctx, `SELECT flow, quality_gate FROM contract_run WHERE challenge_id = ? AND task_id = ? AND kind = 'task' ORDER BY id DESC LIMIT 1`,
			cid, *id).Scan(&flow, &raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec := &j5QualityRecord{Flow: flow.String}
	if raw.Valid {
		var g ContractQualityGate
		if json.Unmarshal([]byte(raw.String), &g) == nil && g.Result != "" && g.CommitSHA != "" {
			rec.Gate = &g
		}
	}
	return rec, nil
}

// sameCommit は 2 つのコミットの識別が同じか。完全な識別どうしの一致、または一方が 7 桁以上の前方一致。
func sameCommit(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	return len(a) >= 7 && strings.HasPrefix(b, a)
}

// formatQualityGateSection は「照合の結果」に足す、フローの品質ゲートの記録の説明（足す内容が無ければ空）。
// 記録した版と、検証する PR の head（prs の head のコミット）を突き合わせ、満たす・落ちた・走っていない・別の版の結果を、
// 検証役が取り違えない言葉で書く。フローでない委譲先（flow が空で記録も無い）には何も足さない。
func formatQualityGateSection(rec *j5QualityRecord, prs []UpstreamPullRequestChecks) string {
	if rec == nil {
		return ""
	}
	const head = "フローの品質ゲートの記録（フローの実行が記録した機械の記録。報告や PR の本文・コメントの自己申告ではない。この記録は、PR の本文の品質ゲートの節より優先して読む）"
	g := rec.Gate
	if g == nil {
		if rec.Flow == "" {
			return ""
		}
		return head + ":\n品質ゲートのステップ（quality）の結果は、まだ記録されていない（走っていないか、終わっていない）。" +
			"この委譲では品質ゲートが通ったことを、この記録からは確かめられない。"
	}
	var b strings.Builder
	b.WriteString(head + ":\n")
	fmt.Fprintf(&b, "- 結果: %s\n- 品質ゲートを回した版（コミット）: %s\n", g.Result, g.CommitSHA)
	if len(g.Commands) == 0 {
		b.WriteString("- コマンド: なし（回したコマンドの記録が無い）\n")
	}
	for _, c := range g.Commands {
		exit := "不明"
		if c.ExitCode != nil {
			exit = fmt.Sprintf("%d", *c.ExitCode)
		}
		fmt.Fprintf(&b, "- コマンド: %s → %s（終了コード: %s）\n", strings.Join(c.Argv, " "), c.Status, exit)
	}
	heads := make([]string, 0, len(prs))
	matched := false
	for _, pr := range prs {
		if pr.HeadSHA == "" {
			continue
		}
		heads = append(heads, pr.HeadSHA)
		if sameCommit(pr.HeadSHA, g.CommitSHA) {
			matched = true
		}
	}
	switch {
	case len(heads) == 0:
		b.WriteString("- 検証する版との照合: 検証する PR の head のコミットが取れていないため、この記録の版が検証する版か確かめられない。")
	case !matched:
		fmt.Fprintf(&b, "- 検証する版との照合: 記録した版は、検証する PR の head（%s）と一致しない。検証する版では品質ゲートの結果が記録されておらず、"+
			"この結果は検証する版の品質の根拠にならない（検証する版では、品質ゲートは走っていないものとして扱う）。", strings.Join(heads, "、"))
	case g.Result == "pass":
		b.WriteString("- 検証する版との照合: 記録した版は、検証する PR の head と一致する。検証する版で、品質ゲートは通った（品質の条件の根拠にしてよい）。")
	case g.Result == "fail":
		b.WriteString("- 検証する版との照合: 記録した版は、検証する PR の head と一致する。検証する版で、品質ゲートは落ちた（品質の条件は満たされていない）。")
	default:
		b.WriteString("- 検証する版との照合: 記録した版は、検証する PR の head と一致する。ただし、品質ゲートが宣言されていないか走らなかった（" + g.Result + "）ので、検証する版の品質は確かめられていない。")
	}
	return b.String()
}

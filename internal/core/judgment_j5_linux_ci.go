package core

// 完了の検証（J5）の入力に、フローの Linux の CI の記録を、検証する版（PR の head）と照らして載せる（#1536）。
//
// Linux だけで壊れうる変更（画面の見た目・疑似端末・子のプロセス・シグナル・時間・並列化）は、フローがレビュー待ちの前に、
// PR の先頭で Linux の CI を回す。その結果（run の URL・結論・対象のコミット）は、契約の出力の linux_ci として届く
// （contract_run.linux_ci）。報告ではなく機械の記録なので、品質ゲートの記録と同じく「照合の結果」の側に載せる。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// j5LinuxCIRecord は、検証する委譲の契約の実行（最後の 1 件）が残した、Linux の CI の記録と、その実行に Linux の CI のステップがあるか。
type j5LinuxCIRecord struct {
	// HasStep は、その実行のステップの記録に、Linux の CI のステップ（linux-ci）があるか。回さない作りのフロー
	// （ワークスペースの定義が省いた・別の名前で回す・まだそこへ進んでいない）では偽。
	HasStep bool
	// Record は Linux の CI の最後の記録。無ければ nil。
	Record *ContractLinuxCI
}

// loadJ5LinuxCIRecord は、検証するタスク t の契約の実行（loadJ5QualityRecord と同じ実行）の Linux の CI の記録を読む。
// 課題の単位の確かめ・タスクが無いとき・実行が無いときは nil。記録が壊れていても検証を止めない（記録が無いものとして扱う）。
func loadJ5LinuxCIRecord(ctx context.Context, tx *sql.Tx, cid int64, t *Task) (*j5LinuxCIRecord, error) {
	if t == nil {
		return nil, nil
	}
	id := taskIDPtr(t)
	if id == nil {
		return nil, nil
	}
	var rowID int64
	var raw sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT id, linux_ci FROM contract_run WHERE challenge_id = ? AND task_id = ? AND kind = 'task' ORDER BY id DESC LIMIT 1`,
		cid, *id).Scan(&rowID, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec := &j5LinuxCIRecord{}
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM contract_run_step WHERE contract_run_id = ? AND step = 'linux-ci')`, rowID).Scan(&rec.HasStep); err != nil {
		return nil, err
	}
	if raw.Valid {
		var g ContractLinuxCI
		if json.Unmarshal([]byte(raw.String), &g) == nil && g.Outcome != "" && g.CommitSHA != "" {
			rec.Record = &g
		}
	}
	return rec, nil
}

// formatLinuxCISection は「照合の結果」に足す、フローの Linux の CI の記録の説明（足す内容が無ければ空）。
// 記録した版と、検証する PR の head（prs の head のコミット）を突き合わせ、成功・失敗・起動しなかった・Linux 未確認・別の版を、
// 検証役が取り違えない言葉で書く。Linux の CI のステップを持たない実行（回さない作りのフロー・フローでない委譲先）には何も足さない。
func formatLinuxCISection(rec *j5LinuxCIRecord, prs []UpstreamPullRequestChecks) string {
	if rec == nil || !rec.HasStep && rec.Record == nil {
		return ""
	}
	const head = "フローの Linux の CI の記録（Linux だけで壊れうる変更は、フローがレビュー待ちの前に PR の先頭で Linux の CI を回す。フローの実行が記録した機械の記録で、報告や PR の本文・コメントの自己申告ではない）"
	g := rec.Record
	if g == nil {
		return head + ":\nLinux の CI のステップ（linux-ci）はあるが、結果はまだ記録されていない（終わっていないか、結果を返さなかった）。" +
			"検証する版では、Linux の CI は確かめられていない（Linux 未確認）ものとして扱い、問いを「Linux 未確認のまま入れるか」にする。"
	}
	var b strings.Builder
	b.WriteString(head + ":\n")
	fmt.Fprintf(&b, "- 結果: %s\n- Linux の CI の対象にした版（コミット）: %s\n", linuxCIOutcomeLabel(g.Outcome), g.CommitSHA)
	if g.RunURL != "" {
		fmt.Fprintf(&b, "- run: %s（結論: %s）\n", g.RunURL, orDefault(g.Conclusion, "なし"))
	}
	if g.Detail != "" {
		fmt.Fprintf(&b, "- 記録の説明: %s\n", g.Detail)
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
		fmt.Fprintf(&b, "- 検証する版との照合: 記録した版は、検証する PR の head（%s）と一致しない。この結果は検証する版の根拠にならない。検証する版では、Linux の CI は確かめられていない（Linux 未確認）ものとして扱い、問いを「Linux 未確認のまま入れるか」にする。", strings.Join(heads, "、"))
	default:
		b.WriteString("- 検証する版との照合: 記録した版は、検証する PR の head と一致する。")
		switch {
		case g.Outcome == "passed" && g.WorkflowChanged:
			b.WriteString("検証する版で、Linux の CI は成功した。ただし PR が .github/workflows/ を変えていて、run は宛先の定義でなく PR が変えたワークフローの定義で走った。この成功は宛先の定義での成功とは言えず、成功の根拠にしない（Linux 未確認と同じ扱い）。")
		case g.Outcome == "passed":
			b.WriteString("検証する版で、Linux の CI は成功した。")
		case g.Outcome == "not_needed":
			b.WriteString("変更は Linux だけで壊れうるものに当たらないと判定され、Linux の CI は回していない（回す必要が無いという記録で、未確認ではない）。")
		case g.Outcome == "failed" || g.Outcome == "failed_no_log":
			b.WriteString("検証する版で、Linux の CI は落ちた（Linux の条件は満たされていない）。")
		case g.Outcome == "skipped_no_ci":
			b.WriteString("変更は Linux だけで壊れうるものに当たるが、起動できる CI が宛先に無く、Linux では確かめていない（Linux 未確認と同じ扱い）。満たしたものとして扱わない。承認する人が入れるかを決められるよう、問いを「Linux 未確認のまま入れるか」にする。")
		case g.Outcome == "disabled":
			b.WriteString("変更は Linux だけで壊れうるものに当たるが、宛先の宣言が Linux の CI を外していて、回していない。宣言した人の決めなので、これを理由に満たしていない・判断できないにはしない。理由には「宣言で無効」と書く。")
		default:
			b.WriteString("検証する版では、Linux の CI は確かめられていない（Linux 未確認）。満たしたものとして扱わない。承認する人が入れるかを決められるよう、問いを「Linux 未確認のまま入れるか」にし、記録の説明（起動できない・結果が取れない等の理由）を添える。")
		}
	}
	return b.String()
}

func linuxCIOutcomeLabel(outcome string) string {
	switch outcome {
	case "passed":
		return "passed（成功）"
	case "failed":
		return "failed（失敗）"
	case "failed_no_log":
		return "failed_no_log（失敗。失敗ログは取れなかった）"
	case "not_needed":
		return "not_needed（Linux で壊れうる変更に当たらず、起動していない）"
	case "skipped_no_ci":
		return "skipped_no_ci（当たったが、起動できる CI が無く、起動していない）"
	case "disabled":
		return "disabled（当たったが、宣言で外してあり、起動していない）"
	case "unverified":
		return "unverified（Linux 未確認）"
	}
	return outcome
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

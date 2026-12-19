package core

// 完了の検証（J5）の入力に、フローの Linux の CI の記録を、検証する版（PR の head）と突き合わせて載せる（#1536）。
//
// Linux だけで壊れうる変更（画面の見た目・疑似端末・子のプロセス・シグナル・時間）は、フローがレビュー待ちの前に、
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
	// MergedIn は、記録のコミットから衝突の無い取り込みだけで動いた PR の head のコミット（markMergedIn が埋める。無ければ空）。
	// その head の記録として、記録の版を今の head の記録と読む。
	MergedIn map[string]bool
}

// linuxCIHeadReading は、Linux の CI の記録のコミットと PR の今の head の関係。
type linuxCIHeadReading int

const (
	// linuxCIHeadOtherVersion は、別の版（同じコミットでも、衝突の無い取り込みだけで動いたものでもない・比べられない）。
	linuxCIHeadOtherVersion linuxCIHeadReading = iota
	// linuxCIHeadSame は、同じコミット。
	linuxCIHeadSame
	// linuxCIHeadMergedIn は、記録のコミットから、衝突の無い取り込みだけで動いた head。
	linuxCIHeadMergedIn
)

// readLinuxCIRecordedHead は、Linux の CI の記録のコミット recorded を、pr の今の head の記録として読めるかを返す。
// 同じコミットか、recorded から pr の head までが衝突の無い取り込みだけ（classifyContentMove のコンフリクトの解消も他の変更も含まない）なら
// 読める。比較の口が無い・取得に失敗・衝突を直した取り込み・ほかの変更は、別の版。タスクの検証だけに閉じず、課題の単位の確かめも使える。
func readLinuxCIRecordedHead(ctx context.Context, compare UpstreamCompareSource, recorded string, pr UpstreamPullRequestChecks) linuxCIHeadReading {
	if recorded == "" || pr.HeadSHA == "" {
		return linuxCIHeadOtherVersion
	}
	if sameCommit(pr.HeadSHA, recorded) {
		return linuxCIHeadSame
	}
	if compare == nil {
		return linuxCIHeadOtherVersion
	}
	repo, _, ok := parsePullRequestURL(pr.URL)
	if !ok || pr.Base == "" {
		return linuxCIHeadOtherVersion
	}
	if classifyContentMove(ClassifyHeadChange(context.WithoutCancel(ctx), compare, repo, pr.Base, recorded, pr.HeadSHA)) == contentMoveMergeInOnly {
		return linuxCIHeadMergedIn
	}
	return linuxCIHeadOtherVersion
}

// markMergedIn は、記録のコミットと同じでない PR の head のうち、記録のコミットから衝突の無い取り込みだけで動いたものを MergedIn に記録する。
// 記録が無い・先頭と一致するときは比較を呼ばない。r が nil でも何もしない。
func (r *j5LinuxCIRecord) markMergedIn(ctx context.Context, compare UpstreamCompareSource, prs []UpstreamPullRequestChecks) {
	if r == nil || r.Record == nil {
		return
	}
	for _, pr := range prs {
		if pr.HeadSHA != "" && sameCommit(pr.HeadSHA, r.Record.CommitSHA) {
			return // 一致する head がある。比較は要らない
		}
	}
	for _, pr := range prs {
		if readLinuxCIRecordedHead(ctx, compare, r.Record.CommitSHA, pr) == linuxCIHeadMergedIn {
			if r.MergedIn == nil {
				r.MergedIn = map[string]bool{}
			}
			r.MergedIn[pr.HeadSHA] = true
		}
	}
}

// loadJ5LinuxCIRecord は、検証するタスク t の契約の実行（loadJ5QualityRecord と同じ実行）の Linux の CI の記録を読む。
// 課題の単位の確かめ（challengeUnit。t は nil）では、その課題の上げる依頼（契約の実行の kind が reflect）の最後の 1 件の記録を読む
// （ci-wait-once-before-main: 上げるフローも main に入れる前に Linux の CI を回し、linux_ci を残す。作業の検証と同じ規則で扱う）。
// どちらでもないとき・実行が無いときは nil。記録が壊れていても検証を止めない（記録が無いものとして扱う）。
func loadJ5LinuxCIRecord(ctx context.Context, tx *sql.Tx, cid int64, t *Task, challengeUnit bool) (*j5LinuxCIRecord, error) {
	var rowID int64
	var raw sql.NullString
	var err error
	switch {
	case t != nil:
		id := taskIDPtr(t)
		if id == nil {
			return nil, nil
		}
		err = tx.QueryRowContext(ctx, `SELECT id, linux_ci FROM contract_run WHERE challenge_id = ? AND task_id = ? AND kind = 'task' ORDER BY id DESC LIMIT 1`,
			cid, *id).Scan(&rowID, &raw)
	case challengeUnit:
		err = tx.QueryRowContext(ctx, `SELECT id, linux_ci FROM contract_run WHERE challenge_id = ? AND kind = 'reflect' ORDER BY id DESC LIMIT 1`,
			cid).Scan(&rowID, &raw)
	default:
		return nil, nil
	}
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
	fmt.Fprintf(&b, "- 結果: %s\n- Linux の CI の対象にした版（コミット）: %s\n", linuxCIOutcomeLabel(g), g.CommitSHA)
	if g.RunURL != "" {
		fmt.Fprintf(&b, "- run: %s（結論: %s）\n", g.RunURL, orDefault(g.Conclusion, "なし"))
	}
	if g.Detail != "" {
		fmt.Fprintf(&b, "- 記録の説明: %s\n", g.Detail)
	}
	heads := make([]string, 0, len(prs))
	matched, mergedIn := false, ""
	for _, pr := range prs {
		if pr.HeadSHA == "" {
			continue
		}
		heads = append(heads, pr.HeadSHA)
		if sameCommit(pr.HeadSHA, g.CommitSHA) {
			matched = true
		} else if rec.MergedIn[pr.HeadSHA] && mergedIn == "" {
			mergedIn = pr.HeadSHA
		}
	}
	switch {
	case len(heads) == 0:
		b.WriteString("- 検証する版との照合: 検証する PR の head のコミットが取れていないため、この記録の版が検証する版か確かめられない。")
	case !matched && mergedIn != "":
		fmt.Fprintf(&b, "- 検証する版との照合: 記録した版（%s）から検証する PR の head（%s）までは、衝突の無い取り込みだけなので、今の head の記録として読む。", g.CommitSHA, mergedIn)
		b.WriteString(linuxCIVerdict(g))
	case !matched:
		fmt.Fprintf(&b, "- 検証する版との照合: 記録した版は、検証する PR の head（%s）と一致しない。この結果は検証する版の根拠にならない。検証する版では、Linux の CI は確かめられていない（Linux 未確認）ものとして扱い、問いを「Linux 未確認のまま入れるか」にする。", strings.Join(heads, "、"))
	default:
		b.WriteString("- 検証する版との照合: 記録した版は、検証する PR の head と一致する。")
		b.WriteString(linuxCIVerdict(g))
	}
	return b.String()
}

// linuxCIVerdict は、head と一致した記録の読み方（検証役が取り違えない言葉）。落ちた（failed）は満たしていない、
// 確かめていない・根拠にできない・人に確かめるものは判断できない（問いは書いたとおりにする）、成功・要らない・宣言で無効は問いにしない。
func linuxCIVerdict(g *ContractLinuxCI) string {
	switch g.Outcome {
	case "failed":
		return "検証する版で、Linux の CI は落ちた（Linux の条件は満たされていない）。"
	case "failed_no_log":
		return "検証する版で、Linux の CI は落ちたが、失敗ログが取れていない（原因を確かめられない）。差し戻しても、フローは同じ版の Linux の CI を回し直さないので、" +
			"差し戻しでは直らない。満たしているを選ばず、判断できないを選び、問いを「Linux の CI が落ちたが、ログが取れない。このまま入れるか、回し直すか」にする。"
	}
	var b strings.Builder
	switch g.Outcome {
	case "passed":
		if g.WorkflowChanged {
			b.WriteString("run の結論は success だが、PR が .github/workflows/ を変えていて、run は宛先でなく PR が変えたワークフローの定義で走った。" +
				"宛先の定義での成功とは言えず、成功の根拠にしない（Linux 未確認と同じ扱い）。承認する人が入れるかを決められるよう、問いを「Linux 未確認のまま入れるか」にする。")
		} else if g.DeclarationChanged {
			b.WriteString("run の結論は success。")
		} else {
			b.WriteString("検証する版で、Linux の CI は成功した。")
		}
	case "not_needed":
		b.WriteString("変更は Linux だけで壊れうるものに当たらないと判定され、Linux の CI は回していない（回す必要が無いという記録で、未確認ではない）。")
	case "skipped_no_ci":
		b.WriteString("変更は Linux だけで壊れうるものに当たるが、起動できる CI が宛先に無く、Linux では確かめていない（Linux 未確認と同じ扱い）。満たしたものとして扱わない。承認する人が入れるかを決められるよう、問いを「Linux 未確認のまま入れるか」にする。")
	case "disabled":
		b.WriteString("変更は Linux だけで壊れうるものに当たるが、宛先の宣言が Linux の CI を外していて、回していない。")
		if !g.DeclarationChanged {
			b.WriteString("宣言した人の決めなので、これを理由に満たしていない・判断できないにはしない。理由には「宣言で無効」と書く。")
		}
	default:
		b.WriteString("検証する版では、Linux の CI は確かめられていない（Linux 未確認）。満たしたものとして扱わない。承認する人が入れるかを決められるよう、問いを「Linux 未確認のまま入れるか」にし、記録の説明（起動できない・結果が取れない等の理由）を添える。")
	}
	if g.DeclarationChanged {
		b.WriteString("さらに、PR が宣言 .claude-harness/linux-ci.json を変えている（宣言の変更を含む。人に確かめる）。判定は宛先の版の宣言で行ったが、" +
			"この PR が入ると以後の Linux の確認の規則が変わる。満たしているを選ばず、判断できないを選び、問いを「Linux の確認の規則を変える宣言の変更を、このまま入れるか」にする。")
	}
	return b.String()
}

func linuxCIOutcomeLabel(g *ContractLinuxCI) string {
	switch g.Outcome {
	case "passed":
		if g.WorkflowChanged {
			return "passed（run の結論は success。ただし PR が変えたワークフローの定義で走った。成功の根拠にしない）"
		}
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
	return g.Outcome
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

package core

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// 計画で使うフローの選択（`flywheel settings set --flow`。docs/features/plan-flow-selection.md）。
//
// 選択の正本は connectors.json の form: flow の委譲先の操作の `plan` キー（false が「新しい計画の候補にしない」）。
// ここは、選ぶ単位をフロー（操作ではなく）として、候補を決め、書き換えを組み立て、検査して書く。許可した変更は
// 「操作への `"plan": false` の付与と plan キーの除去」と「選んだフローの操作が無いときの末尾への追記」だけで、
// 外したフローの操作は消さない（承認済みの計画・未着手のタスクが、その操作で始められるようにするため）。
// 古い名前の対応は internal/flow が持つ表を `flow list` の renamed_from で受け取り、core は表を持たない。

// ActivityActionPlanFlowsEdit は計画で使うフローの選択を変えたときの作業ログ（entity=connectors）の action。
const ActivityActionPlanFlowsEdit = "plan_flows_edit"

// 標準の実装と重い実装の内部の名前（候補に宣言の操作が無くても並べる 2 つ）。
const (
	planFlowStandard = "impl"
	planFlowHeavy    = "impl-heavy"
)

// PlanFlowsInput は PlanFlowSelection・SetPlanFlows の入力。
type PlanFlowsInput struct {
	// Flows は選択の全体（フローの内部の名前。古い名前も受ける）。差分の足し引きではない。
	Flows []string
	// Reader は flow list を起動する口（候補と古い名前の対応を読む）。必須。
	Reader FlowReadClient
	// Contract はフローの定義の確かめを起動する口（新しく選ぶフローの検査）。必須。
	Contract ContractClient
	// ExpectedVersion は計画の時点の宣言の版（PlanFlowsPlan.Version）。空でなければ、いまの中身と違うとき書かずに ErrConflict。
	ExpectedVersion string
}

// PlanFlowCandidate は選べるフロー 1 つ。
type PlanFlowCandidate struct {
	// Name は内部の名前（いまの名前）。DisplayName は表示名。
	Name        string
	DisplayName string
	// Selected はいま選択中か（どれかの form: flow の委譲先に、計画の候補の操作がある）。
	Selected bool
	// Problem は、定義を使えない理由（使えるなら空）。選択中のものが使えないときも候補に並べる。
	Problem string
}

// PlanFlowsPlan は書く前の確かめを通った、選択の変更の内容。何も書かない。
type PlanFlowsPlan struct {
	// Before・After は変更の前後の選択（内部の名前。候補の並びの順）。
	Before []string
	After  []string
	// Candidates は選べるフロー（標準の実装・重い実装・自作・宣言の操作が指すもの）。
	Candidates []PlanFlowCandidate
	// Notices は選ぶ時点で知らせること（固定・重い実装を外す影響・いつから効くか・選択中の壊れたフロー）。
	Notices []string
	// Mismatches は、委譲先によって選択が食い違っているときの、委譲先ごとの選択（読みやすい 1 行ずつ）。
	Mismatches []string
	// BeforeByConnector は、委譲先ごとの変更前の選択（作業ログに残す）。
	BeforeByConnector map[string][]string
	// Connectors は書き換える form: flow の委譲先の ID。
	Connectors []string
	// Changed は宣言を書き換えるか。false なら何も書かない。
	Changed bool
	// Version は確かめたときの宣言（connectors.json）の版。
	Version string
}

// PlanFlowsResult は SetPlanFlows の結果。
type PlanFlowsResult struct {
	Before  []string
	After   []string
	Notices []string
	// Changed は書き換えたか。
	Changed bool
	// Version は書いた後の版（書かなければ読んだ版）。
	Version string
	// Commit はワークスペースの Git へのコミットの結果。失敗しても書き込みは戻さない。
	Commit BackupResult
}

// PlanFlowDisplayName は選択の画面・要約に出すフローの表示名（標準の実装・重い実装は決まった言い方）。
func planFlowDisplayName(name string, e *FlowListEntry) string {
	switch name {
	case planFlowStandard:
		return "標準の実装"
	case planFlowHeavy:
		return "重い実装"
	}
	if e != nil && e.DisplayName != "" {
		return e.DisplayName
	}
	return name
}

// planFlowIndex は flow list から作る、名前の対応と行の引き。
type planFlowIndex struct {
	rows  map[string]*FlowListEntry
	order []string
	canon map[string]string
}

func newPlanFlowIndex(entries []FlowListEntry) *planFlowIndex {
	ix := &planFlowIndex{rows: map[string]*FlowListEntry{}, canon: map[string]string{}}
	for i := range entries {
		e := &entries[i]
		ix.rows[e.Name] = e
		ix.order = append(ix.order, e.Name)
		ix.canon[e.Name] = e.Name
	}
	// 古い名前は、同じ名前の行（自作の定義）が無いときだけ、いまの名前へ読み替える。
	for i := range entries {
		for _, old := range entries[i].RenamedFrom {
			if _, own := ix.rows[old]; !own {
				ix.canon[old] = entries[i].Name
			}
		}
	}
	return ix
}

func (ix *planFlowIndex) canonical(name string) string {
	if n, ok := ix.canon[name]; ok {
		return n
	}
	return name
}

// planFlowProblemFor は、name を始めるときに実際に動く定義（flow list の runs_as。主の AI に合わせた読み替え先）も含めた、使えない理由。
func planFlowProblemFor(ix *planFlowIndex, name string) string {
	e := ix.rows[name]
	if p := planFlowProblem(e); p != "" {
		return p
	}
	if e != nil && e.RunsAs != "" && e.RunsAs != name {
		if r, ok := ix.rows[e.RunsAs]; ok {
			return planFlowProblem(r)
		}
	}
	return ""
}

// problem は、行 e の定義を使えない理由（使える・検査を行えなかったときは空。行が無ければ「定義がありません」）。
func planFlowProblem(e *FlowListEntry) string {
	if e == nil {
		return "定義がありません（消えたか、名前が違います）"
	}
	if e.OK || e.UncheckedReason != nil {
		return ""
	}
	var parts []string
	for _, p := range e.Problems {
		parts = append(parts, p.Message)
	}
	if len(parts) == 0 {
		return "定義の検査を通りません"
	}
	return "定義の検査を通りません: " + strings.Join(parts, " / ")
}

// readPlanFlowEntries は flow list を読む（書き込みのトランザクションの外で行う）。
func (s *Store) readPlanFlowEntries(ctx context.Context, client FlowReadClient) ([]FlowListEntry, error) {
	if client == nil {
		return nil, fmt.Errorf("%w: フローの一覧を読む口がありません", ErrValidation)
	}
	t := s.FlowReadTarget()
	command, err := t.command("list")
	if err != nil {
		return nil, err
	}
	out, err := client.ListFlows(ctx, t.input(command))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFlowReadFailed, err)
	}
	if out.Result != RunResultSucceeded {
		return nil, fmt.Errorf("%w: flow list %s: %s", ErrFlowReadFailed, out.Result, out.ErrorSummary)
	}
	return out.Flows, nil
}

// PlanFlowSelection は選択の変更を、書かずに確かめる。0 個（空の名前を含む）・候補に無い名前・新しく選ぶフローの定義が
// 検査を通らない（検査できない）・form: flow の委譲先が無い・書いた後の宣言が検査を通らないは ErrValidation。いまの宣言が
// 読めなければ ErrConfigNotFound か ErrConfigInvalid。何も書かない。
func (s *Store) PlanFlowSelection(ctx context.Context, in PlanFlowsInput) (*PlanFlowsPlan, error) {
	p, _, err := s.preparePlanFlows(ctx, in)
	return p, err
}

// preparePlanFlows は PlanFlowSelection の本体。flow list の結果（書く時に同じ値で組み立て直す）も返す。
func (s *Store) preparePlanFlows(ctx context.Context, in PlanFlowsInput) (*PlanFlowsPlan, []FlowListEntry, error) {
	if in.Contract == nil {
		return nil, nil, fmt.Errorf("%w: フローの検査の口がありません", ErrValidation)
	}
	data, decl, err := readConnectorsFileChecked(s.Workspace())
	if err != nil {
		return nil, nil, err
	}
	entries, err := s.readPlanFlowEntries(ctx, in.Reader)
	if err != nil {
		return nil, nil, err
	}
	plan, _, newFlows, err := evalPlanFlows(data, decl, entries, in.Flows)
	if err != nil {
		return nil, nil, err
	}
	// フローの定義の検査は外部のプロセスを起動する。書き込みのトランザクションの外で行う。選択中のフローは検査しない
	// （後から壊れていても、ほかのフローの足し引きを妨げない）。
	for _, name := range newFlows {
		if err := s.checkOperationFlow(ctx, in.Contract, name); err != nil {
			return nil, nil, err
		}
	}
	return plan, entries, nil
}

// SetPlanFlows は選択を書く。form: flow の委譲先のすべてに同じ選択を書き、作業ログに前後の選択（本人確認が relayed なら
// 会話の識別と発言の要旨も）を残し、connectors.json だけをワークスペースの Git にコミットする（push しない）。
// 本人確認は settings のほかの欄と同じ（SettingsAttestationTarget）。画面の経路の本人確認は受けない。確かめは
// PlanFlowSelection と同じで、書く前に版を照らし（違えば ErrConflict）、書いた後の宣言を読み込みと同じ検査に通す。
// 選択が変わらないときは何も書かず、作業ログも残さない。コミットできなくても書いた宣言は戻さず、Commit に出る。
func (s *Store) SetPlanFlows(ctx context.Context, git WorkspaceGit, in PlanFlowsInput, att Attestation) (*PlanFlowsResult, error) {
	if !attestationPermits(att, SettingsAttestationTarget, actionSettingsEdit) || att.channel == ChannelUI {
		return nil, ErrVerificationRejected
	}
	path := connectorsFilePath(s.Workspace())
	// シンボリックリンクは、リンクを普通のファイルに置き換えず、指す先を書き換える。
	if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrConfigInvalid, connectorsFileName, err)
		}
		path = resolved
	}

	// フローの検査は書き込みのトランザクションの外で 1 回だけ行う（検査の間にストアの書き込みの鍵を持たない）。
	plan, entries, err := s.preparePlanFlows(ctx, in)
	if err != nil {
		return nil, err
	}
	if in.ExpectedVersion != "" && in.ExpectedVersion != plan.Version {
		return nil, ErrConflict
	}

	out := &PlanFlowsResult{Before: plan.Before, After: plan.After, Notices: plan.Notices, Version: plan.Version, Commit: BackupResult{Outcome: BackupUnchanged}}
	var restore func() error
	err = s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, actionSettingsEdit, ""); err != nil {
			return err
		}
		data, decl, err := readConnectorsFileChecked(s.Workspace())
		if err != nil {
			return err
		}
		if settingsVersion(data, true) != plan.Version {
			return ErrConflict
		}
		p, next, _, err := evalPlanFlows(data, decl, entries, in.Flows)
		if err != nil {
			return err
		}
		if !p.Changed {
			return nil
		}
		before := map[string]any{"flows": p.Before, "connectors": p.BeforeByConnector}
		after := map[string]any{"flows": p.After}
		att.addRelayTo(after)
		if err := rec.record("connectors", connectorsActivityEntityID, ActivityActionPlanFlowsEdit, before, after); err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
		if err := replaceFile(path, next, mode); err != nil {
			return fmt.Errorf("%w: write %s: %w", ErrStoreError, connectorsFileName, err)
		}
		restore = func() error { return replaceFile(path, data, mode) }
		out.Changed = true
		out.Version = settingsVersion(next, true)
		return nil
	})
	if err != nil {
		if restore != nil {
			err = errors.Join(err, restore())
		}
		return nil, err
	}
	if out.Changed {
		// 書き込みは済んでいるので、呼び出し元の打ち切りでコミットを止めない。
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), connectorsCommitTimeout)
		defer cancel()
		out.Commit = commitSettingsFile(cctx, git, s.Workspace(), path, "chore(flywheel): settings flows "+strings.Join(out.After, " "))
	}
	return out, nil
}

// planFlowRequested は渡された名前を、いまの名前にして重複をまとめる。空の名前・0 個は ErrValidation。
func planFlowRequested(ix *planFlowIndex, names []string) ([]string, error) {
	var out []string
	for _, n := range names {
		if strings.TrimSpace(n) == "" {
			return nil, fmt.Errorf("%w: --flow の値が空です（フローの内部の名前を指定してください）", ErrValidation)
		}
		c := ix.canonical(n)
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: 使うフローを 1 つ以上選んでください（1 つも選ばない設定は保存できません）", ErrValidation)
	}
	return out, nil
}

// evalPlanFlows は宣言 data（解釈した decl）・flow list の entries・求める選択 requested から、変更の内容と、書いた後の
// 中身 next を組み立てる（書かない。フローの定義の検査も含まない）。newFlows は、いま選択中でなく新しく選ぶフロー
// （定義の検査を求めるもの）。
func evalPlanFlows(data []byte, decl *ConnectorsDeclaration, entries []FlowListEntry, requested []string) (plan *PlanFlowsPlan, next []byte, newFlows []string, err error) {
	ix := newPlanFlowIndex(entries)
	var flowConns []*Connector
	for i := range decl.Connectors {
		if decl.Connectors[i].Form == ConnectorFormFlow {
			flowConns = append(flowConns, &decl.Connectors[i])
		}
	}
	if len(flowConns) == 0 {
		return nil, nil, nil, fmt.Errorf("%w: form: flow の委譲先が宣言にありません（使うフローの選択は、フローで動く委譲先にだけ書けます）", ErrValidation)
	}

	// 委譲先ごと・全体の、いまの選択。
	perConn := make([]map[string]bool, len(flowConns))
	selectedNow := map[string]bool{}
	for i, c := range flowConns {
		perConn[i] = map[string]bool{}
		for _, op := range c.Operations {
			if op.IsPlanCandidate() {
				f := ix.canonical(op.Flow)
				perConn[i][f] = true
				selectedNow[f] = true
			}
		}
	}

	// 候補: 標準の実装・重い実装、検査を通る自作の実装用のフロー、宣言の操作がすでに指しているフロー。
	var names []string
	add := func(n string) {
		if validFlowOperationName(n) && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	add(planFlowStandard)
	add(planFlowHeavy)
	for _, n := range ix.order {
		e := ix.rows[n]
		custom := e.Kind != flowKindBuiltin
		implPurpose := e.Purpose == nil || *e.Purpose == "implement"
		if custom && e.OK && e.Readable && implPurpose {
			add(n)
		}
	}
	for _, c := range flowConns {
		for _, op := range c.Operations {
			add(ix.canonical(op.Flow))
		}
	}
	cands := make([]PlanFlowCandidate, 0, len(names))
	for _, n := range names {
		e := ix.rows[n]
		cands = append(cands, PlanFlowCandidate{Name: n, DisplayName: planFlowDisplayName(n, e), Selected: selectedNow[n], Problem: planFlowProblemFor(ix, n)})
	}
	candidate := func(n string) *PlanFlowCandidate {
		for i := range cands {
			if cands[i].Name == n {
				return &cands[i]
			}
		}
		return nil
	}

	want, err := planFlowRequested(ix, requested)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, f := range want {
		if candidate(f) == nil {
			var avail []string
			for _, c := range cands {
				avail = append(avail, c.Name)
			}
			return nil, nil, nil, fmt.Errorf("%w: フロー %q は選べません（選べるのは %s。既定ブランチへ入れるフロー・仕様の下書き用のフロー・検査を通らない自作のフローは選べません）", ErrValidation, f, strings.Join(avail, "・"))
		}
		if !selectedNow[f] {
			newFlows = append(newFlows, f)
		}
	}
	wantSet := map[string]bool{}
	for _, f := range want {
		wantSet[f] = true
	}

	// 書き換え。
	next, err = rewritePlanFlows(data, flowConns, ix, wantSet, want)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: connectors.json を書き換えられません: %w", ErrValidation, err)
	}
	got, err := checkConnectorsDeclaration(next)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: 書いた後の connectors.json が検査を通りません: %w", ErrValidation, err)
	}
	for _, c := range got.Connectors {
		if c.Form != ConnectorFormFlow {
			continue
		}
		have := map[string]bool{}
		for _, op := range c.Operations {
			if op.IsPlanCandidate() {
				have[ix.canonical(op.Flow)] = true
			}
		}
		if len(have) != len(wantSet) {
			return nil, nil, nil, fmt.Errorf("%w: 書いた後の委譲先 %q の選択が、求めた選択と合いません", ErrValidation, c.ID)
		}
		for f := range wantSet {
			if !have[f] {
				return nil, nil, nil, fmt.Errorf("%w: 書いた後の委譲先 %q の選択が、求めた選択と合いません", ErrValidation, c.ID)
			}
		}
	}

	plan = &PlanFlowsPlan{Candidates: cands, Version: settingsVersion(data, true), Changed: !bytes.Equal(data, next)}
	for i := range cands {
		if selectedNow[cands[i].Name] {
			plan.Before = append(plan.Before, cands[i].Name)
		}
		if wantSet[cands[i].Name] {
			plan.After = append(plan.After, cands[i].Name)
		}
	}
	for _, c := range flowConns {
		plan.Connectors = append(plan.Connectors, c.ID)
	}
	plan.BeforeByConnector = map[string][]string{}
	for i, c := range flowConns {
		sel := []string{}
		for _, cd := range cands {
			if perConn[i][cd.Name] {
				sel = append(sel, cd.Name)
			}
		}
		plan.BeforeByConnector[c.ID] = sel
	}
	plan.Mismatches = planFlowMismatches(flowConns, perConn, cands)
	plan.Notices = planFlowNotices(plan, cands)
	return plan, next, newFlows, nil
}

// planFlowMismatches は、委譲先によって選択が食い違っているときの、委譲先ごとの選択の行。そろっていれば nil。
func planFlowMismatches(conns []*Connector, perConn []map[string]bool, cands []PlanFlowCandidate) []string {
	same := true
	for i := 1; i < len(perConn); i++ {
		if len(perConn[i]) != len(perConn[0]) {
			same = false
			break
		}
		for f := range perConn[i] {
			if !perConn[0][f] {
				same = false
			}
		}
	}
	if same {
		return nil
	}
	var lines []string
	for i, c := range conns {
		var shown []string
		for _, cd := range cands {
			if perConn[i][cd.Name] {
				shown = append(shown, "「"+cd.DisplayName+"」")
			}
		}
		lines = append(lines, fmt.Sprintf("委譲先 %s: %s", c.ID, strings.Join(shown, "・")))
	}
	return lines
}

// planFlowNotices は選ぶ時点で知らせること（仕様の「選ぶ時点で知らせること」）。
func planFlowNotices(p *PlanFlowsPlan, cands []PlanFlowCandidate) []string {
	display := func(n string) string {
		for _, c := range cands {
			if c.Name == n {
				return c.DisplayName
			}
		}
		return n
	}
	var notes []string
	if len(p.After) == 1 {
		notes = append(notes, fmt.Sprintf("これから計画する作業は、すべて『%s』で進みます。", display(p.After[0])))
	}
	if slices.Contains(p.Before, planFlowHeavy) && !slices.Contains(p.After, planFlowHeavy) {
		alt := "選んだフローで進みます。"
		if slices.Contains(p.After, planFlowStandard) {
			alt = "標準の実装で進みます。"
		}
		notes = append(notes, "データの形式の変更や承認の扱いに触る作業も、重い実装では進みません。"+alt)
	}
	if p.Changed {
		notes = append(notes, "次に作る計画から効きます。承認待ち・承認済みの計画と、動いている作業は変わりません。")
	}
	for _, c := range cands {
		if c.Selected && c.Problem != "" {
			notes = append(notes, fmt.Sprintf("選択中のフロー『%s』は使えません（%s）。このフローになった作業（外しても、承認済みの計画の作業）は、定義が直るまで始まりません。", c.DisplayName, c.Problem))
		}
	}
	if len(p.Mismatches) > 0 {
		notes = append(notes, "委譲先によって選択が食い違っています。保存すると、すべての委譲先が新しい選択にそろいます。")
	}
	return notes
}

type planFlowPatch struct {
	start, end int
	text       string
}

// rewritePlanFlows は data の form: flow の委譲先ごとに、求める選択 wantSet（並びは want）に合わせて書き換えた中身を返す。
// 選ばないフローの操作には `"plan": false` を付け（付いていれば触らない）、新しく選ぶフロー（その委譲先で選択中でない）の
// 操作があればすべてから plan を外し、無ければ末尾に足す。その委譲先ですでに選択中のフローの操作・form: flow でない
// 委譲先・関係のない部分は変えない。
func rewritePlanFlows(data []byte, conns []*Connector, ix *planFlowIndex, wantSet map[string]bool, want []string) ([]byte, error) {
	var patches []planFlowPatch
	type pendingAppend struct {
		connector string
		members   []opMember
	}
	var appends []pendingAppend
	for _, c := range conns {
		spans, err := connectorOperationSpans(data, c.ID)
		if err != nil {
			return nil, err
		}
		if len(spans) != len(c.Operations) {
			return nil, fmt.Errorf("委譲先 %q の操作の数が読み取りと合いません", c.ID)
		}
		selectedHere := map[string]bool{}
		hasOp := map[string]bool{}
		usedIDs := map[string]bool{}
		for _, op := range c.Operations {
			usedIDs[op.ID] = true
			f := ix.canonical(op.Flow)
			hasOp[f] = true
			if op.IsPlanCandidate() {
				selectedHere[f] = true
			}
		}
		for i, op := range c.Operations {
			f := ix.canonical(op.Flow)
			text := data[spans[i].start:spans[i].end]
			switch {
			case !wantSet[f]:
				if op.IsPlanCandidate() {
					out, err := setTopLevelJSONValues(text, []jsonEdit{{key: "plan", value: "false"}})
					if err != nil {
						return nil, err
					}
					patches = append(patches, planFlowPatch{spans[i].start, spans[i].end, string(out)})
				}
			case !selectedHere[f]:
				// その委譲先でこれから選ぶフロー。操作はすべて plan: false なので、印を外す。
				out, err := removeTopLevelJSONKey(text, "plan")
				if err != nil {
					return nil, err
				}
				patches = append(patches, planFlowPatch{spans[i].start, spans[i].end, string(out)})
			}
		}
		for _, f := range want {
			if selectedHere[f] || hasOp[f] {
				continue
			}
			id := planFlowFreeOperationID(usedIDs, f)
			usedIDs[id] = true
			members := []opMember{{"id", jsonString(id)}, {"flow", jsonString(f)}}
			attrs, err := planFlowTemplateAttrs(data, c, spans, ix)
			if err != nil {
				return nil, err
			}
			members = append(members, attrs...)
			appends = append(appends, pendingAppend{c.ID, members})
		}
	}
	slices.SortFunc(patches, func(a, b planFlowPatch) int { return b.start - a.start })
	out := slices.Clone(data)
	for _, p := range patches {
		out = slices.Concat(out[:p.start], []byte(p.text), out[p.end:])
	}
	for _, a := range appends {
		var err error
		if out, err = appendConnectorOperationMembers(out, a.connector, a.members); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// planFlowFreeOperationID は足す操作の ID（フローの内部の名前。同じ委譲先で使われていれば、後ろに -2・-3… と空いた番号を付ける）。
func planFlowFreeOperationID(used map[string]bool, flow string) string {
	id := flow
	for n := 2; used[id]; n++ {
		id = fmt.Sprintf("%s-%d", flow, n)
	}
	return id
}

// planFlowTemplateAttrs は足す操作の interactive・counterpart・child_may_decide・artifacts。同じ委譲先で標準の実装を指す
// 最初の操作（無ければ最初の操作）に書いてあるものを、書いてあるとおりに写す（省略は、省略のまま写して同じ既定になる）。
// 操作が 1 つも無い委譲先は、interactive を false・child_may_decide を true・artifacts を "pr" にし、counterpart は書かない。
func planFlowTemplateAttrs(data []byte, c *Connector, spans []jsonSpan, ix *planFlowIndex) ([]opMember, error) {
	// 足した操作（spans に対応しない末尾）は見ない。
	n := len(spans)
	if n == 0 {
		return []opMember{{"interactive", "false"}, {"child_may_decide", "true"}, {"artifacts", `"pr"`}}, nil
	}
	pick := 0
	for i := 0; i < n; i++ {
		if ix.canonical(c.Operations[i].Flow) == planFlowStandard {
			pick = i
			break
		}
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data[spans[pick].start:spans[pick].end], &raw); err != nil {
		return nil, err
	}
	var out []opMember
	for _, k := range []string{"interactive", "counterpart", "child_may_decide", "artifacts"} {
		if v, ok := raw[k]; ok {
			out = append(out, opMember{k, strings.TrimSpace(string(v))})
		}
	}
	return out, nil
}

// connectorOperationSpans は data の ID が connectorID の委譲先の operations の要素ごとの範囲（data の先頭からの位置）。
// operations が無ければ空。
func connectorOperationSpans(data []byte, connectorID string) ([]jsonSpan, error) {
	top, err := jsonObjectValueSpans(data)
	if err != nil {
		return nil, err
	}
	connsSpan, ok, err := onlySpan(top, "connectors", 0)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("connectors がありません")
	}
	elems, err := jsonArrayElementSpans(data[connsSpan.start:connsSpan.end])
	if err != nil {
		return nil, err
	}
	for _, e := range elems {
		cs := jsonSpan{connsSpan.start + e.start, connsSpan.start + e.end}
		members, err := jsonObjectValueSpans(data[cs.start:cs.end])
		if err != nil {
			return nil, err
		}
		idSpan, ok, err := onlySpan(members, "id", cs.start)
		if err != nil {
			return nil, err
		}
		var id string
		if !ok || json.Unmarshal(data[idSpan.start:idSpan.end], &id) != nil || id != connectorID {
			continue
		}
		opsSpan, has, err := onlySpan(members, "operations", cs.start)
		if err != nil {
			return nil, err
		}
		if !has {
			return nil, nil
		}
		ops, err := jsonArrayElementSpans(data[opsSpan.start:opsSpan.end])
		if err != nil {
			return nil, err
		}
		out := make([]jsonSpan, len(ops))
		for i, o := range ops {
			out[i] = jsonSpan{opsSpan.start + o.start, opsSpan.start + o.end}
		}
		return out, nil
	}
	return nil, fmt.Errorf("委譲先 %q が connectors.json にありません", connectorID)
}

// removeTopLevelJSONKey は data（JSON のオブジェクト）の最上位のキー key のメンバーを、前後の区切りごと取り除く。
// ほかのバイトは変えない。キーが無ければ data のまま。
func removeTopLevelJSONKey(data []byte, key string) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	type member struct {
		name             string
		keyStart, valEnd int
	}
	var ms []member
	prevEnd := int(dec.InputOffset())
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, _ := tok.(string)
		keyEnd := int(dec.InputOffset())
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		ks := prevEnd
		for ks < keyEnd && bytes.IndexByte([]byte(" \t\r\n,"), data[ks]) >= 0 {
			ks++
		}
		ms = append(ms, member{name, ks, int(dec.InputOffset())})
		prevEnd = int(dec.InputOffset())
	}
	out := slices.Clone(data)
	for i := len(ms) - 1; i >= 0; i-- {
		if ms[i].name != key {
			continue
		}
		start, end := ms[i].keyStart, ms[i].valEnd
		switch {
		case i > 0:
			start = ms[i-1].valEnd
		case len(ms) > 1:
			end = ms[i+1].keyStart
		}
		out = slices.Concat(out[:start], out[end:])
		ms = slices.Delete(ms, i, i+1)
	}
	return out, nil
}

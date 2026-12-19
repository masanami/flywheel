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
	"reflect"
	"slices"
	"strings"
	"time"
)

// 宣言（connectors.json）への操作の追記（`flywheel connectors add-flow-operation`）。許可した変更は
// 「form: flow の委譲先の operations の末尾へ、id と flow だけの操作を 1 つ足す」だけで、ファイルのほかのバイト
// （ほかの委譲先・操作の値・順・書式）は変えない。書いた後の宣言が読み込みと同じ検査を通らなければ書かない。
// 宣言は使うたびに読み直されるので、書いた値は次に読んだ時点から効く。

// ConnectorsAttestationTarget は宣言（connectors.json）の変更の本人確認の対象。
const ConnectorsAttestationTarget = "connectors"

// ActivityActionConnectorOperationAdd は作業ログ（entity=connectors）の action。
const ActivityActionConnectorOperationAdd = "connector_operation_add"

// connectorsActivityEntityID は作業ログの entity=connectors の entity_id（対象は connectors.json の 1 つ）。
const connectorsActivityEntityID = 1

// AddFlowOperationInput は PlanAddFlowOperation・AddFlowOperation の入力。
type AddFlowOperationInput struct {
	// Connector は form: flow の委譲先の ID。
	Connector string
	// Flow は操作が動かすフローの内部の名前。
	Flow string
	// Operation は足す操作の ID。空ならフローの内部の名前。
	Operation string
	// Contract はフローの定義の確かめ（`flow check --json <名前>`。ワークスペースか組み込みにあり、検査を通ること）を
	// 起動する口。委譲を始める前の確かめと同じ ContractClient.CheckFlow を使う（core は定義の YAML を読まない）。必須。
	Contract ContractClient
	// ExpectedVersion は計画の時点の宣言の版（AddFlowOperationPlan.Version）。空でなければ、いまの中身と違うとき
	// 書かずに ErrConflict。
	ExpectedVersion string
}

// AddFlowOperationPlan は書く前の確かめを通った、足す操作の中身と、そのときの宣言の版。
type AddFlowOperationPlan struct {
	Connector string
	Operation string
	Flow      string
	// Version は確かめたときの宣言の版。要約を見せた後に宣言が変わっていないことを書くときに照らす。
	Version string
}

// AddFlowOperationResult は AddFlowOperation の結果。
type AddFlowOperationResult struct {
	Connector string
	Operation string
	Flow      string
	// Version は書いた後の版。
	Version string
	// Commit はワークスペースの Git へのコミットの結果。失敗しても書き込みは戻さない。
	Commit BackupResult
}

// connectorsCommitTimeout は書き換えた宣言のコミットの期限。
const connectorsCommitTimeout = 60 * time.Second

// readConnectorsFileChecked は connectors.json を 1 回だけ読み、読み込みと同じ検査にかけて、中身と解釈した宣言を返す
// （版と値が同じ中身から出るようにする）。無ければ ErrConfigNotFound、検査に通らなければ ErrConfigInvalid。
func readConnectorsFileChecked(base string) ([]byte, *ConnectorsDeclaration, error) {
	path := connectorsFilePath(base)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, fmt.Errorf("%w: %s", ErrConfigNotFound, path)
		}
		return nil, nil, fmt.Errorf("%w: read %s: %w", ErrConfigInvalid, path, err)
	}
	decl, err := checkConnectorsDeclaration(data)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %s: %w", ErrConfigInvalid, path, err)
	}
	return data, decl, nil
}

// checkConnectorsDeclaration は data を LoadConnectorsDeclaration と同じ検査にかける。
func checkConnectorsDeclaration(data []byte) (*ConnectorsDeclaration, error) {
	decl, err := parseConnectorsDeclaration(data)
	if err != nil {
		return nil, err
	}
	if err := decl.validate(); err != nil {
		return nil, err
	}
	return decl, nil
}

// PlanAddFlowOperation は足す操作を、書かずに確かめる。無い委譲先は ErrNotFound、form: flow でない委譲先・使えない
// フロー名・操作の ID の重複・同じフローを指す操作がすでにある・フローの検査に落ちる・書いた後の宣言が検査を通らない
// は ErrValidation。いまの宣言が読めなければ ErrConfigNotFound か ErrConfigInvalid。何も書かない。
func (s *Store) PlanAddFlowOperation(ctx context.Context, in AddFlowOperationInput) (*AddFlowOperationPlan, error) {
	if in.Contract == nil {
		return nil, fmt.Errorf("%w: フローの検査の口がありません", ErrValidation)
	}
	data, decl, err := readConnectorsFileChecked(s.Workspace())
	if err != nil {
		return nil, err
	}
	p, _, err := planAddFlowOperation(data, decl, in)
	if err != nil {
		return nil, err
	}
	// フローの検査は外部のプロセスを起動する。書き込みのトランザクション（ストアの書き込みの鍵を持つ）の外で行う。
	if err := s.checkOperationFlow(ctx, in.Contract, p.Flow); err != nil {
		return nil, err
	}
	return p, nil
}

// checkOperationFlow はフロー name が、ワークスペースか組み込みにあり検査を通ることを、委譲を始める前の確かめと同じ
// 口（checkFlowDefinition）で確かめる。通らない・確かめられないときは理由つきの ErrValidation。
func (s *Store) checkOperationFlow(ctx context.Context, client ContractClient, name string) error {
	agent, err := LoadAgentDeclaration(s.workspace)
	if err != nil {
		agent = nil // 検査の期限の既定を使う（宣言が読めない誤りは、ほかの操作が報告する）
	}
	v := s.checkFlowDefinition(ctx, client, agent, name)
	switch {
	case v.Unavailable:
		return fmt.Errorf("%w: フロー %q の検査を実行できません: %s", ErrValidation, name, v.Error)
	case !v.OK:
		var b strings.Builder
		for _, p := range v.Definition.Problems {
			b.WriteString("\n  ")
			b.WriteString(formatFlowCheckProblem(p))
		}
		return fmt.Errorf("%w: フロー %q が検査を通りません%s", ErrValidation, name, b.String())
	}
	return nil
}

// planAddFlowOperation は宣言だけを見る検査と、書いた後の中身（next）の組み立てまでを行う（フローの検査は含まない）。
func planAddFlowOperation(data []byte, decl *ConnectorsDeclaration, in AddFlowOperationInput) (*AddFlowOperationPlan, []byte, error) {
	if in.Connector == "" || in.Flow == "" {
		return nil, nil, fmt.Errorf("%w: 委譲先とフローの名前が要ります", ErrValidation)
	}
	c := decl.connectorByID(in.Connector)
	switch {
	case c == nil:
		return nil, nil, fmt.Errorf("%w: 委譲先 %q は宣言にありません", ErrNotFound, in.Connector)
	case c.Form != ConnectorFormFlow:
		return nil, nil, fmt.Errorf("%w: 委譲先 %q は form: flow ではありません（form: %s）", ErrValidation, in.Connector, c.Form)
	}
	if !validFlowOperationName(in.Flow) {
		return nil, nil, fmt.Errorf("%w: フローの名前 %q は操作に使えません（英小文字で始まり、英小文字・数字・- だけ。既定ブランチへ入れるフロー〔merge-to-default・reflect〕と仕様の下書きのフローは使えません）", ErrValidation, in.Flow)
	}
	opID := in.Operation
	if opID == "" {
		opID = in.Flow
	}
	if strings.TrimSpace(opID) == "" {
		return nil, nil, fmt.Errorf("%w: 操作の ID が空です", ErrValidation)
	}
	for _, op := range c.Operations {
		if op.Flow == in.Flow && !op.IsPlanCandidate() {
			return nil, nil, fmt.Errorf("%w: 委譲先 %q の操作 %q がすでにフロー %q を指していますが、計画の候補にしない（plan: false）印が付いています。足さずに、`flywheel settings set --flow %s ...` でフローを選び直してください", ErrValidation, c.ID, op.ID, in.Flow, in.Flow)
		}
	}
	for _, op := range c.Operations {
		if op.ID == opID {
			return nil, nil, fmt.Errorf("%w: 委譲先 %q に操作 %q がすでにあります", ErrValidation, c.ID, opID)
		}
	}
	for _, op := range c.Operations {
		if op.Flow == in.Flow {
			return nil, nil, fmt.Errorf("%w: 委譲先 %q の操作 %q がすでにフロー %q を指しています", ErrValidation, c.ID, op.ID, in.Flow)
		}
	}
	next, err := appendConnectorOperation(data, c.ID, opID, in.Flow)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: connectors.json へ操作を足せません: %w", ErrValidation, err)
	}
	got, err := checkConnectorsDeclaration(next)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: 書いた後の connectors.json が検査を通りません: %w", ErrValidation, err)
	}
	// 足した操作の 1 つだけが増え、ほかの値が変わっていないことを、書く前に照らす。
	want, err := checkConnectorsDeclaration(data)
	if err != nil {
		return nil, nil, err
	}
	for i := range want.Connectors {
		if want.Connectors[i].ID == c.ID {
			want.Connectors[i].Operations = append(want.Connectors[i].Operations,
				ConnectorOperation{ID: opID, Flow: in.Flow, Interactive: true, Counterpart: CounterpartParent})
		}
	}
	want.DefaultsUsed = got.DefaultsUsed
	if !reflect.DeepEqual(want, got) {
		return nil, nil, fmt.Errorf("%w: 書いた後の connectors.json が、足す操作のほかの値を変えます", ErrValidation)
	}
	return &AddFlowOperationPlan{Connector: c.ID, Operation: opID, Flow: in.Flow, Version: settingsVersion(data, true)}, next, nil
}

// AddFlowOperation は connectors.json の form: flow の委譲先の operations の末尾へ操作を 1 つ足し、作業ログに委譲先・
// 操作・フローの名前（本人確認が relayed なら会話の識別と発言の要旨も）を残し、そのファイルだけをワークスペースの
// Git にコミットする（push しない）。本人確認の対象は ConnectorsAttestationTarget。確かめは PlanAddFlowOperation と
// 同じで、書く前に版を照らし（違えば ErrConflict）、書いた後の宣言を読み込みと同じ検査に通す（通らなければ書かず
// ErrValidation）。コミットできなくても書いた宣言は戻さず、Commit に出る。git が nil のときは、コミットできなかった結果を返す。
func (s *Store) AddFlowOperation(ctx context.Context, git WorkspaceGit, in AddFlowOperationInput, att Attestation) (*AddFlowOperationResult, error) {
	if !attestationPermits(att, ConnectorsAttestationTarget, actionConnectorsEdit) {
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

	// フローの検査は書き込みのトランザクションの外で 1 回だけ行う（トランザクションの中では、宣言の版の照合・構造の検査・
	// 書き込みだけを行い、検査の間にストアの書き込みの鍵を持たない）。
	if _, err := s.PlanAddFlowOperation(ctx, in); err != nil {
		return nil, err
	}

	out := &AddFlowOperationResult{}
	var restore func() error
	err := s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, actionConnectorsEdit, ""); err != nil {
			return err
		}
		data, decl, err := readConnectorsFileChecked(s.Workspace())
		if err != nil {
			return err
		}
		if in.ExpectedVersion != "" && in.ExpectedVersion != settingsVersion(data, true) {
			return ErrConflict
		}
		plan, next, err := planAddFlowOperation(data, decl, in)
		if err != nil {
			return err
		}
		after := map[string]any{"connector": plan.Connector, "operation": plan.Operation, "flow": plan.Flow}
		att.addRelayTo(after)
		if err := rec.record("connectors", connectorsActivityEntityID, ActivityActionConnectorOperationAdd, nil, after); err != nil {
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
		out.Connector, out.Operation, out.Flow = plan.Connector, plan.Operation, plan.Flow
		out.Version = settingsVersion(next, true)
		return nil
	})
	if err != nil {
		if restore != nil {
			err = errors.Join(err, restore())
		}
		return nil, err
	}
	// 書き込みは済んでいるので、呼び出し元の打ち切りでコミットを止めない。
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), connectorsCommitTimeout)
	defer cancel()
	out.Commit = commitSettingsFile(cctx, git, s.Workspace(), path, "chore(flywheel): connectors add-flow-operation "+out.Connector+" "+out.Operation)
	return out, nil
}

// jsonSpan は data の中の値 1 つのバイトの範囲（start 以上 end 未満）。
type jsonSpan struct{ start, end int }

// jsonObjectValueSpans は data（JSON のオブジェクト）の最上位のキーごとの値の範囲を返す（同じキーが複数あれば全部）。
func jsonObjectValueSpans(data []byte) (map[string][]jsonSpan, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil {
		return nil, err
	} else if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("JSON のオブジェクトではありません")
	}
	spans := map[string][]jsonSpan{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		end := int(dec.InputOffset())
		spans[key] = append(spans[key], jsonSpan{end - len(raw), end})
	}
	return spans, nil
}

// jsonArrayElementSpans は data（JSON の配列）の要素ごとの範囲を返す。
func jsonArrayElementSpans(data []byte) ([]jsonSpan, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil {
		return nil, err
	} else if d, ok := tok.(json.Delim); !ok || d != '[' {
		return nil, errors.New("JSON の配列ではありません")
	}
	var spans []jsonSpan
	for dec.More() {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		end := int(dec.InputOffset())
		spans = append(spans, jsonSpan{end - len(raw), end})
	}
	return spans, nil
}

// onlySpan は keyed の key の値の範囲を、ちょうど 1 つあるときだけ返す。
func onlySpan(spans map[string][]jsonSpan, key string, base int) (jsonSpan, bool, error) {
	found := spans[key]
	switch len(found) {
	case 0:
		return jsonSpan{}, false, nil
	case 1:
		return jsonSpan{base + found[0].start, base + found[0].end}, true, nil
	}
	return jsonSpan{}, false, fmt.Errorf("キー %q が複数あります", key)
}

// appendConnectorOperation は data（connectors.json）の ID が connectorID の委譲先の operations の末尾へ、
// id と flow だけの操作を足した中身を返す。足す場所のほかのバイトは変えない。operations が無いときはキーごと足し、
// 空の配列のときは 1 要素の配列にする。書式は、最後の操作が複数行ならその字下げに合わせ、そうでなければ 1 行にする。
func appendConnectorOperation(data []byte, connectorID, opID, flowName string) ([]byte, error) {
	return appendConnectorOperationMembers(data, connectorID, []opMember{{"id", jsonString(opID)}, {"flow", jsonString(flowName)}})
}

// opMember は足す操作のキー 1 つ（値は JSON のリテラル）。
type opMember struct{ key, literal string }

// appendConnectorOperationMembers は appendConnectorOperation の本体。足す操作は members の並びのキーを持つ。
func appendConnectorOperationMembers(data []byte, connectorID string, members []opMember) ([]byte, error) {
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
		cmembers, err := jsonObjectValueSpans(data[cs.start:cs.end])
		if err != nil {
			return nil, err
		}
		idSpan, ok, err := onlySpan(cmembers, "id", cs.start)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		var id string
		if json.Unmarshal(data[idSpan.start:idSpan.end], &id) != nil || id != connectorID {
			continue
		}
		opsSpan, has, err := onlySpan(cmembers, "operations", cs.start)
		if err != nil {
			return nil, err
		}
		oneLine := oneLineOperation(members, ": ", ", ")
		if !has {
			next, err := setTopLevelJSONValues(data[cs.start:cs.end], []jsonEdit{{key: "operations", value: "[" + oneLine + "]"}})
			if err != nil {
				return nil, err
			}
			return slices.Concat(data[:cs.start], next, data[cs.end:]), nil
		}
		ops, err := jsonArrayElementSpans(data[opsSpan.start:opsSpan.end])
		if err != nil {
			return nil, err
		}
		if len(ops) == 0 {
			return slices.Concat(data[:opsSpan.start], []byte("["+oneLine+"]"), data[opsSpan.end:]), nil
		}
		last := jsonSpan{opsSpan.start + ops[len(ops)-1].start, opsSpan.start + ops[len(ops)-1].end}
		wsStart := last.start
		for wsStart > opsSpan.start+1 && bytes.IndexByte([]byte(" \t\r\n"), data[wsStart-1]) >= 0 {
			wsStart--
		}
		sep := data[wsStart:last.start]
		text := oneLine
		lastText := data[last.start:last.end]
		switch {
		case bytes.IndexByte(lastText, '\n') >= 0:
			text = multiLineOperation(lastText, sep, members)
		case !bytes.Contains(lastText, []byte(": ")) && !bytes.Contains(lastText, []byte(", ")):
			// 空白を詰めた 1 行の書き方に合わせる。
			text = oneLineOperation(members, ":", ",")
		case len(ops) == 1 && len(sep) == 0:
			// 要素が 1 つだけの 1 行の配列は、直前の空白から区切りの書き方を読めない。空白を入れた書き方に合わせる。
			sep = []byte(" ")
		}
		insert := "," + string(sep) + text
		return slices.Concat(data[:last.end], []byte(insert), data[last.end:]), nil
	}
	return nil, fmt.Errorf("委譲先 %q が connectors.json にありません", connectorID)
}

// oneLineOperation は members を 1 行に並べた操作のテキスト（kv はキーと値の間、sep はキーどうしの間）。
func oneLineOperation(members []opMember, kv, sep string) string {
	parts := make([]string, 0, len(members))
	for _, m := range members {
		parts = append(parts, jsonString(m.key)+kv+m.literal)
	}
	return "{" + strings.Join(parts, sep) + "}"
}

// multiLineOperation は、複数行で書かれた最後の操作 lastText（前の空白が sep）の字下げに合わせた、新しい操作のテキスト。
func multiLineOperation(lastText, sep []byte, members []opMember) string {
	elemIndent := ""
	if i := bytes.LastIndexByte(sep, '\n'); i >= 0 {
		elemIndent = string(sep[i+1:])
	}
	// 最初のキーの前の空白（改行を含む）を、キーの字下げとして使う。
	rest := lastText[1:]
	memberSep := rest[:len(rest)-len(bytes.TrimLeft(rest, " \t\r\n"))]
	if bytes.IndexByte(memberSep, '\n') < 0 {
		memberSep = []byte("\n" + elemIndent + "  ")
	}
	parts := make([]string, 0, len(members))
	for _, m := range members {
		parts = append(parts, jsonString(m.key)+": "+m.literal)
	}
	return "{" + string(memberSep) + strings.Join(parts, ","+string(memberSep)) + "\n" + elemIndent + "}"
}

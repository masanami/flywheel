package flow

// 系統の名前（flow.json の derived_from.lineage）の試験。複製の口を使わず、システムの定義と指示文を手でフォルダーの形に置き、
// 同じステップの結果を入れた実行の公開の出力（実行の記録・契約の出力）を、元の名前の実行と比べる。

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/engine"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// derivedFlow はシステムの builtin の定義と指示文を、内部の名前 name のフォルダーの形で置き、flow.json の系統の名前を builtin にする。
func (f *fixture) derivedFlow(builtin, name string) {
	f.t.Helper()
	read := func(p string) []byte {
		b, err := fs.ReadFile(assets.FS, "workflows/"+p)
		if err != nil {
			f.t.Fatal(err)
		}
		return b
	}
	data := read(builtin + ".yaml")
	wf, err := workflow.Parse(builtin+".yaml", data)
	if err != nil {
		f.t.Fatal(err)
	}
	dir := filepath.Join(FlowsDir(f.ws), name)
	writeFile(f.t, filepath.Join(dir, "flow.yaml"), strings.Replace(string(data), "\nid: "+builtin+"\n", "\nid: "+name+"\n", 1), 0o644)
	for _, s := range wf.Steps {
		if s.Prompt != "" {
			writeFile(f.t, filepath.Join(dir, s.Prompt), string(read(s.Prompt)), 0o644)
		}
	}
	writeFile(f.t, filepath.Join(dir, "flow.json"), fmt.Sprintf(`{"derived_from": {"name": %q, "lineage": %q}}`, builtin, builtin), 0o644)
}

// recordedLineage は実行の記録の 1 行目（run_started）の definition.lineage。
func (f *fixture) recordedLineage(id string) string {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(runsDir(f.ws), id, runstate.EventsFile))
	if err != nil {
		f.t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(b), "\n")
	var ev struct {
		RunStarted struct {
			Definition struct {
				Lineage string `json:"lineage"`
			} `json:"definition"`
		} `json:"run_started"`
	}
	if err := json.Unmarshal([]byte(first), &ev); err != nil {
		f.t.Fatal(err)
	}
	return ev.RunStarted.Definition.Lineage
}

// 実行の始めに系統の名前を run_started の definition.lineage に残す。システムは自分の名前、ファイルの形と flow.json の無い
// フォルダーの形は内部の名前、flow.json に derived_from.lineage があるフォルダーの形はその値。
func TestRunStartedRecordsTheLineage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, flow, want string
		place            func(f *fixture)
	}{
		{"file", "hello", "hello", func(f *fixture) { f.placeFlow("hello", "hello") }},
		{"folder without flow.json", "tom-standard", "tom-standard", func(f *fixture) { f.folderFlow("tom-standard") }},
		{"folder with lineage", "tom-standard", "ticket", func(f *fixture) {
			dir := f.folderFlow("tom-standard")
			writeFile(f.t, filepath.Join(dir, "flow.json"), `{"derived_from": {"lineage": "ticket"}}`, 0o644)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			tc.place(f)
			f.respond(1, syncResolved(0.2))
			d, errOut, code := f.startFlow(tc.flow)
			if code != ExitOK || d.RunID == nil {
				t.Fatalf("start exit %d (%+v)\n%s", code, d, errOut)
			}
			f.waitState(*d.RunID, "waiting")
			f.waitRunnerExit(*d.RunID)
			if got := f.recordedLineage(*d.RunID); got != tc.want {
				t.Errorf("lineage = %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("builtin", func(t *testing.T) {
		f := newFixture(t, "5.3.0")
		if got := f.recordedLineage(f.runToReview()); got != "ticket" {
			t.Errorf("lineage = %q, want ticket", got)
		}
	})
}

type reviewStepResult struct {
	Step, Outcome string
	Output        any
}

// stripLineageScript は、実行の記録から系統の名前を消す sh の文（系統の名前を残す前に始めた実行の形にする）。
// 実行中に状態を読む側が書きかけを見ないよう、別のファイルに書いてから mv で置き換える。
func (f *fixture) stripLineageScript() string {
	return `for f in '` + runsDir(f.ws) + `'/*/` + runstate.EventsFile + `; do
sed 's/,"lineage":"[a-z0-9-]*"//' "$f" > "$f.tmp" && mv "$f.tmp" "$f"
done
`
}

// runCodexReview は、確かめた指摘を 1 件出して直した後のレビューが、その指摘に触れずに clean を返す結果の並びで name を
// レビュー待ちまで進め、標準のレビューのステップ（verify-review・peer-review）の outcome と出力を順に返す。
// derivedOf が空でなければ、先に name をそのシステムから派生したフォルダーの形で置く。old は系統の名前の記録を消して進める。
// setup は、置いた定義を始める前に直す。
func runCodexReview(t *testing.T, name, derivedOf string, old bool, setup ...func(*fixture)) (lineage string, got []reviewStepResult) {
	t.Helper()
	c := newCodexTicketFixture(t)
	family := name
	if derivedOf != "" {
		c.f.derivedFlow(derivedOf, name)
		family = derivedOf
	}
	for _, fn := range setup {
		fn(c.f)
	}
	c.analyze("no")
	for i := range 2 {
		candidate := ticketReview("clean", "")
		candidate["unverified"] = []string{"候補レビューの未検証"}
		c.respond(3+i*3, candidate)
		r := ticketVerifiedReview("clean", "")
		if i == 0 {
			r = ticketVerifiedReview("findings", verifiedFinding)
		}
		c.respond(4+i*3, r)
		if family == "ticket-codex-claude-review" {
			c.f.respond(i+1, claudeStructured(ticketVerifiedReview("clean", ""), 0.5))
		}
	}
	c.respond(5, ticketFixPass())
	c.respond(8, ticketCommitPass())
	if old {
		writeFile(t, filepath.Join(c.dir, "1.run"), c.f.stripLineageScript(), 0o600)
	}
	id := c.start(name)
	c.waitReview(id)
	for _, r := range c.f.load(id).Unit(mainUnit).Rounds {
		for _, x := range r.Steps {
			if x.Step != "verify-review" && x.Step != "peer-review" {
				continue
			}
			var out any
			if err := json.Unmarshal(x.Output, &out); err != nil {
				t.Fatal(err)
			}
			got = append(got, reviewStepResult{x.Step, x.Outcome, out})
		}
	}
	return c.f.recordedLineage(id), got
}

// lastReview は、最後の標準のレビューのステップの outcome と、確かめた指摘が残っているか。
func lastReview(t *testing.T, got []reviewStepResult) (string, bool) {
	t.Helper()
	if len(got) == 0 {
		t.Fatal("no review step ran")
	}
	last := got[len(got)-1]
	b, err := json.Marshal(last.Output)
	if err != nil {
		t.Fatal(err)
	}
	return last.Outcome, strings.Contains(string(b), verifiedFinding)
}

// 同じステップの結果を入れたとき、系統の名前が ticket-codex・ticket-codex-claude-review のフォルダーの形の定義の実行は、
// 標準のレビューの指摘のまとめ（ステップの出力と outcome）が元の名前の実行と一致する（AC-1b6460e0・AC-b402221d）。
// 実行の記録の系統の名前も元と同じ（AC-20d8a2b9）。
func TestDerivedCodexTicketReviewMatchesTheOriginal(t *testing.T) {
	t.Parallel()
	for _, builtin := range []string{"ticket-codex", "ticket-codex-claude-review"} {
		t.Run(builtin, func(t *testing.T) {
			var originalLineage, derivedLineage string
			var original, derived []reviewStepResult
			t.Run("original", func(t *testing.T) { originalLineage, original = runCodexReview(t, builtin, "", false) })
			t.Run("derived", func(t *testing.T) { derivedLineage, derived = runCodexReview(t, "my-codex", builtin, false) })
			if t.Failed() {
				return
			}
			if originalLineage != builtin || derivedLineage != builtin {
				t.Errorf("lineage: original %q, derived %q; want %q", originalLineage, derivedLineage, builtin)
			}
			// 指摘のまとめが働いた結果どうしを比べていること。
			if outcome, kept := lastReview(t, original); outcome != "findings" || !kept {
				t.Fatalf("the original did not carry the finding: %s %v", outcome, kept)
			}
			if !reflect.DeepEqual(original, derived) {
				t.Errorf("original %+v\nderived  %+v", original, derived)
			}
		})
	}
}

// 系統の名前の記録が無い古い実行は、フローの名前で判断する: 名前が ticket-codex の実行は指摘をまとめ、
// 別の名前の実行は flow.json の系統の名前が ticket-codex でもまとめない。
func TestRunWithoutRecordedLineageIsJudgedByTheFlowName(t *testing.T) {
	t.Parallel()
	t.Run("ticket-codex", func(t *testing.T) {
		lineage, got := runCodexReview(t, "ticket-codex", "", true)
		if lineage != "" {
			t.Fatalf("the lineage was not removed: %q", lineage)
		}
		if outcome, kept := lastReview(t, got); outcome != "findings" || !kept {
			t.Errorf("outcome %s, finding kept %v; want the standard review", outcome, kept)
		}
	})
	t.Run("other name", func(t *testing.T) {
		lineage, got := runCodexReview(t, "my-codex", "ticket-codex", true)
		if lineage != "" {
			t.Fatalf("the lineage was not removed: %q", lineage)
		}
		if outcome, kept := lastReview(t, got); outcome != "clean" || kept {
			t.Errorf("outcome %s, finding kept %v; want the review as reported", outcome, kept)
		}
	})
}

// codexDraftRun は下書きづくりの実行 1 つ。
type codexDraftRun struct {
	f     *fixture
	id    string
	draft string
}

// runCodexDraftFlow は偽の codex が決まった結果を返す下書きづくりのフロー name を終わりまで進める。
// derivedOf が空でなければ、先に name をそのシステムから派生したフォルダーの形で置く。setup は、置いた定義を始める前に直す。
func runCodexDraftFlow(t *testing.T, name, derivedOf string, budget float64, setup ...func(*fixture)) codexDraftRun {
	t.Helper()
	f := newFixture(t, "5.4.0")
	if derivedOf != "" {
		f.derivedFlow(derivedOf, name)
	}
	for _, fn := range setup {
		fn(f)
	}
	dir := filepath.Join(f.root, "codex-draft")
	work, repo := filepath.Join(f.ws, ".flywheel", "specs"), filepath.Join(dir, "repo")
	writeFile(t, filepath.Join(work, "C-1.md"), "old draft", 0o600)
	writeFile(t, filepath.Join(repo, "source.md"), "source", 0o600)
	f.setToolEnv("GIT_CEILING_DIRECTORIES", f.root)

	// 起動の順: write → 1 人目の批評（Codex）→ [2 人目の批評は Claude] → 振り分け（Codex）。
	first := map[string]any{"outcome": "ok", "summary": "review", "findings": []any{}, "scope": "full", "changes": []any{}, "prior_unasked": []any{}, "prior_questions": []any{}}
	f.respond(1, claudeStructured(map[string]any{"outcome": "ok", "summary": "review", "findings": []any{}}, 1))
	var responses strings.Builder
	for i, answer := range []any{
		map[string]any{"outcome": "ok", "summary": "draft", "draft_markdown": "", "edits": []map[string]string{{"before": "old draft", "after": "new draft"}},
			"started_from": "existing", "changes": []any{}, "unasked": []any{}, "questions": []any{}},
		first,
		map[string]any{"outcome": "ok", "summary": "triage", "fixes": []string{}, "unasked": []any{}, "questions": []any{map[string]any{
			"question": "どちらを採りますか", "reason": "理由", "recommended": 1,
			"title": "題名", "owner_text": map[string]any{"why": "なぜ", "now": "いま", "recommended_reason": "おすすめの理由", "options": []any{
				map[string]any{"name": "A", "effect": "Aになる", "decision_change": nil}, map[string]any{"name": "B", "effect": "Bになる", "decision_change": nil}}},
			"options": []any{map[string]string{"label": "A"}, map[string]string{"label": "B"}}}}},
	} {
		content, err := json.Marshal(answer)
		if err != nil {
			t.Fatal(err)
		}
		msg, err := json.Marshal(map[string]any{"method": "item/completed", "params": map[string]any{
			"threadId": fmt.Sprintf("thread-%d", i+1), "turnId": "turn-1",
			"item": map[string]any{"type": "agentMessage", "text": string(content), "phase": "final_answer"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		responses.WriteString(string(msg) + "\n")
	}
	writeFile(t, filepath.Join(dir, "responses"), responses.String(), 0o600)
	f.setToolEnv("FAKE_SPEC_DIR", dir)
	// 下書きづくりのステップは、書き込みできないスレッドを開く前に config/read を送る。
	f.installCodex(`#!/bin/sh
set -eu
` + fakeCodexHandshake + `
n=0
if test -f "$FAKE_SPEC_DIR/count"; then read -r n < "$FAKE_SPEC_DIR/count"; fi
n=$((n+1))
printf '%s\n' "$n" > "$FAKE_SPEC_DIR/count"
read -r config
case "$config" in *'"method":"config/read"'*) ;; *) exit 8;; esac
printf '{"id":%s,"result":{"config":{"mcp_servers":{}}}}\n' $((2+fence))
read -r thread
case "$thread" in *'"method":"thread/start"'*'"sandbox":"read-only"'*) ;; *) exit 9;; esac
printf '{"id":%s,"result":{"thread":{"id":"thread-%s"},"model":"gpt-6.2-sol","sandbox":{"type":"readOnly","networkAccess":false},"approvalPolicy":"never"}}\n' $((3+fence)) "$n"
read -r turn
printf '{"id":%s,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}\n' $((4+fence))
printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"thread-%s","turnId":"turn-1","tokenUsage":{"total":{"inputTokens":1000,"cachedInputTokens":0,"outputTokens":100,"reasoningOutputTokens":0,"totalTokens":1100}}}}\n' "$n"
sed -n "${n}p" "$FAKE_SPEC_DIR/responses"
printf '{"method":"turn/completed","params":{"threadId":"thread-%s","turn":{"id":"turn-1","status":"completed"}}}\n' "$n"
read -r finish
`)

	env, out, errb := f.env()
	env.Getwd = func() (string, error) { return work, nil }
	code := Start(env, StartOptions{Name: name, PermissionMode: "auto", DelegatedRun: "R-1", BudgetUSD: budget, Inputs: []string{
		"draft_file=C-1.md", "repo_dir=" + repo, "brief_file=" + filepath.Join(dir, "brief.md"), "brief_dir=" + dir,
		"challenge_id=C-1", "base_path=source.md"}})
	d := decodeDoc(t, out.String())
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start %d: %s (%s)", code, errb.String(), d.Summary)
	}
	r := codexDraftRun{f: f, id: *d.RunID}
	waitEnd(f, r.id)
	draft, err := os.ReadFile(filepath.Join(work, "C-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	r.draft = string(draft)
	return r
}

// contract は status の契約の出力を、欄を落とさず読む。
func (r codexDraftRun) contract() map[string]any {
	r.f.t.Helper()
	env, out, errb := r.f.env()
	if code := Status(env, r.id); code != ExitOK {
		r.f.t.Fatalf("status exit %d: %s", code, errb)
	}
	var d map[string]any
	if err := json.Unmarshal(out.Bytes(), &d); err != nil {
		r.f.t.Fatal(err)
	}
	return d
}

// comparableContract は契約の出力から、実行ごとに違う欄（実行の識別・時刻・定義の名前と出どころ・sha256・版のハッシュ）を除く。
func comparableContract(t *testing.T, d map[string]any, name string) map[string]any {
	t.Helper()
	delete(d, "run_id")
	delete(d, "flow")
	delete(d, "definition")
	steps, ok := d["steps"].([]any)
	if !ok {
		t.Fatalf("no steps in %+v", d)
	}
	for _, s := range steps {
		step := s.(map[string]any)
		delete(step, "started_at")
		delete(step, "ended_at")
	}
	summary, _ := d["summary"].(string)
	d["summary"] = strings.Replace(summary, "workflow "+name+":", "workflow <name>:", 1)
	return d
}

// 同じステップの結果を入れたとき、系統の名前が spec-draft-codex のフォルダーの形の定義の契約の出力は、spec-draft-codex の
// 実行のものと一致する（AC-072a1afc）。予算が足りないときも、同じく待たずに失敗で終わる。
func TestDerivedSpecDraftCodexContractMatchesTheOriginal(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		budget float64
		state  string
		draft  string
	}{
		{"succeeded", 0, "succeeded", "new draft"},
		{"budget exhausted", 0.001, "failed", "old draft"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var original, derived map[string]any
			run := func(name, derivedOf string, into *map[string]any) func(*testing.T) {
				return func(t *testing.T) {
					r := runCodexDraftFlow(t, name, derivedOf, tc.budget)
					if got := r.f.recordedLineage(r.id); got != "spec-draft-codex" {
						t.Errorf("lineage = %q", got)
					}
					d := r.contract()
					if d["state"] != tc.state || r.draft != tc.draft {
						t.Fatalf("state %v draft %q (%v)", d["state"], r.draft, d["summary"])
					}
					*into = comparableContract(t, d, name)
				}
			}
			t.Run("original", run("spec-draft-codex", "", &original))
			t.Run("derived", run("my-draft", "spec-draft-codex", &derived))
			if original == nil || derived == nil {
				return
			}
			if !reflect.DeepEqual(original, derived) {
				a, _ := json.MarshalIndent(original, "", " ")
				b, _ := json.MarshalIndent(derived, "", " ")
				t.Errorf("original %s\nderived %s", a, b)
			}
		})
	}
}

// 系統の名前の記録が無い古い実行の契約の出力は、フローの名前で判断する: 名前が spec-draft-codex の実行だけが、
// runtime の記録から下書きの版の facts を出す。
func TestContractOfRunWithoutRecordedLineageFollowsTheFlowName(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, derivedOf string
		versioned       bool
	}{
		{"spec-draft-codex", "", true},
		{"my-draft", "spec-draft-codex", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runCodexDraftFlow(t, tc.name, tc.derivedOf, 0)
			r.f.waitRunnerExit(r.id)
			path := filepath.Join(runsDir(r.f.ws), r.id, runstate.EventsFile)
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, strings.Replace(string(b), `,"lineage":"spec-draft-codex"`, "", 1), 0o600)
			if got := r.f.recordedLineage(r.id); got != "" {
				t.Fatalf("the lineage was not removed: %q", got)
			}
			facts, _ := r.contract()["facts"].(map[string]any)
			_, base := facts["spec_base_sha256"]
			_, draft := facts["spec_draft_sha256"]
			if base != tc.versioned || draft != tc.versioned {
				t.Errorf("version facts = %v/%v, want %v (%v)", base, draft, tc.versioned, facts)
			}
		})
	}
}

// otherLineage は、置いたフォルダーの形の定義 name の flow.json を、系統の名前が other のものに直す。
func otherLineage(name string) func(*fixture) {
	return func(f *fixture) {
		writeFile(f.t, filepath.Join(FlowsDir(f.ws), name, "flow.json"), `{"derived_from": {"lineage": "other"}}`, 0o644)
	}
}

// システムと同じ名前のフォルダーの flow.json に別の系統の名前を書いても、標準のレビューの指摘のまとめは外れない。
func TestSameNameWithOtherLineageKeepsTheStandardReview(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"ticket-codex", "ticket-codex-claude-review"} {
		t.Run(name, func(t *testing.T) {
			lineage, got := runCodexReview(t, name, name, false, otherLineage(name))
			if lineage != "other" {
				t.Fatalf("lineage = %q", lineage)
			}
			if outcome, kept := lastReview(t, got); outcome != "findings" || !kept {
				t.Errorf("outcome %s, finding kept %v; want the standard review", outcome, kept)
			}
		})
	}
}

// システムと同じ名前 spec-draft-codex のフォルダーの flow.json に別の系統の名前を書いても、下書きづくりの扱い（書き込みできない
// 起動・runtime による下書きの保存・runtime の記録からの版の facts・予算の上限での失敗）は外れない。
// 偽の codex は、書き込みできないスレッドの起動でなければ失敗する。
func TestSameNameWithOtherLineageKeepsTheSpecDraftHandling(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		budget float64
		state  string
		draft  string
	}{
		{"succeeded", 0, "succeeded", "new draft"},
		{"budget exhausted", 0.001, "failed", "old draft"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runCodexDraftFlow(t, "spec-draft-codex", "spec-draft-codex", tc.budget, otherLineage("spec-draft-codex"))
			if got := r.f.recordedLineage(r.id); got != "other" {
				t.Fatalf("lineage = %q", got)
			}
			d := r.contract()
			if d["state"] != tc.state || r.draft != tc.draft {
				t.Fatalf("state %v draft %q (%v)", d["state"], r.draft, d["summary"])
			}
			if tc.state != "succeeded" {
				return
			}
			facts, _ := d["facts"].(map[string]any)
			for _, k := range []string{"spec_base_sha256", "spec_draft_sha256"} {
				if v, _ := facts[k].(string); v == "" {
					t.Errorf("no %s from the runtime record: %v", k, facts)
				}
			}
		})
	}
}

// 予算の上限で失敗にするかは、フローの名前か系統の名前のどちらかが当たれば失敗にする。
func TestFailOnBudgetFollowsTheNameOrTheLineage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, lineage string
		want          bool
	}{
		{"spec-draft", "other", true},
		{"spec-draft-codex", "other", true},
		{"merge-to-default", "other", true},
		{"merge-to-default-codex", "other", true},
		{"my-flow", "spec-draft", true},
		{"my-flow", "spec-draft-codex", true},
		{"my-flow", "merge-to-default", true},
		{"my-flow", "merge-to-default-codex", true},
		{"merge-to-default", "", true},
		{"my-flow", "ticket", false},
		{"ticket", "ticket", false},
		{"my-flow", "", false},
	} {
		st := &runstate.State{Definition: &runstate.DefinitionRecord{Lineage: tc.lineage}}
		st.Workflow.ID = tc.name
		eng := &engine.Engine{}
		tools(eng, Env{}.withDefaults(), st)
		if eng.FailOnBudget != tc.want {
			t.Errorf("name %q lineage %q: FailOnBudget = %v, want %v", tc.name, tc.lineage, eng.FailOnBudget, tc.want)
		}
	}
}

// flow.json の系統の名前を ticket にしたフォルダーの形の定義でも、allow_pr_merge を書いていない merge のステップには
// gh pr merge の拒否が渡る（系統の名前はマージの許しに使わない）。
func TestLineageDoesNotLiftTheMergeDenial(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("my-ticket")
	path := filepath.Join(dir, "flow.yaml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.Replace(string(b), "\n  greet:\n", "\n  merge:\n", 1), 0o644)
	writeFile(t, filepath.Join(dir, "flow.json"), `{"derived_from": {"lineage": "ticket"}}`, 0o644)
	f.respond(1, syncResolved(0.2))
	d, errOut, code := f.startFlow("my-ticket")
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start exit %d (%+v)\n%s", code, d, errOut)
	}
	f.waitState(*d.RunID, "waiting")
	f.waitRunnerExit(*d.RunID)
	if got := f.recordedLineage(*d.RunID); got != "ticket" {
		t.Fatalf("lineage = %q", got)
	}
	if !slices.Contains(f.lightEvents(*d.RunID).started, "merge") {
		t.Fatal("the merge step did not run")
	}
	assertDenied(t, "merge", f.claudeArgvForStep(*d.RunID, "merge"), true)
}

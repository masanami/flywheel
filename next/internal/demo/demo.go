// Package demo は試験用の代役。AI を呼ばず、limit.py の境界値の題材にだけ、決まった動きで答える。
//
// 実際のハーネスと同じ仕組み（独立したプロセス、作業場所、出力の形、提出、検証）で動かし、つなぎ方を確かめるためのもの。
// 依頼の本文に次の印を書くと、流れの違いを試せる: [[手戻り]] [[待機]] [[未確認]] [[質問]] [[保護]]
package demo

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const target = "limit.py"

const testScript = `"""limit.py の境界値を外から確かめる（試験用の代役が作成）。"""
import importlib.util
import os
import sys

path = os.path.join(os.environ["FLYWHEEL_TARGET"], "limit.py")
spec = importlib.util.spec_from_file_location("limit_under_test", path)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)

failed = False
for n, want in [(9, False), (10, True), (11, True)]:
    got = module.allowed(n)
    ok = got is want
    failed = failed or not ok
    print(f"{'合格' if ok else '不合格'}: allowed({n}) は {want} のはずで、実際は {got}")
sys.exit(1 if failed else 0)
`

type task struct {
	Role    string `json:"role"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Rework  int    `json:"rework"`
	Text    string `json:"text"`
	Waiting int    `json:"waiting"`
	Done    int    `json:"done"`
}

type m = map[string]any

// Main は標準入力の依頼に 1 度だけ答える。
func Main() int {
	var t task
	raw, err := io.ReadAll(os.Stdin)
	if err == nil {
		err = json.Unmarshal(raw, &t)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "代役への依頼を読めません:", err)
		return 2
	}
	wait := pace()
	if t.has("待機") && t.Role == "develop" {
		wait = 8 * time.Second
	}
	time.Sleep(wait)
	out, err := answer(t)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	b, err := json.Marshal(out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_, _ = os.Stdout.Write(b)
	return 0
}

// pace は、1 回の応答にかける時間。
func pace() time.Duration {
	if n, err := strconv.Atoi(os.Getenv("FLYWHEEL_DEMO_DELAY_MS")); err == nil {
		return time.Duration(n) * time.Millisecond
	}
	return 300 * time.Millisecond
}

func (t task) has(mark string) bool { return strings.Contains(t.Body, "[["+mark+"]]") }

func answer(t task) (m, error) {
	switch t.Role {
	case "develop":
		return develop(t)
	case "accept":
		return accept()
	case "review":
		return review()
	case "advise":
		return advise(t), nil
	}
	return nil, fmt.Errorf("代役の知らない役割です: %s", t.Role)
}

func read(path string) (string, bool) {
	b, err := os.ReadFile(path)
	s := string(b)
	return s, err == nil && strings.Contains(s, "def allowed(n)")
}

const unsupported = "試験用の代役が扱えるのは、limit.py に def allowed(n) がある題材だけです。実際の開発には、試験モードでない起動が必要です。"

func develop(t task) (m, error) {
	out := m{"outcome": "submitted", "size": "S", "choices": []m{}, "unconfirmed": []string{}}
	src, ok := read(target)
	if !ok {
		out["outcome"], out["summary"], out["blocked"] = "blocked", unsupported, unsupported
		return out, nil
	}
	mark := filepath.Join(".git", "demo-asked") // 作業場所に残り、同じ問いを繰り返さない
	if _, err := os.Stat(mark); err != nil && t.has("質問") {
		if err := os.WriteFile(mark, nil, 0o600); err != nil {
			return nil, err
		}
		out["outcome"], out["summary"] = "question", "数値以外が渡されたときの扱いを確認したいです。"
		out["question"] = m{"text": "数値以外が渡されたら、どう扱いますか？", "why": "呼び出し側のエラーの見え方が変わるため、実装の前に決める必要があります。", "recommended": 0,
			"reason": "いまの動きを変えず、依頼された境界値だけを直せます。", "alternative": "外部からの入力を直接渡しているなら、拒否する方が原因に気づきやすくなります。", "impact": "limit.py の呼び出し側だけに影響します。",
			"options": []m{{"label": "いまの動きを保つ", "effect": "Python の例外のままにします。"}, {"label": "拒否として扱う", "effect": "False を返すようにします。"}}}
		return out, nil
	}
	op := "n >= 10"
	if t.has("手戻り") && t.Rework == 0 {
		op = "n >= 11" // わざと直し損ね、受入テストの証拠で差し戻される流れを試す
	}
	fixed := src
	for _, old := range []string{"n > 10", "n >= 11"} {
		fixed = strings.Replace(fixed, old, op, 1)
	}
	if t.has("未確認") {
		out["unconfirmed"] = []string{"実際の利用で、10 件ちょうどの拒否がなくなったかどうか（実測がまだありません）"}
	}
	if t.has("保護") {
		if err := os.WriteFile("LOCKED.md", []byte("代役が、保護した場所を変えた例\n"), 0o644); err != nil {
			return nil, err
		}
	}
	if fixed == src {
		out["summary"] = "開始版がすでに条件を満たしているため、変更せずに引き継ぎました。"
		return out, nil
	}
	out["summary"] = "境界の比較を直し、10 以上を許可するようにしました。9 以下は拒否のままです。"
	out["choices"] = []m{{"what": "関数の名前と引数は変えず、比較だけを直した", "why": "呼び出し側に影響を出さないため", "alternative": "上限を設定で変えたい場合は、値を引数にする方が向いています。"}}
	return out, os.WriteFile(target, []byte(fixed), 0o644)
}

func accept() (m, error) {
	if _, ok := read(filepath.Join("repo", target)); !ok {
		return m{"outcome": "blocked", "command": []string{}, "cases": []string{}, "expect": "change", "summary": unsupported, "blocked": unsupported}, nil
	}
	if err := os.WriteFile(filepath.Join("tests", "check_limit.py"), []byte(testScript), 0o644); err != nil {
		return nil, err
	}
	return m{"outcome": "ready", "expect": "change", "command": []string{"sh", "-c", `exec python3 "$FLYWHEEL_TESTS/check_limit.py"`},
		"cases": []string{"9 を拒否する", "10 を許可する", "11 を許可する"}, "summary": "境界の前後の 3 件を、関数の呼び出しで確かめます。"}, nil
}

func review() (m, error) {
	out := m{"verdict": "pass", "summary": "比較の変更だけで条件を満たしています。ほかの動きは変わっていません。", "findings": []m{}, "unconfirmed": []string{}}
	src, ok := read(target)
	if !ok || !strings.Contains(src, "n >= 10") {
		out["verdict"], out["summary"] = "fail", "10 を許可する条件になっていません。"
		out["findings"] = []m{{"severity": "critical", "title": "境界値 10 を拒否する", "detail": "allowed(10) が False になります。", "where": target}}
	}
	return out, nil
}

func advise(t task) m {
	next := m{"title": "実際の利用で拒否の件数を比べる", "body": "変更の前後で、10 件ちょうどの依頼が拒否された数を同じ条件で比べる。", "acceptance": "変更前後の件数と、比べた条件が残っている。", "size": "M",
		"why": "修正の効果がまだ実測されていません。"}
	switch t.Kind {
	case "plan":
		return m{"summary": "すぐに確かめられる境界値の修正から始めます。効果の確認は、実際の利用の記録が要るため残しています。",
			"issues":     []m{{"key": "fix", "title": "境界値の判定を直す", "body": t.Body, "acceptance": "9 を拒否し、10 と 11 を許可する。", "size": "S", "depends_on": []string{}}},
			"conditions": []m{{"text": "10 以上が許可され、9 以下は拒否される", "covered": true}, {"text": "実際の利用で、正しい依頼の拒否がなくなる", "covered": false}}}
	case "assess":
		return m{"summary": "境界値の動きは確かめられました。実際の利用での効果は、まだ測っていません。", "next": []m{next},
			"conditions": []m{{"text": "10 以上が許可され、9 以下は拒否される", "status": "met", "basis": "提出版の受入テストに合格"},
				{"text": "実際の利用で、正しい依頼の拒否がなくなる", "status": "unknown", "basis": "利用の実測がありません"}}}
	case "propose":
		return m{"summary": "未確認の効果を確かめる案です。", "next": []m{next}, "conditions": []m{}}
	case "retrospect":
		return m{"summary": "## 振り返り（試験用の代役）\n\n- **決めたこと**　比較の条件だけを直し、呼び出し方は変えませんでした。\n- **観測した結果**　変更前は 10 が拒否され、提出版では許可されました。\n- **まだ分からないこと**　実際の利用での効果は測っていません。\n- **次に任せるとき**　境界の前後の値を受入条件に書くと、直し方と確かめ方がぶれません。", "next": []m{}, "conditions": []m{}}
	}
	reply := fmt.Sprintf("これは試験用の代役の応答です。実際の AI の判断ではありません。\n\n完了した課題は %d 件、あなたの判断を待っているものは %d 件です。相談しただけでは、仕事や承認は始まりません。", t.Done, t.Waiting)
	out := m{"reply": reply}
	if strings.Contains(t.Text, "依頼") || strings.Contains(t.Text, "直して") {
		out["draft"] = m{"title": "境界値の不具合を直す", "body": "10 以上を許可し、9 以下を拒否する。\n\n相談の内容: " + t.Text}
	}
	return out
}

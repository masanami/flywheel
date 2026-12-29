// Package demo は試験用の代役。AI を呼ばず、limit.py の境界値の題材にだけ、決まった動きで答える。
//
// 実際のハーネスと同じ仕組み（独立したプロセス、作業場所、出力の形、提出、検証）で動かし、つなぎ方を確かめるためのもの。
// 依頼の本文に次の印を書くと、流れの違いを試せる: [[手戻り]] [[受入の誤り]] [[待機]] [[未確認]] [[質問]] [[保護]] [[後で直す]] [[今直す]] [[判断不能]] [[見解の相違]] [[軽微な違反]] [[権限の相違]] [[残存リスク]] [[性質テスト]] [[性質の破れ]] [[実施不能]]
// 自動提案の流れは次の印で試せる: [[解決済み]] [[重複]] [[観察で足りる]] [[根拠不足]] [[保留中に解決]] [[提案を多く]]
// 会話からの依頼は次の印で試せる: [[曖昧]]（下書きに未決を残す）[[頼まれていない]] [[着手宣言]] [[調査失敗]] [[待機]]（調査に時間をかける）
// ベンチマークは次の印で試せる: [[方法で差]]（モデル mock-quick だけが直せない）[[軽微な違反]]（共通の評価で害として数える）[[評価不能]]。方法の選択は [[選べない]] [[候補外]]
// 改善の相談の発言に [[変更案 methods/demo/develop.md]] や [[整理案 methods/demo-quick]] と書くと、その場所の変更案を添える。
package demo

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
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

// propertyScript は、例を挙げる受入テストでは見落とす破れも見つける性質テスト。種を固定し、見つけた反例を縮める。
const propertyScript = `"""どの整数でも、10 以上だけを許可することを確かめる性質テスト（試験用の代役が作成）。"""
import importlib.util
import os
import random
import sys

path = os.path.join(os.environ["FLYWHEEL_TARGET"], "limit.py")
spec = importlib.util.spec_from_file_location("limit_under_test", path)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)

draw = random.Random(1)
cases = list(range(-200, 201)) + [draw.randint(-10**6, 10**6) for _ in range(2000)]
broken = [n for n in cases if module.allowed(n) is not (n >= 10)]
if broken:
    n = min(broken, key=abs)
    print(f"通常想定する条件で性質が破れた: allowed({n}) は {n >= 10} のはずで、実際は {module.allowed(n)}")
    sys.exit(1)
print(f"性質を確かめた: 整数 {len(cases)} 個（種 1）")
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

	Judge    string    `json:"judge"`    // 指摘の扱い。空なら、レビュー担当が重大判定をしていた頃の形
	Findings []finding `json:"findings"` // SV が判断する指摘
	Previous []finding `json:"previous"` // 解消を確かめる前の指摘
	Probes   []finding `json:"probes"`   // 作る追加検証
	Held     []idea    `json:"held"`     // 保留していて、いま確かめ直す提案の候補
	Overview string    `json:"overview"` // 相談だけ。いまの仕事の一覧

	Topic     string      `json:"topic"` // 相談だけ。話題の種類
	Flow      string      `json:"flow"`  // latest なら、基準の書き出しも頼まれている
	Conflicts int         `json:"conflicts"`
	Repaired  bool        `json:"repaired"` // 評価の行き詰まりに、利用者が答えた
	Incoming  string      `json:"incoming"`
	Criteria  []criterion `json:"criteria"`
	Concerns  []finding   `json:"concerns"`
	Issues    []string    `json:"issues"`
	Later     []struct {
		ID   string `json:"id"`
		Body string `json:"body"`
	} `json:"later"`

	Peers []peer `json:"peers"` // 計画だけ。並行している要求の抜粋

	Files   map[string]string `json:"files"`   // 改善の相談だけ。変更案を書ける指示文
	Options []option          `json:"options"` // 方法の選択だけ。候補の記録
}

type option struct {
	Method string `json:"method"`
	Ended  int    `json:"ended"`
	Done   int    `json:"done"`
	Trials int    `json:"trials"`
	Passed int    `json:"passed"`
}

type idea struct {
	Title      string `json:"title"`
	Body       string `json:"body"`
	Acceptance string `json:"acceptance"`
	Size       string `json:"size"`
	Why        string `json:"why"`
}

type finding struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Touches []string `json:"touches"`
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
	if t.has("待機") && (t.Role == "develop" || t.Kind == "research") {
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
		if es := t.edits(); len(es) > 0 || t.Incoming != "" {
			return developLines(t, es)
		}
		if t.Conflicts+t.Rework > 0 {
			if err := join("flywheel/latest"); err != nil {
				return nil, err
			}
		}
		return develop(t)
	case "accept":
		if t.Flow == "latest" {
			return criteria(t)
		}
		return accept(t)
	case "weigh":
		return weigh(t), nil
	case "evaluate", "inspect":
		return evaluate(t), nil
	case "sort":
		return sortOut(t), nil
	case "review":
		if t.Kind == "review" {
			return survey(), nil
		}
		return review(t)
	case "grade": // どの方法で作ったかは知らされない。指摘の報告の形はレビューと同じ
		if t.Judge = "sv"; t.has("評価不能") {
			return m{"verdict": "unknown", "summary": "代役が、評価しきれない例を示しています。", "findings": []m{}, "unconfirmed": []string{}}, nil
		}
		return review(t)
	case "judge":
		return judge(t), nil
	case "pick":
		return pick(t), nil
	case "kit":
		return kit(t)
	case "advise":
		if t.Kind == "research" && t.has("調査失敗") {
			return nil, errors.New("代役が、調査の失敗を示しています")
		}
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
	if agreed, reason, ok := t.agreement(); ok {
		out["summary"] = "合意した内容と理由を " + decisions + " に書きました。ほかのファイルは変えていません。"
		out["unconfirmed"] = []string{"読み手に伝わるかは、実際の利用者には確かめていません。"}
		text := fmt.Sprintf("## %s\n\n%s\n\n理由: %s\n", t.Title, agreed, reason)
		return out, inside(func(dir *os.Root) error {
			if err := dir.MkdirAll(filepath.Dir(decisions), 0o755); err != nil {
				return err
			}
			old, err := dir.ReadFile(decisions)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return dir.WriteFile(decisions, append(old, text...), 0o644)
		})
	}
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
	if t.has("受入の誤り") && t.Rework > 0 {
		out["outcome"], out["summary"], out["blocked"] = "blocked", "テストの見直しが必要です。", "受入テストの期待値が要求と異なります。"
		return out, nil
	}
	op := "n >= 10"
	if t.has("手戻り") && t.Rework == 0 {
		op = "n >= 11" // わざと直し損ね、受入テストの証拠で差し戻される流れを試す
	}
	if t.has("性質の破れ") && t.Rework == 0 {
		op = "n >= 10 and n != 50" // 受入テストの 3 件では見つからない誤りを残す
	}
	if t.has("方法で差") && os.Getenv("FLYWHEEL_DEMO_MODEL") == "mock-quick" {
		op = "n >= 11" // 何度戻しても直せない版を演じる
	}
	if t.has("今直す") {
		if t.Rework == 0 { // 受入テストでは見つからない問題を残し、レビューの指摘で差し戻される流れを試す
			// 元からあるファイルには、内容が同じでも触れない。自分が作ることを先に作業場所へ記し、あるときだけ後で消す。
			_, exists := os.Lstat(memo)
			if exists == nil && !mine() {
				why := memo + " がすでにあるため、[[今直す]] の流れは試せません。元のファイルには触れていません。"
				out["outcome"], out["summary"], out["blocked"] = "blocked", why, why
				return out, nil
			}
			if err := errors.Join(os.WriteFile(memoMark, nil, 0o600), os.WriteFile(memo, []byte(memoText), 0o644)); err != nil {
				return nil, err
			}
		} else if mine() && left() {
			if err := os.Remove(memo); err != nil {
				return nil, err
			}
		}
	}
	fixed := src
	for _, old := range []string{"n > 10", "n >= 11", "n >= 10 and n != 50"} {
		fixed = strings.Replace(fixed, old, op, 1)
	}
	if (t.has("見解の相違") || t.has("権限の相違")) && t.Rework > 0 && !strings.Contains(fixed, numbersOnly) {
		fixed += numbersOnly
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
	out["note"] = m{"purpose": "ちょうど 10 のときに拒否され、決まりと食い違っていたため。", "change": "limit.py の比較を、10 以上を許可する条件に直した。9 以下を拒否する動きは変えていない。"}
	out["choices"] = []m{{"what": "関数の名前と引数は変えず、比較だけを直した", "why": "呼び出し側に影響を出さないため", "alternative": "上限を設定で変えたい場合は、値を引数にする方が向いています。"}}
	return out, os.WriteFile(target, []byte(fixed), 0o644)
}

const decisions = "docs/decisions.md"

// inside は、文書化の読み書きを作業場所の中だけで行う。文書や置き場が外へのリンクなら、何も書かずに失敗する。
func inside(fn func(*os.Root) error) error {
	dir, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	if err := fn(dir); err != nil {
		return fmt.Errorf("代役は、作業場所の外を指す文書や開けない文書には書きません: %w", err)
	}
	return nil
}

// agreement は、リポジトリの文書に残す合意と理由。文書化の課題でなければ ok は false。
func (t task) agreement() (agreed, reason string, ok bool) {
	rest, ok := strings.CutPrefix(t.Body, "合意した内容:\n")
	if !ok {
		return "", "", false
	}
	agreed, rest, _ = strings.Cut(rest, "\n\n理由:\n")
	reason, _, _ = strings.Cut(rest, "\n\n")
	return agreed, reason, true
}

func accept(t task) (m, error) {
	if agreed, reason, ok := t.agreement(); ok {
		b, err := json.Marshal([]string{agreed, reason})
		if err != nil {
			return nil, err
		}
		script := "import json, os, sys\npath = os.path.join(os.environ[\"FLYWHEEL_TARGET\"], \"" + decisions + "\")\ntext = open(path, encoding=\"utf-8\").read() if os.path.exists(path) else \"\"\n" +
			"missing = [x for x in json.load(open(os.path.join(os.environ[\"FLYWHEEL_TESTS\"], \"want.json\"), encoding=\"utf-8\")) if x not in text]\nprint(\"足りない内容:\", missing)\nsys.exit(1 if missing else 0)\n"
		return m{"outcome": "ready", "expect": "change", "command": []string{"sh", "-c", `exec python3 "$FLYWHEEL_TESTS/check_doc.py"`},
				"cases": []string{"合意した内容が文書にある", "理由が文書にある"}, "summary": "文書に、合意と理由があるかを確かめます。"},
			inside(func(dir *os.Root) error {
				return errors.Join(dir.WriteFile(filepath.Join("tests", "want.json"), b, 0o644), dir.WriteFile(filepath.Join("tests", "check_doc.py"), []byte(script), 0o644))
			})
	}
	if _, ok := read(filepath.Join("repo", target)); !ok {
		return m{"outcome": "blocked", "command": []string{}, "cases": []string{}, "expect": "change", "summary": unsupported, "blocked": unsupported}, nil
	}
	path := filepath.Join("tests", "check_limit.py")
	script := testScript
	if _, err := os.Stat(path); t.has("受入の誤り") && os.IsNotExist(err) {
		// 初回だけ 11 の期待値を誤る。差し戻しでは既存のテストの写しを直す。
		script = strings.Replace(script, "(11, True)", "(11, False)", 1)
	}
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		return nil, err
	}
	return m{"outcome": "ready", "expect": "change", "command": []string{"sh", "-c", `exec python3 "$FLYWHEEL_TESTS/check_limit.py"`},
		"cases": []string{"9 を拒否する", "10 を許可する", "11 を許可する"}, "summary": "境界の前後の 3 件を、関数の呼び出しで確かめます。"}, nil
}

const (
	memo        = "flywheel-demo-memo.txt"
	memoMark    = ".git/demo-memo"
	memoText    = "代役の作業メモ。提出版に入れてはいけない例\n"
	numbersOnly = "# 文字列は扱わない\n"
)

// mine は、この作業場所のメモを代役が作ったか。
func mine() bool {
	_, err := os.Stat(memoMark)
	return err == nil
}

// left は、代役が書いた作業メモが残っているか。同じ名前の別のファイルは数えない。
func left() bool {
	b, err := os.ReadFile(memo)
	return err == nil && string(b) == memoText
}

func review(t task) (m, error) {
	out := m{"verdict": "pass", "summary": "比較の変更だけで条件を満たしています。ほかの動きは変わっていません。", "findings": []m{}, "unconfirmed": []string{}}
	src, ok := read(target)
	bad := !ok || !strings.Contains(src, "n >= 10")
	if agreed, reason, doc := t.agreement(); doc {
		var b []byte
		_ = inside(func(dir *os.Root) (err error) { b, err = dir.ReadFile(decisions); return err })
		bad = !strings.Contains(string(b), agreed) || !strings.Contains(string(b), reason)
		out["summary"] = "文書に、合意した内容と理由だけが加わっています。"
	}
	if t.Judge != "" {
		return report(t, out, bad), nil
	}
	if bad {
		out["verdict"], out["summary"] = "fail", "10 を許可する条件になっていません。"
		out["findings"] = []m{{"severity": "critical", "title": "境界値 10 を拒否する", "detail": "allowed(10) が False になります。", "where": target}}
	}
	return out, nil
}

// report は、見つけた事実を返す。直す時期は決めない。
func report(t task, out m, bad bool) m {
	now := map[string]m{}
	add := func(title, where, condition, impact, basis, acceptance string, touches ...string) {
		now[title] = m{"title": title, "where": where, "condition": condition, "impact": impact, "basis": basis, "acceptance": acceptance, "touches": append([]string{}, touches...)}
	}
	if bad {
		add("境界値 10 を拒否する", target, "allowed(10) を呼ぶ", "10 件ちょうどの依頼が拒否される", "コードの比較を読んで確かめた", "「10 以上を許可」を満たさない", "acceptance")
	}
	if t.has("今直す") && left() {
		add("作業メモが提出版に入っている", memo, "常に", "内部のメモが利用者に渡る", memo+" が提出版にあることを確かめた", "受入条件には直接関わらない", "secret")
	}
	if src, _ := read(target); t.has("見解の相違") && !strings.Contains(src, numbersOnly) {
		add("数値の文字列で判定が例外になる", target+":1", `allowed("10") を呼ぶ`, "呼び出し側で例外になる", "コードを読んで確かめた", "「10 以上を許可」に文字列を含むと読める", "acceptance")
	}
	if t.has("軽微な違反") {
		add("境界の扱いが説明に出ていない", target+":1", "関数の説明を読む", "呼び出す人が、10 を含むか迷う", "判定は正しく、関数に説明が無いことだけを確かめた", "境界を示すという条件の一部を満たさない", "acceptance")
	}
	if src, _ := read(target); t.has("権限の相違") && !strings.Contains(src, numbersOnly) { // 権限の逸脱についてレビューと SV の見解が分かれる
		add("停止中の依頼も判定してしまう", target+":1", "停止中に allowed(10) を呼ぶ", "止めたはずの処理が動く", "コードを読んで確かめた", "停止の扱いに関わる", "acceptance", "permission")
	}
	if t.has("後で直す") || t.has("判断不能") {
		add("数値以外の扱いが説明されていない", target+":1", "数値以外を渡す", "呼び出す人が例外の理由に気付きにくい", "関数に説明が無いことを確かめた", "受入条件には含まれない")
	}
	if t.has("残存リスク") { // 何度戻しても直らず、修正の上限に達する流れを試す
		add("大きな数の書き方が説明されていない", target+":1", "桁の区切りを含む数を渡そうとする", "呼び出す人が書き方を調べ直す", "関数に説明が無いことを確かめた", "受入条件には含まれない")
	}
	previous, findings := m{}, []m{}
	for _, f := range t.Previous {
		p := m{"state": "resolved", "basis": "提出版で起きないことを確かめた", "touches": []string{}}
		if x, ok := now[f.Title]; ok {
			p["state"], p["basis"], p["touches"] = "remains", "提出版にも残っている", x["touches"]
			delete(now, f.Title)
		}
		previous[f.ID] = p
	}
	for _, x := range now {
		findings = append(findings, x)
	}
	if len(previous) > 0 {
		out["previous"] = previous
	}
	if out["findings"] = findings; len(findings) > 0 {
		out["verdict"], out["summary"] = "fail", fmt.Sprintf("報告する問題が %d 件あります。", len(findings))
	}
	return out
}

// pick は、印があるときだけ性質テストを選ぶ。
func pick(t task) m {
	if !t.has("性質テスト") && !t.has("性質の破れ") && !t.has("実施不能") {
		return m{"reason": "比較を 1 か所直すだけで、境界の前後の例で確かめられます。状態や順番は関わりません。", "probes": []m{}}
	}
	return m{"reason": "どの件数でも正しく判定することが要求で、例を数件挙げるだけでは、ほかの値での誤りを見落とします。計算だけなので数秒で確かめられます。",
		"probes": []m{{"kind": "property", "aim": "どの整数でも、10 以上だけを許可する", "why": "受入テストは境界の前後の 3 件だけを見ます。", "normal": "-100 万から 100 万までの整数", "assumed": "",
			"uncovered": "整数以外の値と、範囲の外の大きな数", "impact": "正しい件数の依頼が拒否される", "touches": []string{"acceptance"}, "minutes": 2, "command": []string{}, "proof": ""}}}
}

// kit は、選ばれた性質テストを tests/ に作る。
func kit(t task) (m, error) {
	items := []m{}
	for _, p := range t.Probes {
		x := m{"id": p.ID, "command": []string{"sh", "-c", `exec python3 "$FLYWHEEL_TESTS/property_limit.py"`}, "proof": "性質を確かめた: 整数", "blocked": ""}
		if t.has("実施不能") {
			x["command"], x["proof"], x["blocked"] = []string{}, "", "確かめるのに要る環境がありません（代役が、作れない例を示しています）。"
		}
		items = append(items, x)
	}
	return m{"summary": "整数を機械で作って確かめる性質テストです。", "items": items}, os.WriteFile(filepath.Join("tests", "property_limit.py"), []byte(propertyScript), 0o644)
}

// judge は、害のある指摘を今回直し、ほかは後に回す。印があるときだけ、受入条件の違反を認めたまま後に回すか、レビューの見方を認めない。
func judge(t task) m {
	calls := []m{}
	for _, f := range t.Findings {
		c := m{"id": f.ID, "action": "later", "touches": []string{}, "reason": "受入条件に含まれず、影響も限られます。", "remaining": "この条件では、いまの動きのままです。", "size": "S", "same": ""}
		switch {
		case t.has("判断不能"):
			c["action"], c["reason"] = "unknown", "数値以外が渡されることがあるか、記録からは分かりません。"
		case t.has("軽微な違反"):
			c["touches"], c["reason"], c["remaining"] = []string{"acceptance"}, "条件の一部に違反していますが、判定は正しく動き、主目的は得られています。", "直すまで、説明だけが足りません。"
		case t.has("権限の相違"):
			c["reason"] = "停止中に呼ばれる経路は見当たりません。"
		case t.has("見解の相違"):
			c["reason"] = "受入条件は数値だけを扱うと読めます。"
		case t.has("残存リスク") && len(f.Touches) == 0:
			c["action"], c["reason"], c["remaining"] = "now", "この変更で使う人が最初に迷うところなので、渡す前に直す方がよい問題です。", ""
		case len(f.Touches) > 0:
			c["action"], c["touches"], c["reason"], c["remaining"] = "now", f.Touches, "このまま渡せない問題です。", ""
		}
		calls = append(calls, c)
	}
	return m{"summary": fmt.Sprintf("指摘 %d 件への対応を決めました。", len(calls)), "calls": calls}
}

// propose は、確かめた結果を添えた次の課題の候補。
func propose(t task, i idea) m {
	p := m{"title": i.Title, "body": i.Body, "acceptance": i.Acceptance, "size": i.Size, "why": i.Why, "same": "",
		"standing": "needed", "need": "normal", "unconfirmed": "",
		"checked": "境界値の動きは、終わった課題の受入テストで確認済みです。実際の利用での件数は、どの課題も出荷検証も確かめていません。",
		"reason":  "修正の効果を示す実測がなく、ほかの検査では代えられません。",
		"skip":    "正しい依頼の拒否が本当になくなったかは、分からないまま残ります。"}
	switch {
	case t.has("解決済み"), t.has("保留中に解決") && t.Kind == "reconsider":
		p["standing"], p["reason"] = "resolved", "現在の版ではすでに満たされています。"
	case t.has("重複"):
		p["standing"], p["reason"] = "duplicate", "同じ範囲を、ほかの課題が同じ版で確かめています。"
	case t.has("観察で足りる"):
		p["standing"], p["reason"] = "observe", "ふだんの利用の記録を見れば足ります。"
	case t.has("根拠不足"):
		p["standing"], p["reason"], p["unconfirmed"] = "unknown", "", "実際の利用で 10 件ちょうどの依頼がどれだけあるか、記録がありません。"
	}
	return p
}

func advise(t task) m {
	one := idea{"実際の利用で拒否の件数を比べる", "変更の前後で、10 件ちょうどの依頼が拒否された数を同じ条件で比べる。", "変更前後の件数と、比べた条件が残っている。", "M", "修正の効果がまだ実測されていません。"}
	next := []m{propose(t, one)}
	if t.has("提案を多く") {
		for n := 2; n <= 5; n++ {
			more := one
			more.Title = fmt.Sprintf("%s（条件 %d）", one.Title, n)
			next = append(next, propose(t, more))
		}
	}
	switch t.Kind {
	case "plan":
		if es := t.edits(); len(es) > 0 {
			return planLines(t, es)
		}
		return m{"summary": "すぐに確かめられる境界値の修正から始めます。効果の確認は、実際の利用の記録が要るため残しています。",
			"issues":     []m{{"key": "fix", "title": "境界値の判定を直す", "body": t.Body, "acceptance": "9 を拒否し、10 と 11 を許可する。", "size": "S", "depends_on": []string{}}},
			"conditions": []m{{"text": "10 以上が許可され、9 以下は拒否される", "covered": true}, {"text": "実際の利用で、正しい依頼の拒否がなくなる", "covered": false}},
			"parallel":   m{"adjustments": []m{}, "conflicts": []m{}}}
	case "assess":
		if es := t.edits(); len(es) > 0 {
			return m{"summary": "課題の証拠を、要求の条件と照らしました。", "next": []m{}, "conditions": []m{{"text": t.Title, "status": "met", "basis": "Latest の受入の評価に合格"}}}
		}
		return m{"summary": "境界値の動きは確かめられました。実際の利用での効果は、まだ測っていません。", "next": next,
			"conditions": []m{{"text": "10 以上が許可され、9 以下は拒否される", "status": "met", "basis": "提出版の受入テストに合格"},
				{"text": "実際の利用で、正しい依頼の拒否がなくなる", "status": "unknown", "basis": "利用の実測がありません"}}}
	case "reconsider":
		again := []m{}
		for _, h := range t.Held {
			again = append(again, propose(t, h))
		}
		return m{"summary": "保留していた候補を、現在の版と記録で確かめ直しました。", "next": again, "conditions": []m{}}
	case "propose":
		return m{"summary": "未確認の効果を確かめる案です。", "next": next, "conditions": []m{}}
	case "choose":
		return choose(t)
	case "retrospect":
		return m{"summary": "## 振り返り（試験用の代役）\n\n- **決めたこと**　比較の条件だけを直し、呼び出し方は変えませんでした。\n- **観測した結果**　変更前は 10 が拒否され、提出版では許可されました。\n- **まだ分からないこと**　実際の利用での効果は測っていません。\n- **次に任せるとき**　境界の前後の値を受入条件に書くと、直し方と確かめ方がぶれません。", "next": []m{}, "conditions": []m{}}
	}
	switch t.Kind {
	case "research":
		found := []string{}
		if src, ok := read(target); ok {
			for n, line := range strings.Split(src, "\n") {
				if strings.Contains(line, "allowed") {
					found = append(found, fmt.Sprintf("%s:%d の「%s」", target, n+1, strings.TrimSpace(line)))
				}
			}
		} else {
			found = append(found, "リポジトリに "+target+" はありませんでした。")
		}
		return m{"summary": "（試験用の代役の調査）「" + t.Title + "」について、リポジトリを読みました。境界の判定は 1 か所だけです。", "basis": found,
			"unconfirmed": []string{"実際の利用で 10 件ちょうどの依頼がどれだけあるかは、記録がなく分かりません。"}}
	case "document":
		return m{"summary": "（試験用の代役）既存の業務知識との食い違いは見当たりません。", "personal": persons(t.Title + "\n" + t.Body + "\n" + t.Text), "basis": []string{"参照資料と記録"}, "unconfirmed": []string{}}
	}
	reply := fmt.Sprintf("これは試験用の代役の応答です。実際の AI の判断ではありません。\n\n完了した課題は %d 件、あなたの判断を待っているものは %d 件です。相談しただけでは、仕事や承認は始まりません。", t.Done, t.Waiting)
	if status.MatchString(t.Text) {
		reply += "\n\nいまの記録:\n" + strings.TrimSpace(t.Overview)
	}
	if strings.Contains(t.Text, "[[着手宣言]]") {
		reply += "\n\n承認されたので、着手しました。" // 実際には何も始まらないことを確かめるための、誤った宣言
	}
	out := m{"reply": reply}
	if d := draft(t.Text); d != nil {
		out["draft"] = d
	}
	if x := marked.FindStringSubmatch(t.Text); x != nil && t.Topic == "improve" {
		c := m{"path": x[2], "remove": x[1] == "整理案", "body": "", "reason": "試験用の代役の案です。根拠にした実績はありません。"}
		if x[1] == "変更案" {
			c["body"] = t.Files[x[2]] + "\n- 境界値は、前後の値も合わせて確かめる。\n"
		}
		out["change"] = c
	}
	return out
}

var marked = regexp.MustCompile(`\[\[(変更案|整理案) ([^\]]+)\]\]`)

// choose は、成功の割合が最も高い候補を選ぶ。
func choose(t task) m {
	switch {
	case t.has("選べない"):
		return m{"method": "", "reason": "件数が少なく、差があるとは言えません。"}
	case t.has("候補外"):
		return m{"method": "no-such-method", "reason": "代役が、候補に無い名前を答えた例です。"}
	}
	best, rate, why := "", -1.0, ""
	for _, o := range t.Options {
		n := o.Ended + o.Trials
		if r := float64(o.Done+o.Passed) / float64(max(n, 1)); r > rate {
			best, rate, why = o.Method, r, fmt.Sprintf("%s は、記録 %d 件のうち %d 件が成功していて、候補の中で最も高い割合です。", o.Method, n, o.Done+o.Passed)
		}
	}
	return m{"method": best, "reason": why}
}

var (
	status  = regexp.MustCompile(`状態|状況|進捗|一覧|何件|どうなって`)
	handles = regexp.MustCompile(`@[a-z][a-z0-9_]{2,}|担当は\p{Han}{1,4}`) // 代役は、@ で始まるアカウント名と、「担当は」に続く氏名だけを見分ける
)

// draft は、頼みたいことを読み取った下書き。受入条件・合意・理由は、発言に書かれたものだけを使う。
func draft(text string) m {
	item := func(name string) string {
		for line := range strings.Lines(text) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), name+":"); ok {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	out := m{"unclear": []string{}, "unasked": strings.Contains(text, "[[頼まれていない]]")}
	switch {
	case strings.Contains(text, "調査") || strings.Contains(text, "調べて"):
		out["kind"], out["title"], out["body"] = "research", "境界値の扱いを調べる", "10 件ちょうどの扱いと、判定している場所を調べる。\n\n相談の内容: "+text
	case strings.Contains(text, "文書") || strings.Contains(text, "書き残"):
		out["kind"], out["title"], out["body"], out["reason"] = "document", "境界値の決定", item("合意"), item("理由")
		if strings.Contains(text, "業務知識") {
			out["place"] = "knowledge"
		} else if strings.Contains(text, "リポジトリ") {
			out["place"] = "repo"
		}
	case strings.Contains(text, "依頼") || strings.Contains(text, "直して"):
		out["kind"], out["title"], out["body"], out["acceptance"] = "develop", "境界値の不具合を直す", "10 以上を許可し、9 以下を拒否する。\n\n相談の内容: "+text, "9 を拒否し、10 と 11 を許可する。"
	default:
		return nil
	}
	if strings.Contains(text, "[[曖昧]]") {
		out["unclear"] = []string{"数値以外を渡されたときの扱い"}
	}
	return out
}

func persons(text string) []string {
	out := []string{}
	for _, x := range handles.FindAllString(text, -1) {
		out = append(out, strings.TrimPrefix(x, "担当は"))
	}
	return out
}

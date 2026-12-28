package e2e

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/view"
	"github.com/masanami/flywheel/next/internal/work"
)

// 会話からの依頼の試験。画面と同じ操作（order）を、別のプロセスの実物へ送る。

type placed struct {
	OK, Already                                               bool
	ID, ConversationID, RequestID, IssueID, DecisionID, RunID string
	Confirm                                                   *work.Confirm
}

func (a *app) order(body h) placed {
	a.t.Helper()
	body["action"] = "order"
	code, b := a.call("POST", "/api/action", body, nil)
	if code != 200 {
		a.t.Fatalf("%v → %d %s", body, code, b)
	}
	var r placed
	must(a.t, json.Unmarshal(b, &r))
	if r.OK == (r.Confirm != nil) {
		a.t.Fatalf("受けたのか確かめているのか分からない: %s", b)
	}
	return r
}

func (s state) message(id string) domain.Message {
	for _, m := range s.Messages {
		if m.ID == id {
			return m
		}
	}
	return domain.Message{}
}

func (s state) decision(id string) domain.Decision {
	for _, d := range s.Decisions {
		if d.ID == id {
			return d
		}
	}
	return domain.Decision{}
}

func (s state) report(order string) *domain.Message {
	for i, m := range s.Messages {
		if m.Report != nil && m.Report.Order == order {
			return &s.Messages[i]
		}
	}
	return nil
}

// reported は、依頼の結果が会話に返るのを待つ。
func (a *app) reported(order string) (state, domain.Message) {
	a.t.Helper()
	s := a.until(order+" の結果", func(s state) bool { return s.report(order) != nil })
	return s, *s.report(order)
}

func (a *app) knowledge() string {
	a.t.Helper()
	var b strings.Builder
	must(a.t, filepath.WalkDir(filepath.Join(a.dir, "knowledge"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		text, err := os.ReadFile(p)
		fmt.Fprintf(&b, "%s\n%s\n", p, text)
		return err
	}))
	return b.String()
}

// 相談で合意した題名・本文・受入条件が、転記せずにそのまま仕事になる。編集したら編集後の内容になる。同じ下書きからは 1 件だけ。
func TestOrderKeepsTheAgreedContent(t *testing.T) {
	t.Parallel()
	a := start(t)
	one, reply := a.talk(h{"text": "境界の不具合を直してほしい"})
	d := reply.Draft
	if d == nil || d.Acceptance == "" || len(a.state().Requests) != 0 {
		t.Fatalf("下書き = %+v", reply)
	}
	r := a.order(h{"draft": reply.ID, "conversationId": one.ConversationID})
	s := a.state()
	if q, i := s.request(r.RequestID), s.issue(r.IssueID); q.Title != d.Title || q.Body != d.Body || i.Title != d.Title || i.Body != d.Body || i.Acceptance != d.Acceptance {
		t.Errorf("登録された内容 = %+v %+v", q, i)
	}
	if m := s.message(r.ID); m.ConversationID != one.ConversationID || m.Order == nil || m.Order.IssueID != r.IssueID || s.message(reply.ID).Ordered != r.ID {
		t.Errorf("会話に残した依頼 = %+v", m)
	}
	if again := a.order(h{"draft": reply.ID, "order": h{"title": "別の題名"}}); !again.Already || again.IssueID != r.IssueID {
		t.Errorf("同じ下書きの 2 度目 = %+v", again)
	}

	_, reply = a.talk(h{"new": true, "text": "もう一度、直して"})
	edited := h{"kind": "develop", "title": "境界を直す（編集後）", "body": "編集した本文", "acceptance": "10 を許可する"}
	r = a.order(h{"draft": reply.ID, "order": edited, "exclusions": "公開 API は変えない"})
	s = a.state()
	if i, q := s.issue(r.IssueID), s.request(r.RequestID); i.Title != edited["title"] || i.Body != edited["body"] || i.Acceptance != edited["acceptance"] || q.Delegation.Exclusions != "公開 API は変えない" || len(s.Requests) != 2 {
		t.Errorf("編集後の登録 = %+v %+v", i, q)
	}
	// 完了すると、根拠と一緒に元の会話へ返る。課題は通常の検証を通る。
	s, m := a.reported(r.ID)
	if m.ConversationID != s.message(r.ID).ConversationID || m.Report.Status != domain.Done || len(m.Report.Basis) < 3 || m.Report.Revision == "" || !strings.Contains(m.Text, map[bool]string{true: "Latest の版", false: "元のリポジトリには反映していません"}[a.latest]) {
		t.Errorf("結果 = %+v %+v", m, m.Report)
	}
	// 課題に分ける依頼でも、合意した受入条件が要求と達成の目安に残る。
	big := a.order(h{"new": true, "order": h{"kind": "develop", "title": "境界をまとめて直す", "body": "一覧と詳細", "acceptance": "固有の確認事項"}, "plan": true})
	s = a.until("計画", func(s state) bool { return s.request(big.RequestID).Planned })
	if q := s.request(big.RequestID); q.Acceptance != "固有の確認事項" || !slices.ContainsFunc(q.Conditions, func(c domain.Condition) bool { return strings.Contains(c.Text, "固有の確認事項") }) {
		t.Errorf("課題に分ける依頼 = %+v", q)
	}
	for _, r := range s.Activities {
		if r.Kind == domain.KindPlan && r.RequestID == big.RequestID {
			if b, err := os.ReadFile(filepath.Join(a.dir, "attempts", a.detail(r.ID).Attempts[0].ID, "prompt.md")); err != nil || !strings.Contains(string(b), "合意した受入条件:\n固有の確認事項") {
				t.Errorf("計画への依頼 = %v %s", err, b)
			}
		}
	}
	a.refused(h{"action": "order", "draft": one.ID}, 400)
	a.refused(h{"action": "order", "draft": reply.ID, "conversationId": one.ConversationID}, 409)
	a.refused(h{"action": "order", "text": " "}, 400)
	a.refused(h{"action": "order", "order": h{"kind": "deploy", "title": "公開する"}}, 400)
}

// 相談の中の賛同や、AI が着手を宣言した応答では、仕事の登録も着手も承認も起きない。
func TestConsentInConsultationStartsNothing(t *testing.T) {
	t.Parallel()
	a := start(t)
	ask := a.do(fix(h{"ask": true}))
	a.until("判断", func(s state) bool { return s.open(domain.AskStart) != nil })
	one, _ := a.talk(h{"text": "境界の不具合を直してほしい"})
	_, reply := a.talk(h{"conversationId": one.ConversationID, "text": "それでお願いします。承認します [[着手宣言]]"})
	if !strings.Contains(reply.Text, "着手しました") {
		t.Fatalf("宣言 = %q", reply.Text)
	}
	time.Sleep(time.Second)
	if s := a.state(); len(s.Requests) != 1 || len(s.Issues) != 1 || len(s.Runs) != 0 || s.open(domain.AskStart) == nil || s.issue(ask.IssueID).Status != domain.Todo {
		t.Errorf("相談で仕事が動いた: %+v %+v", s.Requests, s.Runs)
	}
}

// 対象や意図が曖昧なら、登録の前に確かめる。確かめたことを示すまで、何も登録しない。
func TestUnclearOrderIsConfirmedFirst(t *testing.T) {
	t.Parallel()
	a := start(t)
	one, reply := a.talk(h{"text": "境界の不具合を直してほしい [[曖昧]]"})
	for _, body := range []h{
		{"conversationId": one.ConversationID, "text": "それでお願いします"},
		{"conversationId": one.ConversationID, "text": "10 件ちょうどは許可されますか？"},
		{"draft": reply.ID},
	} {
		body["key"] = fmt.Sprint(body)
		r := a.order(body)
		if r.Confirm == nil || len(r.Confirm.Doubts) == 0 || r.IssueID != "" {
			t.Errorf("%v = %+v", body, r)
		}
		if _, free := body["text"]; free && !slices.Equal(r.Confirm.Drafts, []string{reply.ID}) {
			t.Errorf("下書きの候補 = %+v", r.Confirm)
		}
	}
	if s := a.state(); len(s.Requests)+len(s.Issues) != 0 || len(s.Messages) != 2 {
		t.Fatalf("確かめる前に登録した: %+v", s.Requests)
	}
	r := a.order(h{"draft": reply.ID, "confirmed": true})
	if s := a.state(); len(s.Requests) != 1 || s.issue(r.IssueID).Title != reply.Draft.Title {
		t.Errorf("確かめた後 = %+v", r)
	}
	r = a.order(h{"new": true, "text": "一覧に件数の列を加える\n受入条件: 件数が見える"})
	if i := a.state().issue(r.IssueID); i.Title != "一覧に件数の列を加える" || i.Acceptance != "件数が見える" {
		t.Errorf("はっきりした依頼 = %+v", i)
	}
}

// 連打、応答の途絶、管理側の異常終了と再起動、鍵を失った送り直しが重なっても、同じ依頼は 1 件だけ登録される。
func TestOrderIsRegisteredOnce(t *testing.T) {
	t.Parallel()
	a := start(t)
	for n, body := range []h{
		{"key": "text", "new": true, "text": "境界の判定を直す"},
		{"key": "research", "new": true, "order": h{"kind": "research", "title": "[[待機]] 境界を調べる", "body": "[[待機]]"}},
	} {
		var wg sync.WaitGroup
		ids := make([]placed, 6)
		for i := range ids {
			wg.Go(func() {
				b := h{}
				for k, v := range body {
					b[k] = v
				}
				ids[i] = a.order(b)
			})
		}
		wg.Wait()
		a.kill()
		a.serve()
		again := a.order(body)
		for _, r := range ids {
			if r.ID != again.ID || !again.Already {
				t.Errorf("%d: 送り直し = %+v %+v", n, r, again)
			}
		}
		delete(body, "key") // 画面を読み直して、鍵を失った
		if r := a.order(body); r.Confirm == nil || !strings.Contains(r.Confirm.Doubts[0], "終わっていません") {
			t.Errorf("%d: 鍵の無い送り直し = %+v", n, r)
		}
	}
	_, reply := a.talk(h{"new": true, "text": "別の不具合も直して"})
	var wg sync.WaitGroup
	for i := range 6 { // 鍵の違う連打。複数のタブから同じ下書きを押した
		wg.Go(func() { a.order(h{"key": fmt.Sprint("tab", i), "draft": reply.ID}) })
	}
	wg.Wait()
	s := a.state()
	research := 0
	for _, r := range s.Activities {
		if r.Kind == domain.KindResearch {
			research++
		}
	}
	if len(s.Requests) != 2 || len(s.Issues) != 2 || research != 1 {
		t.Errorf("登録 %d 件、課題 %d 件、調査 %d 件", len(s.Requests), len(s.Issues), research)
	}
}

// 状態の照会には、記録と同じ答えが返る。照会で、仕事の記録は変わらない。
func TestQueriesMatchTheRecords(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"title": "境界値を直す"}))
	a.done(r.IssueID)
	a.do(h{"action": "record", "title": "いつか一覧を速くする"})
	a.do(h{"action": "proposals", "limit": 3})
	before := a.until("達成", func(s state) bool { return s.request(r.RequestID).Status == domain.Achieved })
	_, reply := a.talk(h{"text": "いまの仕事の状態は？"})
	for _, want := range []string{"R-1「境界値を直す」: 達成（課題: 完了 1）", "R-2「いつか一覧を速くする」: 検討中", "要求は 2 件: 検討中 1、達成 1", "上限 3 件", "判断待ちは 0 件", "自律実行: 動作中"} {
		if !strings.Contains(reply.Text, want) {
			t.Errorf("答えに %q が無い: %s", want, reply.Text)
		}
	}
	after := a.state()
	if !reflect.DeepEqual(before.Requests, after.Requests) || !reflect.DeepEqual(before.Issues, after.Issues) || !reflect.DeepEqual(before.Decisions, after.Decisions) || !reflect.DeepEqual(before.Settings, after.Settings) {
		t.Error("照会で記録が変わった")
	}
}

// 調査は SV の実行として記録され、根拠・未確認点・結果が元の会話に返る。失敗と中断も会話で分かる。
func TestResearchReturnsToTheConversation(t *testing.T) {
	t.Parallel()
	a := start(t)
	one, reply := a.talk(h{"text": "境界の扱いを調べて"})
	if reply.Draft == nil || reply.Draft.Kind != domain.OrderResearch {
		t.Fatalf("下書き = %+v", reply.Draft)
	}
	r := a.order(h{"draft": reply.ID})
	s, m := a.reported(r.ID)
	if m.ConversationID != one.ConversationID || m.Report.Status != domain.Done || len(m.Report.Basis) == 0 || !strings.Contains(m.Report.Basis[0], "limit.py:1") || len(m.Report.Unconfirmed) == 0 {
		t.Errorf("結果 = %+v %+v", m, m.Report)
	}
	i := slices.IndexFunc(s.Activities, func(x view.Run) bool { return x.ID == r.RunID })
	if i < 0 || s.Activities[i].Kind != domain.KindResearch || s.Activities[i].Status != domain.Done || s.Activities[i].Summary == "" || len(s.Requests) != 0 {
		t.Errorf("実行の記録 = %+v", s.Activities)
	}
	// 結果は、続きの相談でも使える。
	if _, reply = a.talk(h{"conversationId": one.ConversationID, "text": "調査の状況は？"}); !strings.Contains(reply.Text, r.RunID+" 調査「境界値の扱いを調べる」: 完了") {
		t.Errorf("続きの相談 = %q", reply.Text)
	}

	bad := a.order(h{"conversationId": one.ConversationID, "order": h{"kind": "research", "title": "失敗する調査", "body": "[[調査失敗]]"}})
	if _, m = a.reported(bad.ID); m.Report.Status != domain.Failed || !strings.Contains(m.Text, "終えられませんでした") || !strings.Contains(m.Text, "代役が、調査の失敗を示しています") {
		t.Errorf("失敗 = %q %+v", m.Text, m.Report)
	}

	slow := a.order(h{"conversationId": one.ConversationID, "order": h{"kind": "research", "title": "長い調査", "body": "[[待機]]"}})
	run := func(s state) view.Run {
		return s.Activities[slices.IndexFunc(s.Activities, func(x view.Run) bool { return x.ID == slow.RunID })]
	}
	a.until("調査の開始", func(s state) bool { return len(run(s).Active) == 1 })
	a.do(h{"action": "pause"})
	a.until("全体の停止", func(s state) bool {
		return run(s).Status == domain.Paused && strings.Contains(run(s).Wait, "停止中")
	})
	a.do(h{"action": "resume"})
	a.until("再開", func(s state) bool { return len(run(s).Active) == 1 })
	a.do(h{"action": "stop-order", "id": slow.RunID})
	if x := a.do(h{"action": "stop-order", "id": slow.RunID}); !x.Already {
		t.Error("止めた調査をもう一度止めた")
	}
	s, m = a.reported(slow.ID)
	if m.Report.Status != domain.Cancelled || run(s).Status != domain.Cancelled {
		t.Errorf("中断 = %+v", m)
	}
	a.until("処理の停止", func(s state) bool { return len(run(s).Active) == 0 })
	a.refused(h{"action": "stop-order", "id": "E-1"}, 400)
}

// 業務知識には、利用者が確かめた合意と理由だけが残る。個人情報と会話の写しは残らない。
func TestKnowledgeKeepsOnlyTheAgreement(t *testing.T) {
	t.Parallel()
	a := start(t)
	one, _ := a.talk(h{"text": "昨日は雨で、山本さん（yamamoto@example.com）と境界の話をした"})
	_, reply := a.talk(h{"conversationId": one.ConversationID, "text": "決めたことを業務知識の文書に残したい\n合意: 山本さんと、10 件ちょうどは許可すると決めた（担当 @yamamoto_k）\n理由: 案内の「10 件以上」と合わせるため。連絡先は 090-1234-5678"})
	r := a.order(h{"draft": reply.ID})
	if r.Confirm == nil || !strings.Contains(strings.Join(r.Confirm.Doubts, ""), "個人情報") || strings.Contains(fmt.Sprint(r.Confirm.Order), "1234") {
		t.Fatalf("個人情報の確認 = %+v", r)
	}
	r = a.order(h{"draft": reply.ID, "confirmed": true})
	s, m := a.reported(r.ID)
	kept := a.knowledge()
	for _, want := range []string{"10 件ちょうどは許可すると決めた", "案内の「10 件以上」と合わせるため", m.Report.File, r.RunID} {
		if !strings.Contains(kept, want) {
			t.Errorf("業務知識に %q が無い:\n%s", want, kept)
		}
	}
	for _, no := range []string{"山本", "yamamoto", "1234", "雨", "残したい", "代役"} {
		if strings.Contains(kept, no) {
			t.Errorf("業務知識に %q が残った:\n%s", no, kept)
		}
	}
	if m.Report.Status != domain.Done || m.ConversationID != one.ConversationID || len(m.Report.Basis) == 0 || !strings.Contains(m.Text, "除きました") || len(s.Issues) != 0 {
		t.Errorf("結果 = %q %+v", m.Text, m.Report)
	}
	if o := s.message(r.ID).Order; strings.Contains(fmt.Sprint(o), "yamamoto") {
		t.Errorf("依頼の控え = %+v", o)
	}

	// 題名にだけある個人情報も除く。安全に除けない 1 文字の氏名は、残さずに書き直しを頼む。
	knowledge := func(title, body string) h {
		return h{"action": "order", "new": true, "order": h{"kind": "document", "title": title, "body": body, "reason": "案内と合わせるため", "place": "knowledge"}}
	}
	if _, m = a.reported(a.order(knowledge("@sasaki_t の決定", "9 件は拒否する")).ID); m.Report.Status != domain.Done || strings.Contains(a.knowledge(), "sasaki") {
		t.Errorf("題名の個人情報 = %q\n%s", m.Text, a.knowledge())
	}
	kept = a.knowledge()
	if _, m = a.reported(a.order(knowledge("林道の決定", "11 件も許可する。担当は林")).ID); m.Report.Status != domain.Failed || !strings.Contains(m.Text, "「林」") || a.knowledge() != kept {
		t.Errorf("1 文字の氏名 = %q", m.Text)
	}
	// 1 往復だけの会話の全文も、新しい会話から頼んでも、写しとして断る。
	const cold = "今日は寒い。12 件はどうする？"
	_, back := a.talk(h{"new": true, "text": cold})
	if msg := a.refused(knowledge("短い会話", cold+"\n"+back.Text), 400); !strings.Contains(msg, "写し") {
		t.Errorf("短い会話の写し = %s", msg)
	}

	// 調査を頼んで結果を受け取っただけの会話も、全文は写しとして断る。結果から決めたことは残せる。空白を挟んだ氏名も、一般の言葉と同じ文字で終わる氏名も除く。
	s, m = a.reported(a.order(h{"new": true, "text": "境界値の扱いを調べる", "order": h{"kind": "research"}}).ID)
	if msg := a.refused(knowledge("調査の全文", s.message(m.Report.Order).Text+"\n"+m.Text), 400); !strings.Contains(msg, "写し") {
		t.Errorf("依頼と結果の写し = %s", msg)
	}
	wide := knowledge("調査からの決定", "山本　太郎　さんと佐藤健一さんの案で 13 件も許可する")
	wide["confirmed"] = true
	if _, m = a.reported(a.order(wide).ID); m.Report.Status != domain.Done || strings.ContainsAny(a.knowledge(), "佐藤健郎") || strings.Contains(a.knowledge(), "山本") || !strings.Contains(a.knowledge(), "13 件も許可する") {
		t.Errorf("敬称の付いた氏名 = %+v\n%s", m, a.knowledge())
	}
	// 敬称の後に別の言葉が続く氏名、漢字の姓とカタカナの名、全角の番号、見出しに続く番号、国番号と (0) を併記した番号も除き、似た一般の言葉は残す。
	forms := knowledge("書き方の違う個人情報", "鈴木次郎氏名義の申請は、渡辺ハナさん（０９０－１２３４－５６７８、ｊｉｒｏ＠ｅｘａｍｐｌｅ．ｃｏｍ）が受ける。ＴＥＬ070-2345-6789 と＋８１（０）８０－３４５６－７８９１は控え。申請者氏名の欄は残し、１４件も許可する")
	forms["confirmed"] = true
	if _, m = a.reported(a.order(forms).ID); m.Report.Status != domain.Done || strings.ContainsAny(a.knowledge(), "鈴渡ハ０＠＋") || strings.Contains(a.knowledge(), "2345") || !strings.Contains(a.knowledge(), "申請者氏名の欄は残し、１４件も許可する") {
		t.Errorf("書き方の違う個人情報 = %+v\n%s", m, a.knowledge())
	}
	// 隣の数字とつながる番号、電話番号の後のカード番号、ピリオドや空白を挟んだ区切り、数字の組を含む鍵も、全体を除く。1 行目から作る題名にも、番号の一部を残さない。
	fakeToken := fmt.Sprintf("xoxb-%[1]d-%[1]d-abcdefghijklmnop", int64(765_432_109_876))
	lines := "合意: 窓口はTEL090-7654\n3218とする。受付001\n03 - 7654 - 3217 と 03.7654.3216、TEL03-7654-3215 4929 7654 9292 9393 と受付002 4929-7654-9292-9393、鍵 " + fakeToken + " は使わない\n理由: 窓口を一本化して、１５件も許可するため"
	if _, m = a.reported(a.order(h{"action": "order", "new": true, "text": lines, "confirmed": true, "order": h{"kind": "document", "place": "knowledge"}}).ID); m.Report.Status != domain.Done ||
		strings.Contains(a.knowledge(), "7654") || strings.Contains(a.knowledge(), "321") || strings.Contains(a.knowledge(), "xoxb") || strings.Contains(a.knowledge(), "abcdef") || strings.Contains(a.knowledge(), "9292") || strings.Contains(a.knowledge(), "9393") || !strings.Contains(a.knowledge(), "受付001") || !strings.Contains(a.knowledge(), "受付002") || !strings.Contains(a.knowledge(), "１５件も許可する") {
		t.Errorf("隣とつながる番号 = %+v\n%s", m, a.knowledge())
	}
	// 自由な文章の 1 行目が題名になり、カード番号が題名と合意に分かれても、どちらにも残さない。種別に続く番号と、改行したカード番号の隣の年も確かめる。
	const split = "カードは 5454 8383\n8383 6161 を失効させる。VISA5454-8383-8383-6162 と 5454\n8383 8383 6163 2031年までの分、受付090 5454 8383\n8383 6164 も止める。SKU7171 は残す\n理由: 番号を変更するため"
	if _, m = a.reported(a.order(h{"action": "order", "new": true, "text": split, "confirmed": true, "order": h{"kind": "document", "place": "knowledge"}}).ID); m.Report.Status != domain.Done ||
		strings.Contains(a.knowledge(), "5454") || strings.Contains(a.knowledge(), "8383") || strings.Contains(a.knowledge(), "616") || !strings.Contains(a.knowledge(), "2031年までの分") || !strings.Contains(a.knowledge(), "SKU7171 は残す") {
		t.Errorf("分かれたカード番号 = %+v\n%s", m, a.knowledge())
	}
	kept = a.knowledge()

	// 理由の無い合意は、AI に補わせずに尋ねる。確認を読んだだけでは登録しない。
	doc := h{"kind": "document", "title": "上限の決定", "body": "上限は 100 件にする", "place": "knowledge"}
	if r := a.order(h{"order": doc}); r.Confirm == nil || !r.Confirm.Lacks {
		t.Errorf("理由の無い合意 = %+v", r)
	}
	a.refused(h{"action": "order", "order": doc, "confirmed": true}, 400)
	// 会話の写しは断る。
	var said []string
	for _, x := range a.state().Messages {
		if x.Report == nil {
			said = append(said, x.Text)
		}
	}
	if len(said) < 3 {
		t.Fatal("会話が短い")
	}
	if msg := a.refused(h{"action": "order", "conversationId": one.ConversationID, "confirmed": true, "order": h{"kind": "document", "title": "写し", "body": strings.Join(said, "\n"), "reason": "記録のため", "place": "knowledge"}}, 400); !strings.Contains(msg, "会話") {
		t.Errorf("会話の写し = %s", msg)
	}
	if a.knowledge() != kept {
		t.Error("断った依頼で業務知識が変わった")
	}
}

// リポジトリの文書は、通常の課題として受入テストとレビューを通る。仕事の委譲に含まれなければ、始めずに待つ。
func TestRepositoryDocumentsFollowTheDelegation(t *testing.T) {
	t.Parallel()
	a := start(t)
	doc := func(title string) h {
		return h{"kind": "document", "title": title, "body": "10 件ちょうどは許可する", "reason": "案内と合わせるため", "place": "repo"}
	}
	r := a.order(h{"order": doc("境界の決定")})
	s, m := a.reported(r.ID)
	run := s.runs(r.IssueID)[0]
	if text := a.show(run.Revision, "docs/decisions.md"); !strings.Contains(text, "10 件ちょうどは許可する") || !strings.Contains(text, "案内と合わせるため") {
		t.Errorf("文書 = %q", text)
	}
	var kinds []string
	for _, e := range run.Evidence {
		kinds = append(kinds, e.Kind+":"+e.Verdict)
	}
	if !slices.Contains(kinds, "before:fail") || !slices.Contains(kinds, "after:pass") || !slices.Contains(kinds, a.verifier()+":pass") || m.Report.Status != domain.Done || len(m.Report.Unconfirmed) == 0 || a.knowledge() != "" {
		t.Errorf("検証 = %v %+v", kinds, m.Report)
	}
	if head := git(t, a.repo, "show", "HEAD:limit.py"); !strings.Contains(head, "n > 10") {
		t.Error("元のリポジトリが変わった")
	}

	// 依頼した課題だけを任せた仕事についての会話では、範囲の外なので尋ねる。
	base := a.do(fix(h{"title": "境界値を直す"}))
	a.done(base.IssueID)
	a.do(h{"action": "proposals", "paused": true}) // 頼まれた文書の更新は、自動提案の休止に掛からない
	r = a.order(h{"kind": "request", "targetId": base.RequestID, "order": doc("範囲の外の文書")})
	time.Sleep(500 * time.Millisecond)
	s = a.state()
	d := s.decision(r.DecisionID)
	if d.Status != domain.Open || d.Kind != domain.AskProposal || d.Origin != domain.OriginUser || r.IssueID != "" || len(s.Issues) != 2 || s.report(r.ID) != nil {
		t.Fatalf("委譲の外の文書が始まった: %+v %+v", r, s.Issues)
	}
	a.do(h{"action": "answer", "id": d.ID, "answer": "approve"})
	if s, m = a.reported(r.ID); m.Report.Status != domain.Done || len(s.Issues) != 3 {
		t.Errorf("採用した後 = %+v", m)
	}
	// その仕事の委譲に従うので、効かない指定を受けたことにしない。
	a.refused(h{"action": "order", "kind": "request", "targetId": base.RequestID, "order": doc("指定のある文書"), "ask": true}, 400)
	r = a.order(h{"kind": "request", "targetId": base.RequestID, "order": doc("見送る文書")})
	a.do(h{"action": "answer", "id": r.DecisionID, "answer": "reject"})
	if _, m = a.reported(r.ID); m.Report.Status != domain.Declined {
		t.Errorf("見送り = %+v", m)
	}

	// 追加も任せた仕事なら、そのまま加わる。除外事項があれば尋ねる。
	wide := a.do(fix(h{"title": "広く任せる [[待機]]", "body": "10 件ちょうどを許可する [[待機]]", "scope": "request"}))
	if r = a.order(h{"kind": "request", "targetId": wide.RequestID, "order": doc("範囲の中の文書")}); r.IssueID == "" || r.RequestID != wide.RequestID || a.state().request(wide.RequestID).Added != 0 {
		t.Errorf("委譲の中の文書 = %+v", r)
	}
	a.do(h{"action": "scope", "id": wide.RequestID, "exclusions": "文書は変えない"})
	if r = a.order(h{"kind": "request", "targetId": wide.RequestID, "order": doc("除外した文書")}); r.DecisionID == "" || r.IssueID != "" {
		t.Errorf("除外事項のある仕事 = %+v", r)
	}
	// 判断カードの会話でも、元の仕事の委譲に従う。
	if r = a.order(h{"kind": "decision", "targetId": r.DecisionID, "order": doc("判断からの文書")}); r.DecisionID == "" || r.IssueID != "" || r.RequestID != wide.RequestID {
		t.Errorf("判断の会話から = %+v", r)
	}
	// 見送った仕事の会話からでも、元の制限は外れない。引き継いだ新しい仕事にして、着手の前に尋ねる。
	a.do(h{"action": "scope", "id": wide.RequestID, "protected": []string{"docs/**"}})
	a.do(h{"action": "decline", "id": wide.RequestID})
	r = a.order(h{"kind": "request", "targetId": wide.RequestID, "order": doc("見送った仕事の文書")})
	time.Sleep(500 * time.Millisecond)
	s = a.state()
	if q := s.request(r.RequestID); r.RequestID == wide.RequestID || q.Delegation.Exclusions != "文書は変えない" || !slices.Equal(q.Delegation.Protected, []string{"docs/**"}) || r.DecisionID == "" || s.issue(r.IssueID).Status != domain.Todo {
		t.Errorf("見送った仕事から = %+v %+v", r, q.Delegation)
	}
	// 記録しただけの大きな仕事の文書を採用しても、始まるのはその課題だけ。結果は会話に返り、仕事は任せたときに計画から始まる。
	big := a.do(h{"action": "record", "title": "まだ任せない仕事", "body": "一覧と詳細", "plan": true})
	r = a.order(h{"kind": "request", "targetId": big.RequestID, "order": doc("先に残す文書")})
	left := a.order(h{"kind": "request", "targetId": big.RequestID, "order": doc("後で見送る文書")})
	a.do(h{"action": "answer", "id": r.DecisionID, "answer": "approve"})
	s, m = a.reported(r.ID)
	if q := s.request(big.RequestID); q.Status != domain.Considering || q.Delegation != nil || m.Report.Status != domain.Done || s.message(r.ID).Order.RequestID == big.RequestID ||
		slices.ContainsFunc(s.Issues, func(i domain.Issue) bool { return i.RequestID == big.RequestID }) {
		t.Errorf("記録しただけの仕事が始まった: %+v %+v", q, m)
	}
	for _, x := range s.Activities {
		if x.RequestID == big.RequestID {
			t.Errorf("記録しただけの仕事の実行 = %+v", x)
		}
	}
	a.do(h{"action": "delegate", "id": big.RequestID})
	a.do(h{"action": "answer", "id": left.DecisionID, "answer": "reject"})
	a.until("計画", func(s state) bool { return s.request(big.RequestID).Planned })
	// 追加の課題まで任せて達成した仕事の文書を採用しても、元の仕事は再開せず、文書の課題だけで終わる。
	closed := a.do(fix(h{"title": "達成する仕事", "scope": "request"}))
	a.done(closed.IssueID)
	if a.state().request(closed.RequestID).Status != domain.Achieved {
		a.do(h{"action": "achieve", "id": closed.RequestID})
	}
	r = a.order(h{"kind": "request", "targetId": closed.RequestID, "order": doc("達成した仕事の文書")})
	before := a.state()
	a.do(h{"action": "answer", "id": r.DecisionID, "answer": "approve"})
	a.reported(r.ID)
	time.Sleep(2 * time.Second)
	s = a.state()
	own := s.message(r.ID).Order.RequestID
	added := map[string]int{} // 増えた課題を、仕事ごとに数える。先に任せた big は、並行して計画から進んでいる
	for _, i := range s.Issues {
		if before.issue(i.ID).ID == "" {
			added[i.RequestID]++
		}
	}
	delete(added, big.RequestID)
	if s.request(closed.RequestID).Status != domain.Achieved || own == closed.RequestID || !reflect.DeepEqual(added, map[string]int{own: 1}) {
		t.Errorf("達成した仕事が再開した: %+v 増えた課題 %v", s.request(closed.RequestID), added)
	}
	// 着手のたびに確かめる設定は、会話からの依頼にも効く。
	set := a.state().Settings
	set.Mode = "careful"
	a.do(h{"action": "settings", "settings": set})
	if r = a.order(h{"new": true, "order": doc("確かめてから始める文書")}); r.DecisionID == "" || a.state().issue(r.IssueID).Status != domain.Todo {
		t.Errorf("控えめな設定 = %+v", r)
	}
}

// 自動提案の休止中や上限でも、明示した依頼は受ける。頼まれていない仕事の下書きは、休止と上限を迂回しない。
func TestOrdersAndTheProposalLimit(t *testing.T) {
	t.Parallel()
	a := start(t)
	_, reply := a.talk(h{"text": "不具合を直して [[頼まれていない]]"})
	if reply.Draft == nil || !reply.Draft.Unasked {
		t.Fatalf("空きがあるときの下書き = %+v", reply)
	}
	a.do(h{"action": "proposals", "paused": true})
	_, reply = a.talk(h{"text": "不具合を直して [[頼まれていない]]"})
	if reply.Draft != nil || !strings.Contains(reply.Reason, "自動提案") {
		t.Errorf("休止中の下書き = %+v", reply)
	}
	_, reply = a.talk(h{"text": "不具合を直して"})
	r := a.order(h{"draft": reply.ID})
	a.done(r.IssueID)
	a.reported(r.ID)
	x := a.order(h{"order": h{"kind": "research", "title": "境界を調べる", "body": "場所"}})
	a.reported(x.ID)
	x = a.order(h{"order": h{"kind": "document", "title": "境界の決定", "body": "10 件ちょうどは許可する", "reason": "案内と合わせるため", "place": "knowledge"}})
	if _, m := a.reported(x.ID); m.Report.Status != domain.Done || m.Report.File == "" || strings.Contains(m.Text, "除きました") {
		t.Errorf("記録 = %q %+v", m.Text, m.Report)
	}
	if s := a.state(); s.Proposals.Open != 0 || !s.Proposals.Paused || len(s.Requests) != 1 {
		t.Errorf("提案の設定 = %+v", s.Proposals)
	}
}

// 調査と記録も、書けない権限で起動する。会話のやり取りは渡さない。
func TestInquiriesAreReadOnly(t *testing.T) {
	t.Parallel()
	eachCLI(t, func(t *testing.T, cli string) {
		bin, args := stubs(t)
		a := start(t, args...)
		a.advisor(cli)
		one, _ := a.talk(h{"text": "内緒の雑談"})
		var runs []string
		for _, o := range []h{{"kind": "research", "title": "境界を調べる", "body": "場所"}, {"kind": "document", "title": "決定", "body": "10 を許可", "reason": "案内と合わせる", "place": "knowledge"}} {
			r := a.order(h{"conversationId": one.ConversationID, "order": o})
			if _, m := a.reported(r.ID); m.Report.Status != domain.Done {
				t.Fatalf("%v = %q", o, m.Text)
			}
			runs = append(runs, r.RunID)
		}
		for _, id := range runs {
			at := a.detail(id).Attempts[0]
			b, err := os.ReadFile(filepath.Join(a.dir, "attempts", at.ID, "spec.json"))
			must(t, err)
			spec := string(b)
			if cli == "codex" && !strings.Contains(spec, "read-only") || cli == "claude" && (!strings.Contains(spec, `"dontAsk"`) || !strings.Contains(spec, `"Read,Grep,Glob,Bash"`) || strings.Contains(spec, "acceptEdits")) {
				t.Errorf("起動の権限 = %s", spec)
			}
			prompt, err := os.ReadFile(filepath.Join(a.dir, "attempts", at.ID, "prompt.md"))
			must(t, err)
			if strings.Contains(string(prompt), "内緒の雑談") || !strings.Contains(string(prompt), "依頼の内容") {
				t.Errorf("渡した依頼 = %s", prompt)
			}
		}
		if n := len(talks(t, bin, "say")); n != 1 {
			t.Errorf("依頼が会話のハーネスに届いた: %d 回", n)
		}
		// 依頼と結果は、続きの発言に記録として添える。
		a.talk(h{"conversationId": one.ConversationID, "text": "結果は？"})
		if p := talks(t, bin, "say")[1].Prompt; !strings.Contains(p, "この会話から利用者が出した依頼と結果") || !strings.Contains(p, "境界を調べる") {
			t.Errorf("続きの依頼 = %q", p)
		}
	})
}

// 依頼から始めた会話でも相談を続けられる。会話を分ける前の相談からの依頼は、引き継いだ会話に入る。
func TestOrderCanOpenAConversation(t *testing.T) {
	t.Parallel()
	_, args := stubs(t)
	a := start(t, args...)
	a.edit(func(tx *store.Tx) error {
		q := domain.Message{Role: "user", Text: "昔の相談", Status: "answered", At: tx.Now()}
		r := domain.Message{Role: "ai", Text: "昔の応答", Draft: &domain.Draft{Title: "昔の下書き", Body: "本文"}, At: tx.Now()}
		if err := store.Insert(tx, &q); err != nil {
			return err
		}
		return store.Insert(tx, &r)
	})
	r := a.order(h{"new": true, "kind": "improve", "order": h{"kind": "research", "title": "方法ごとの差を調べる"}})
	a.reported(r.ID)
	said, reply := a.talk(h{"conversationId": r.ConversationID, "text": "続き"})
	if said.ConversationID != r.ConversationID || reply.Text != "条件: 続き / 発言 1 件" {
		t.Errorf("依頼から始めた会話 = %+v %q", said, reply.Text)
	}
	old := a.order(h{"draft": "M-2"})
	if s := a.state(); old.IssueID == "" || !s.message(old.ID).Carry || s.message("M-2").Ordered != old.ID {
		t.Errorf("前の版の下書き = %+v", old)
	}
	if next, _ := a.talk(h{"conversationId": "past::", "text": "続ける"}); next.ConversationID != old.ConversationID {
		t.Errorf("引き継いだ会話 = %+v", next)
	}
}

// 止めている間に頼んだ調査と記録は、仕事を見送ると、再開しても始まらない。除外事項は、残す前に確かめる。
func TestDeclinedWorkWritesNoKnowledge(t *testing.T) {
	t.Parallel()
	a := start(t)
	a.do(h{"action": "pause"})
	base := a.do(fix(h{"exclusions": "料金には触れない"}))
	note := func(title string) h {
		return h{"kind": "request", "targetId": base.RequestID, "order": h{"kind": "document", "title": title, "body": "10 件ちょうどは許可する", "reason": "案内と合わせるため", "place": "knowledge"}}
	}
	body := note("見送る決定")
	if r := a.order(body); r.Confirm == nil || !strings.Contains(strings.Join(r.Confirm.Doubts, ""), "料金には触れない") {
		t.Fatalf("除外事項の確認 = %+v", r)
	}
	body["confirmed"] = true
	if r := a.order(body); r.Confirm == nil || r.RunID != "" {
		t.Fatalf("除外事項を見た印の無い依頼を受けた = %+v", r)
	}
	body["checked"] = "料金には触れない"
	doc := a.order(body)
	research := a.order(h{"kind": "request", "targetId": base.RequestID, "order": h{"kind": "research", "title": "境界を調べる", "body": "場所"}})
	a.do(h{"action": "decline", "id": base.RequestID})
	a.do(h{"action": "resume"})
	for _, id := range []string{doc.ID, research.ID} {
		if _, m := a.reported(id); m.Report.Status != domain.Cancelled || !strings.Contains(m.Text, "見送った") {
			t.Errorf("見送りの知らせ = %+v %+v", m, m.Report)
		}
	}
	time.Sleep(time.Second)
	if kept := a.knowledge(); kept != "" {
		t.Errorf("見送った後の業務知識 = %s", kept)
	}
	// 見送った後に改めて頼めば、受け付ける。
	body = note("改めて頼む決定")
	body["confirmed"], body["checked"] = true, "料金には触れない"
	if _, m := a.reported(a.order(body).ID); m.Report.Status != domain.Done || !strings.Contains(a.knowledge(), "改めて頼む決定") {
		t.Errorf("改めて頼んだ記録 = %+v", m)
	}
}

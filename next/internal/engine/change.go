package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/method"
	"github.com/masanami/flywheel/next/internal/store"
	screen "github.com/masanami/flywheel/next/internal/view"
	"github.com/masanami/flywheel/next/internal/work"
)

// 改善の相談で AI が書いた変更案を、利用者が採ったときだけ反映する。AI には書き込みの権限を渡さない。
// 反映できるのは、開発方法の設定と指示文、業務知識だけ。リポジトリの中のもの（スキルなど）は、検証を伴う通常の依頼で変える。

// inside は、保存先の中だけを読み書きする入口。リンクで外を指すものは os.Root が拒む。
func (e *Engine) inside() (*os.Root, error) { return os.OpenRoot(e.Dir) }

// unlinked は、保存先から path までの途中にリンクが無いことを確かめる。
// 保存先の中を指すリンクでも、業務知識の案で開発方法を変えるなど、場所ごとの検査を通らない変更になるため。
func unlinked(root *os.Root, path string) error {
	at := ""
	for _, p := range strings.Split(path, string(filepath.Separator)) {
		at = filepath.Join(at, p)
		st, err := root.Lstat(at)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s がリンクです。リンクの先は変えません", filepath.ToSlash(at))
		}
	}
	return nil
}

// readChange は、変更案の対象のいまの内容。無ければ fresh。
func (e *Engine) readChange(c domain.Change) (body string, fresh bool, err error) {
	root, err := e.inside()
	if err != nil {
		return "", false, err
	}
	defer func() { _ = root.Close() }()
	path := filepath.FromSlash(c.Path)
	if err := unlinked(root, path); err != nil {
		return "", false, err
	}
	if name, file, _ := c.Place(); name != "" && file == "" {
		path = filepath.Join(path, "method.yaml")
	}
	b, err := root.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", true, nil
	}
	return string(b), false, err
}

// attachChange は、AI の変更案を、いまの内容の控えと一緒に会話へ添える。使えない案は、その理由だけを返す。
func (e *Engine) attachChange(t *store.Tx, m domain.Message, c *domain.Change) (*domain.Change, string, error) {
	if c == nil || c.Path == "" {
		return nil, "", nil
	}
	unusable := func(why string) (*domain.Change, string, error) {
		return nil, "変更案は添えていません: " + why, nil
	}
	if m.Kind != "improve" {
		return unusable("変更案を扱えるのは、改善の画面の相談だけです")
	}
	out := domain.Change{Path: strings.TrimSpace(c.Path), Remove: c.Remove, Body: c.Body, Reason: strings.TrimSpace(c.Reason), Status: domain.ChangeOpen}
	if out.Remove {
		out.Body = ""
	} else if !strings.HasSuffix(out.Body, "\n") {
		out.Body += "\n"
	}
	name, _, err := out.Place()
	if err == nil {
		err = domain.CheckChange(out)
	}
	if err != nil {
		return unusable(err.Error())
	}
	note := ""
	if name == "" { // 業務知識に、形から分かる個人情報と会話の写しを入れない
		n := 0
		if out.Body, n = domain.Redact(out.Body); n > 0 {
			note = fmt.Sprintf("変更案から、個人情報らしい文字を %d か所除きました。", n)
		}
		if copied, err := work.Copies(t, domain.Draft{Body: out.Body}); err != nil {
			return nil, "", err
		} else if copied {
			return unusable("会話の写しになっています")
		}
	}
	if out.Before, out.Fresh, err = e.readChange(out); err != nil {
		return unusable("いまの内容を読めません（" + firstLine(err.Error()) + "）")
	}
	switch {
	case out.Fresh && (out.Remove || name != ""):
		return unusable(out.Path + " がありません")
	case !out.Fresh && !out.Remove && out.Before == out.Body:
		return unusable(out.Path + " は、すでにその内容です")
	}
	return &out, note, nil
}

func conversation(t *store.Tx, m domain.Message) ([]domain.Message, error) {
	all, err := store.Under[domain.Message](t, m.Kind+":"+m.TargetID)
	return slices.DeleteFunc(all, func(x domain.Message) bool { return x.Thread() != m.Thread() }), err
}

// DecideChange は、変更案を採用するか見送る。採用は、案を示したときと内容が同じときだけ受ける。
// 反映してから記録する前に終わっても、内容が案のとおりなら、同じ操作のやり直しで記録だけを揃える。
func (e *Engine) DecideChange(key, id string, adopt bool) (out work.Result, err error) {
	raw, err := json.Marshal([]any{"change", id, adopt})
	if err != nil {
		return out, err
	}
	err = e.Store.Write(func(t *store.Tx) error {
		prev, done, err := again(t, key, string(raw))
		if out = prev; done || err != nil {
			return err
		}
		m, err := store.Get[domain.Message](t, id)
		if err != nil {
			return err
		}
		c := m.Change
		if c == nil {
			return refused("%s に変更案はありません", id)
		}
		want := map[bool]string{true: domain.ChangeAdopted, false: domain.ChangeDeclined}[adopt]
		out = work.Result{OK: true, ID: id, Already: c.Status == want}
		if out.Already {
			return nil
		}
		if c.Status != domain.ChangeOpen {
			return &work.Error{Status: 409, Msg: "この変更案は、すでに" + map[string]string{domain.ChangeAdopted: "採用", domain.ChangeDeclined: "見送り"}[c.Status] + "しています"}
		}
		kind := "change.declined"
		if adopt {
			kind = "change.adopted"
			if err := e.applyChange(t, *c); err != nil {
				return err
			}
		}
		next := *c
		next.Status, next.DecidedAt = want, t.Now()
		m.Change = &next
		return errors.Join(store.Update(t, m), remember(t, key, string(raw), out), t.Emit(domain.Event{Kind: kind, Actor: "user", Text: c.Path}))
	})
	return out, err
}

func (e *Engine) applyChange(t *store.Tx, c domain.Change) error {
	if err := domain.CheckChange(c); err != nil { // 前の版で示した案も、いまの規則で確かめる
		return refused("%s", err)
	}
	name, file, err := c.Place()
	if err != nil {
		return refused("%s", err)
	}
	if name == "" && !c.Remove { // 前の版で示した案も、いまある全部の会話と照らす
		if copied, err := work.Copies(t, domain.Draft{Body: c.Body}); err != nil {
			return err
		} else if copied {
			return refused("会話の写しになっているため、業務知識に残せません。合意と理由だけに絞るよう相談してください")
		}
	}
	now, fresh, err := e.readChange(c)
	if err != nil {
		return refused("%s を変えられません: %s", c.Path, err)
	}
	if c.Remove && fresh || !c.Remove && !fresh && now == c.Body {
		return nil // もう反映されている
	}
	if fresh != c.Fresh || now != c.Before {
		return &work.Error{Status: 409, Msg: c.Path + " は、この案の後に変わっています。上書きせずに止めました。もう一度相談してください"}
	}
	if name != "" && c.Remove {
		if err := unused(t, name); err != nil {
			return err
		}
		if err := method.Retire(e.path("methods"), name); err != nil {
			return refused("開発方法を整理できません: %s", err)
		}
		return nil
	}
	if name != "" {
		if err := method.Replace(e.path("methods"), name, file, []byte(c.Body)); err != nil {
			return refused("この内容では、開発方法として使えません: %s", err)
		}
		return nil
	}
	root, err := e.inside()
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	path := filepath.Join("knowledge", filepath.FromSlash(file))
	if c.Remove {
		return root.Remove(path)
	}
	if err := root.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return refused("%s の置き場を作れません: %s", c.Path, err)
	}
	draft := filepath.Join(filepath.Dir(path), fmt.Sprintf(".new-%d", time.Now().UnixNano()))
	if err := writeNew(root, draft, c.Body); err != nil {
		return err
	}
	if err := root.Rename(draft, path); err != nil {
		return errors.Join(err, root.Remove(draft))
	}
	return nil
}

// unused は、開発方法を整理してよいか。既定と、終わっていない仕事が使うものは外さない。
func unused(t *store.Tx, name string) error {
	s, err := t.Settings()
	if err != nil {
		return err
	}
	if s.Method == name {
		return refused("既定の開発方法は整理できません。先に設定で既定を変えてください")
	}
	requests, err := store.List[domain.Request](t)
	if err != nil {
		return err
	}
	for _, r := range requests {
		if r.Status == domain.Adopted && r.Delegation != nil && r.Delegation.Method == name {
			return refused("進行中の仕事「%s」がこの開発方法を指定しています", r.Title)
		}
	}
	issues, err := store.List[domain.Issue](t)
	if err != nil {
		return err
	}
	for _, i := range issues {
		if (i.Status == domain.Todo || i.Status == domain.Running) && i.Method == name {
			return refused("終わっていない課題「%s」がこの開発方法を指定しています", i.Title)
		}
	}
	return nil
}

// ---- 改善の相談に渡す記録 ----

// improveFacts は、開発方法・業務知識のいまの内容と、実績・比較結果。改善の相談だけに渡す。
func (e *Engine) improveFacts(t *store.Tx, m domain.Message) ([]fact, error) {
	ms, err := e.methods()
	if err != nil {
		return nil, err
	}
	var out []fact
	root, err := e.inside()
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	for _, x := range ms {
		var b strings.Builder
		for _, f := range domain.MethodFiles {
			body, err := root.ReadFile(filepath.Join("methods", x.Name, f))
			if err != nil {
				return nil, err
			}
			fmt.Fprintf(&b, "\n### methods/%s/%s\n````\n%s\n````\n", x.Name, f, strings.TrimSpace(clip(string(body), domain.MaxChange)))
		}
		out = append(out, fact{"開発方法 " + x.Name + "（いまの版 " + x.Version + "）", b.String()})
	}
	files, err := docs(e.path("knowledge"))
	if err != nil {
		return nil, err
	}
	var list strings.Builder
	for _, f := range files[:min(len(files), maxListed)] {
		body, _ := root.ReadFile(filepath.Join("knowledge", f))
		fmt.Fprintf(&list, "- knowledge/%s（%d バイト）: %s\n", filepath.ToSlash(f), len(body), clip(firstLine(string(body)), 200))
	}
	if n := len(files) - maxListed; n > 0 {
		fmt.Fprintf(&list, "- ほかに %d 件\n", n)
	}
	out = append(out, fact{"業務知識の一覧（内容は参照資料の knowledge で読める）", orNone(list.String())})
	stats, err := records(t)
	if err != nil {
		return nil, err
	}
	out = append(out, fact{"開発方法の実績とベンチマーク", stats})
	said, err := conversation(t, m)
	if err != nil {
		return nil, err
	}
	var past strings.Builder
	for _, x := range said {
		if c := x.Change; c != nil {
			fmt.Fprintf(&past, "- %s の変更案: %s\n", c.Path, map[string]string{domain.ChangeOpen: "利用者の採否を待っている", domain.ChangeAdopted: "利用者が採用し、反映した", domain.ChangeDeclined: "利用者が見送った"}[c.Status])
		}
	}
	if past.Len() > 0 {
		out = append(out, fact{"この会話の変更案", past.String()})
	}
	return out, nil
}

// records は、版ごとの実績とベンチマークの結果を文章にする。画面と同じ集計を使う。
func records(t *store.Tx) (string, error) {
	r, err := allRecords(t)
	if err != nil {
		return "", err
	}
	s := screen.Build(*r)
	var b strings.Builder
	usage := func(u screen.Usage) string {
		if u.Tokens == nil {
			return fmt.Sprintf("トークンは未計測（%d 回の処理）", u.Calls)
		}
		return fmt.Sprintf("%d トークン（ほかに未計測の処理 %d 回）", *u.Tokens, u.TokensUnknown)
	}
	for _, x := range s.Improve {
		fmt.Fprintf(&b, "- 実績 %s（開発 %s、レビュー %s）: 終わった %d 件、完了 %d 件、差し戻しなし %d 件、差し戻し %d 回、利用者の回答 %d 回、%s。最後に使った日 %s\n",
			x.Version, x.Develop, x.Review, x.Ended, x.Done, x.FirstPass, x.Rework, x.Answers, usage(x.Usage), time.UnixMilli(x.Last).Format("2006-01-02"))
	}
	for _, x := range s.Benches {
		fmt.Fprintf(&b, "- ベンチマーク %s「%s」（%s）\n", x.ID, x.Title, map[string]string{domain.BenchReady: "開始前", domain.BenchRunning: "実行中", domain.BenchStopped: "停止", domain.BenchDone: "終了"}[x.Status])
		for _, m := range x.Stats {
			fmt.Fprintf(&b, "  - %s: 予定 %d 回、成功 %d、失敗 %d、判定できず %d、停止 %d、差し戻し %d 回、利用者の判断が必要 %d、%s\n", m.Version, m.Planned, m.Passed, m.Failed, m.Void, m.Stopped, m.Rework, m.Person, usage(m.Usage))
		}
		for _, r := range x.Runs {
			if r.Reason != "" {
				fmt.Fprintf(&b, "  - 試行 %s（%s）: %s\n", r.ID, r.Version, clip(firstLine(r.Reason), 300))
			}
		}
	}
	return orNone(clip(b.String(), 30_000)), nil
}

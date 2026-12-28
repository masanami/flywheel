package e2e

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
)

// 反映のコミットだけで、どの要求と課題の、何のための変更かが分かる。まとめた反映、直した後の再提出、後の版、途中の停止でも、
// 課題はちょうど 1 度だけ現れる。担当が決まりを守らずに書いたものは、履歴へ出さない。
func TestLatestHistoryExplainsItself(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	first := a.source("rev-parse", "main")
	x := a.line("一つ目のメモを加える", "notes/a.txt", "一行目", "[[直し損ね]]")
	y := a.line("二つ目のメモを加える", "notes/b.txt", "別の行", "[[危ない説明]] この本文には社外に出せない事情が書いてあるので、履歴に写してはいけません。")
	a.done(x.IssueID)
	s := a.done(y.IssueID)
	if r := s.runs(x.IssueID)[0]; len(r.Submissions) < 2 || r.Submissions[0].Note == nil || r.Submissions[0].Note.Decision != "" {
		t.Fatalf("直す前の提出 = %+v", r.Submissions)
	}
	a.allowLanding("true # /Users/secret/check")
	s = a.landed(s.Latest.Head.N)
	bodies := []string{a.source("log", "-1", "--format=%B")}
	t.Log("\n" + bodies[0])
	for _, want := range []string{
		"変更: notes/a.txt の行「一行目」を加えた。\n判断: 下書きの印を残さず、完成した行だけを置いた。\n検証: Latest の版 ",
		"（この PC の場所のため省略）", "（認証情報の形のため省略）", "Flywheel-Version：999", "Co-authored-by：Mallory", "出荷の検証: 固定した版 ",
	} {
		if !strings.Contains(bodies[0], want) {
			t.Errorf("%q がない", want)
		}
	}

	// 次の課題は、反映の途中で落ちても、次のコミットにだけ現れる。
	z := a.line("三つ目のメモを加える", "notes/c.txt", "三行目")
	a.done(z.IssueID)
	a.kill()
	a.serve()
	s = a.landed(s.Latest.Head.N + 1)
	bodies = append(bodies, a.source("log", "-1", "--format=%B"))
	if !strings.HasPrefix(bodies[1], "三つ目のメモを加える\n") || strings.Contains(bodies[1], "一つ目") {
		t.Errorf("次の説明 = %s", bodies[1])
	}

	var want []string
	for _, r := range []result{x, y, z} {
		want = append(want, r.RequestID+"/"+r.IssueID)
	}
	got := strings.Fields(a.source("log", "--format=%(trailers:key=Flywheel-Issue,valueonly)", first+"..main"))
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("課題の対応 = %v、正しくは %v", got, want)
	}
	for n, l := range slices.Backward(s.Latest.Landings) {
		body := bodies[len(s.Latest.Landings)-1-n]
		trailers := a.source("log", "-1", "--format=%(trailers:only,unfold)", l.Commit)
		if !strings.HasPrefix(trailers, fmt.Sprintf("Flywheel-Version: %d\nFlywheel-Revision: %s\nFlywheel-Release: %s\nFlywheel-Issue: ", l.Version, l.Revision, l.CandidateID)) || l.Status != domain.LandDone || strings.TrimSpace(l.Message) != body {
			t.Errorf("%s の Trailer = %s", l.ID, trailers)
		}
		if subject, _, _ := strings.Cut(body, "\n"); len([]rune(subject)) > 50 {
			t.Errorf("件名が長い: %s", subject)
		}
		for _, bad := range []string{"社外に出せない", "[[", "@example.com", "abcd1234efgh", a.repo, a.dir, a.root, filepath.Dir(a.repo), "/Users/", "/private/", "R-999/I-999\n"} {
			if strings.Contains(body, bad) {
				t.Errorf("%q が履歴に出た:\n%s", bad, body)
			}
		}
	}
	if len(s.Latest.Landings) != 2 {
		t.Errorf("反映 = %+v", s.Latest.Landings)
	}
}

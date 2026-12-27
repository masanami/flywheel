package demo

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var sessionName = regexp.MustCompile(`^[0-9a-f-]{36}$`)

// Talk は、会話を続ける代役。聞いた発言をキャッシュの置き場に保存し、休止の後に同じ識別子で続きを開く。
// 発言に [[確認]] と書くと途中で質問し、[[待機]] と書くと応答に時間をかける。
func Talk(args []string) int {
	if len(args) != 2 || !sessionName.MatchString(args[0]) {
		fmt.Fprintln(os.Stderr, "代役の会話の指定が正しくありません")
		return 2
	}
	say := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	path := filepath.Join(os.Getenv("XDG_CACHE_HOME"), "flywheel-demo", args[0]+".json")
	var heard []string
	if b, err := os.ReadFile(path); err == nil {
		err = json.Unmarshal(b, &heard)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	} else if args[1] == "true" {
		say(m{"error": m{"Kind": "session", "Message": "代役の会話が見つかりません"}})
		return 1
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 8<<20)
	for in.Scan() {
		var l struct {
			Say *task `json:"say"`
		}
		if json.Unmarshal(in.Bytes(), &l) != nil || l.Say == nil {
			continue
		}
		t := *l.Say
		heard = append(heard, t.Text)
		b, _ := json.Marshal(heard)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		say(m{"session": args[0]})
		wait := pace()
		if strings.Contains(t.Text, "[[待機]]") {
			wait = 8 * time.Second
		}
		time.Sleep(wait)
		note := ""
		if strings.Contains(t.Text, "[[確認]]") {
			say(m{"ask": m{"id": fmt.Sprintf("demo-%d", len(heard)), "questions": []m{{"key": "tone", "text": "どちらを優先しますか？",
				"options": []m{{"label": "早さ", "description": "小さく始めて確かめる"}, {"label": "確実さ", "description": "条件を先に固める"}}}}}})
			var a struct {
				Answer map[string]string `json:"answer"`
			}
			if !in.Scan() || json.Unmarshal(in.Bytes(), &a) != nil {
				return 0
			}
			note = "\n\n質問への答え: " + a.Answer["tone"]
		}
		out := advise(t)
		first, _, _ := strings.Cut(heard[0], "\n")
		out["reply"] = fmt.Sprintf("%s\n\nこの会話で受けた発言は %d 件です。最初の発言は「%s」でした。%s", out["reply"], len(heard), first, note)
		say(m{"output": out})
	}
	return 0
}

package arch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const module = "github.com/masanami/flywheel/next"

// 外の世界に触れる部品。
var outside = []string{"internal/store", "internal/gitx", "internal/harness", "internal/attempt", "internal/isolate", "internal/resource", "internal/talk", "internal/engine", "internal/server",
	"database/sql", "modernc.org/sqlite", "os", "os/exec", "net", "net/http", "time"}

var rules = []Rule{
	{"internal/domain", outside, "業務規則は、与えられた事実だけで判断する"},
	{"internal/view", outside, "集計は、与えられた記録だけで行う"},
	{"internal/work", []string{"internal/engine", "internal/harness", "internal/gitx", "internal/attempt", "internal/talk", "internal/server"}, "操作の受付は記録を変えるだけで、実行には触れない"},
	{"internal/store", []string{"internal/work", "internal/engine", "internal/harness"}, "保存は、使う側を知らない"},
	{"internal/engine", []string{"internal/server", "internal/demo"}, "実行の管理は、画面と代役を知らない"},
	{"internal/talk", []string{"internal/store", "internal/work", "internal/engine", "internal/server", "internal/demo"}, "会話を続ける仕組みは、仕事の記録を知らない"},
	{"cmd/flywheel", []string{"internal/modelcheck"}, "状態モデルは試験だけが使い、製品の判断に加えない"},
	{"cmd/flywheel", []string{"internal/e2e"}, "起動の試験の補助と模擬AIは試験だけが使う"},
	{"internal/harness", []string{"internal/store", "internal/work", "internal/engine", "internal/demo"}, "接続は、進め方を知らない"},
}

func TestDependencies(t *testing.T) {
	got, err := Check("../..", module, rules)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range got {
		t.Error(g)
	}
}

// 検査そのものが、許可・直接・間接・対象の不在を見分けることを確かめる。
func TestCheckerDetects(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"許可":     {map[string]string{"internal/core/a.go": `import "x/internal/util"`, "internal/util/a.go": "", "internal/db/a.go": ""}, ""},
		"直接":     {map[string]string{"internal/core/a.go": `import "x/internal/db"`, "internal/db/a.go": ""}, "internal/core → internal/db"},
		"間接":     {map[string]string{"internal/core/a.go": `import "x/internal/util"`, "internal/util/a.go": `import _ "x/internal/db"`, "internal/db/a.go": ""}, "internal/core → internal/util → internal/db"},
		"対象の不在":  {map[string]string{"internal/db/a.go": ""}, "検査の対象 internal/core がありません"},
		"禁止先の不在": {map[string]string{"internal/core/a.go": ""}, "禁止先 internal/db がありません"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for f, body := range c.files {
				p := filepath.Join(root, f)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte("package p\n"+body+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := Check(root, "x", []Rule{{"internal/core", []string{"internal/db"}, "試験"}})
			if err != nil {
				t.Fatal(err)
			}
			if c.want == "" && len(got) > 0 || c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)) {
				t.Errorf("結果 = %q（期待 %q）", got, c.want)
			}
		})
	}
}

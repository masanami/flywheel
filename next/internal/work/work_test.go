package work

import (
	"encoding/json"
	"testing"
)

// 前の版で受け付けた操作の再送を見分けるため、保存した形を変えない。値は、会話を分ける前の版が保存したもの。
func TestActionKeepsItsStoredForm(t *testing.T) {
	const old = `{"action":"record","key":"k","id":"","title":"題","body":"","acceptance":"","size":"","priority":null,"plan":false,"dependsOn":null,"ask":null,"scope":"","exclusions":null,"protected":null,"tokenLimit":null,"method":"","answer":"","note":"","seq":0,"text":"","kind":"","targetId":"","settings":null}`
	b, err := json.Marshal(Action{Action: "record", Key: "k", Title: "題"})
	if err != nil || string(b) != old {
		t.Errorf("保存する形 = %s %v", b, err)
	}
}

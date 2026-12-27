package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/resource"
)

// 名前と番号が同じ別のワークスペースの使用を自分のものにせず、その名前や仕事も渡さない。
func TestSlotUseSeparatesWorkspaces(t *testing.T) {
	got := slotUse([]resource.SlotState{{Name: "ai", Limit: 6, Holders: []resource.Holder{
		{Holder: "ws R-1 開発", Owner: "me", Run: "R-1", Role: "develop"},
		{Holder: "ws R-1 開発", Owner: "you", Run: "R-1", Role: "develop"},
		{Holder: "secret R-9 開発"},
		{Holder: "ws R-1 開発"}, // 前の版が取った枠
		{},
	}}}, "me", "ws")
	var by []string
	for _, h := range got[0].Holders {
		by = append(by, h.By)
	}
	if !slices.Equal(by, []string{"self", "other", "other", "unknown", "unknown"}) {
		t.Errorf("使い手 = %v", by)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); strings.Contains(s, "secret") || strings.Contains(s, "R-9") || strings.Contains(s, "you") || strings.Count(s, "R-1") != 1 {
		t.Errorf("渡した内容 = %s", s)
	}
}

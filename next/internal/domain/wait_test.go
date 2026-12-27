package domain

import (
	"slices"
	"testing"
)

// 並行する担当が別々の理由で待っても、記録した順によらず、行動の要る理由が先になる。
func TestWaitsAreOrderedByWhatTheUserCanDo(t *testing.T) {
	limit := Wait{Role: RoleAccept, Kind: WaitLimit, On: "claude", Text: "制限", RetryAt: 5}
	slot := Wait{Role: RoleDevelop, Kind: WaitSlot, On: "ai", Text: "枠"}
	setup := Wait{Role: RoleDevelop, Kind: WaitSetup, Text: "設定"}
	var a, b Run
	a.SetWaits([]Wait{limit, slot})
	b.SetWaits([]Wait{slot, limit})
	if !slices.Equal(a.Waits, b.Waits) || a.Wait != "制限" || a.RetryAt != 5 {
		t.Errorf("順によって記録が変わる: %+v / %+v", a, b)
	}
	a.SetWaits(append(a.WaitsBut(RoleDevelop), setup))
	if a.Wait != "設定" || a.RetryAt != 0 || !slices.Equal(a.Waits, []Wait{setup, limit}) {
		t.Errorf("置き換え = %+v", a.Waits)
	}
	a.SetWaits(a.WaitsBut(RoleDevelop)) // 開発が動き始めた
	if a.Wait != "制限" || !slices.Equal(a.Waits, []Wait{limit}) {
		t.Errorf("動き始めた後 = %+v", a.Waits)
	}
	a.Wait = "" // 回答などで待ちが終わった
	if a.Waiting() != nil || a.WaitsBut("") != nil {
		t.Error("終わった待ちの理由が残る")
	}
}

// 前の版が残した文章からは、枠の使い手だけを除く。ほかの理由の文章は変えない。
func TestOwnWaitDropsOnlySlotUsers(t *testing.T) {
	for text, want := range map[string]string{
		"PC 全体の枠 ai（4 本）が空くのを待っています。使用中: ws2 R-3 開発、ws2 R-4 レビュー": "PC 全体の枠 ai（4 本）が空くのを待っています",
		"PC 全体の枠 ai（4 本）がすべて使用中のため、空くのを待っています":                    "PC 全体の枠 ai（4 本）がすべて使用中のため、空くのを待っています",
		"時間を置いてやり直します: 失敗。使用中: ファイル":                              "時間を置いてやり直します: 失敗。使用中: ファイル",
		"": "",
	} {
		if got := OwnWait(text); got != want {
			t.Errorf("%q → %q", text, got)
		}
	}
}

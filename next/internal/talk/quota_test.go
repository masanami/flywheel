package talk

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/resource"
)

// 会話の間にハーネスが知らせた契約枠を、計測時点とともに PC 全体の記録に残す。応えない版でも会話は進み、値は作らない。
func TestQuotaIsRecordedFromConversation(t *testing.T) {
	t.Parallel()
	each(t, func(b *bench) {
		b.talk("知らせの無い版", "発言 1 件")
		m := resource.New(b.spec.Fleet)
		cli := b.spec.Request.Harness
		if q, err := m.Quota(cli); err != nil || q.Status != "none" {
			b.Fatalf("知らせの無い会話 = %+v %v", q, err)
		}
		b.add(31 * time.Minute) // 休止した会話を開き直すと、もう一度読む
		b.until("休止", func() bool { return !b.alive() })
		body := `{"rateLimitType":"five_hour","utilization":0.5,"resetsAt":1900000000}`
		if cli == "codex" {
			body = `{"rateLimits":{"limitId":"codex","primary":{"usedPercent":50,"windowDurationMins":300,"resetsAt":1900000000}}}`
		}
		b.ok(os.WriteFile(filepath.Join(b.bin, "quota.json"), []byte(body), 0o600))
		b.talk("続き", "発言 2 件")
		b.until("記録", func() bool { q, _ := m.Quota(cli); return len(q.Windows) == 1 })
		q, err := m.Quota(cli)
		if err != nil || *q.Windows[0].Used != 50 || q.Windows[0].Minutes != 300 || q.Windows[0].ResetsAt.Unix() != 1900000000 || !q.Windows[0].At.Equal(b.now()) || q.Source == "" {
			b.Errorf("記録 = %+v %v", q, err)
		}
	})
}

// 取得済みの値の後に、数値として読めない利用率が届いても、その枠の前の値と計測時点を保ち、ほかの枠は新しくする。その後の数値の 0 は受け取る。
func TestQuotaKeepsValueOnUnreadableRate(t *testing.T) {
	t.Parallel()
	each(t, func(b *bench) {
		m := resource.New(b.spec.Fleet)
		cli := b.spec.Request.Harness
		n := 0
		tell := func(first, second string) []resource.Window {
			b.Helper()
			if n++; n > 1 {
				b.add(31 * time.Minute) // 開き直すと、もう一度読む
				b.until("休止", func() bool { return !b.alive() })
			}
			body := fmt.Sprintf(`{"rateLimitType":"five_hour","utilization":%s,"resetsAt":1900000000,"unifiedWindows":{"five_hour":{"utilization":%s,"resetsAt":1900000000},"seven_day":{"utilization":%s}}}`, first, first, second)
			if cli == "codex" {
				body = fmt.Sprintf(`{"rateLimits":{"limitId":"codex","primary":{"usedPercent":%s,"resetsAt":1900000000},"secondary":{"usedPercent":%s}}}`, first, second)
			}
			b.ok(os.WriteFile(filepath.Join(b.bin, "quota.json"), []byte(body), 0o600))
			b.talk(fmt.Sprint("発言 ", n), fmt.Sprintf("発言 %d 件", n))
			var q resource.Quota
			b.until("記録", func() bool {
				q, _ = m.Quota(cli)
				return len(q.Windows) == 2 && q.Windows[1].At.Equal(b.now())
			})
			return q.Windows
		}
		one := map[string]string{"codex": "75"}[cli]
		two, three := "10", "20"
		if one == "" {
			one, two, three = "0.75", "0.1", "0.2"
		}
		before := tell(one, two)
		if *before[0].Used != 75 || *before[1].Used != 10 {
			b.Fatalf("取得済み = %+v", before)
		}
		after := tell(`"不明"`, three)
		if after[0].Used == nil || *after[0].Used != 75 || !after[0].At.Equal(before[0].At) || *after[1].Used != 20 {
			b.Fatalf("読めない知らせの後 = %+v", after)
		}
		if last := tell("0", three); last[0].Used == nil || *last[0].Used != 0 || !last[0].At.Equal(b.now()) {
			b.Errorf("数値の 0 の後 = %+v", last)
		}
	})
}

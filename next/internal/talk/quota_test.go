package talk

import (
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

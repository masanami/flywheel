package harness

import (
	"strings"
	"testing"
	"time"
)

func TestClaudeQuota(t *testing.T) {
	// 形は Claude Code 2.1.358 の定義による。利用率は 0〜1 の割合で、超えることもある。リセットは UNIX 秒。
	ws := claudeQuota([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","rateLimitType":"five_hour","utilization":0.42,"resetsAt":1800000000,
		"unifiedWindows":{"five_hour":{"utilization":0.42,"resetsAt":1800000000},"seven_day":{"utilization":1.02,"resetsAt":1800500000,"status":"rejected"},"later":"別の形"}}}`))
	if len(ws) != 2 || ws[0].Name != "five_hour" || *ws[0].Used != 42 || !ws[0].ResetsAt.Equal(time.Unix(1800000000, 0)) || ws[0].Minutes != 300 || ws[1].Name != "seven_day" || *ws[1].Used != 102 {
		t.Errorf("枠 = %+v", ws)
	}
	// 利用率を知らせない版では、枠だけを残して値を作らない。
	ws = claudeQuota([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"five_hour","resetsAt":1800000000}}`))
	if len(ws) != 1 || ws[0].Used != nil || ws[0].ResetsAt == nil {
		t.Errorf("利用率の無い知らせ = %+v", ws)
	}
	for _, raw := range []string{`{}`, `{"rate_limit_info":{"status":"allowed"}}`, `{"rate_limit_info":{"rateLimitType":"five_hour","utilization":-1}}`, `壊れた行`} {
		if ws := claudeQuota([]byte(raw)); len(ws) != 0 {
			t.Errorf("%s = %+v", raw, ws)
		}
	}
}

func TestCodexQuota(t *testing.T) {
	// 形は codex-cli 0.179.0 の app-server の型による。利用率は %、リセットは UNIX 秒。
	read := `{"rateLimits":{"limitId":"codex","primary":{"usedPercent":0,"windowDurationMins":300,"resetsAt":1800000000},"secondary":{"usedPercent":61,"windowDurationMins":10080,"resetsAt":null}}}`
	for name, raw := range map[string]string{"問い合わせの答え": read, "知らせ": `{"method":"account/rateLimits/updated","params":` + read + `}`} {
		ws := codexQuota([]byte(raw))
		if len(ws) != 2 || ws[0].Used == nil || *ws[0].Used != 0 || ws[0].Minutes != 300 || *ws[1].Used != 61 || ws[1].ResetsAt != nil {
			t.Errorf("%s = %+v", name, ws)
		}
	}
	for _, raw := range []string{``, `null`, `{"rateLimits":null}`, `{"rateLimits":{"primary":null,"secondary":null}}`, `{"rateLimits":{"limitId":"other","primary":{"usedPercent":9}}}`} {
		if ws := codexQuota([]byte(raw)); len(ws) != 0 {
			t.Errorf("%s = %+v", raw, ws)
		}
	}
}

func TestQuotaSourceNamesWhatIsMissing(t *testing.T) {
	for _, name := range []string{"claude", "codex", "demo"} {
		if s := QuotaSource(name); !strings.Contains(s, "取得できません") && !strings.Contains(s, "契約枠がありません") {
			t.Errorf("%s = %q", name, s)
		}
	}
}

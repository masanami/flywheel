package harness

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Window は契約枠の 1 つ。ハーネスが知らせた値だけを入れ、トークンの消費からは計算しない。
type Window struct {
	Name     string
	Minutes  int64    // 枠の長さ。分からなければ 0
	Used     *float64 // 利用率（%）。知らせに無ければ nil で、0% とは区別する
	ResetsAt *time.Time
	Source   string
}

const (
	claudeSource = "Claude Code の rate_limit_event"
	codexSource  = "Codex の account/rateLimits"
)

// QuotaSource は、契約枠をどこから取れるか、取れないならその理由。画面に出す。
func QuotaSource(name string) string {
	switch name {
	case "claude":
		return claudeSource + "。相談の会話の間に知らされた値だけです。開発などの 1 回ごとの依頼と、API キーでの利用では取得できません。"
	case "codex":
		return codexSource + "。相談の会話を開いたときと、その間に知らされた値だけです。開発などの 1 回ごとの依頼（codex exec）では取得できません。"
	}
	return "試験用の代役には契約枠がありません。"
}

func epoch(n *float64) *time.Time {
	if n == nil || *n <= 0 || *n > 1e11 {
		return nil
	}
	t := time.Unix(int64(*n), 0).UTC()
	return &t
}

// rate は、知らせの利用率。項目が無いか null なら value は nil（未取得）。
// 数値として読めない値と負の値は bad にする。0 とみなさず、前の計測も置き換えないために、未取得と分ける。
type rate struct {
	value *float64
	bad   bool
}

func (r *rate) UnmarshalJSON(b []byte) error {
	*r = rate{}
	if string(b) == "null" {
		return nil
	}
	var v float64
	if err := json.Unmarshal(b, &v); err != nil || v < 0 {
		r.bad = true // 誤りにせず、同じ知らせの残りを読む
		return nil
	}
	r.value = &v
	return nil
}

func (r rate) percent(scale float64) *float64 {
	if r.value == nil {
		return nil
	}
	p := *r.value * scale
	return &p
}

var claudeMinutes = map[string]int64{"five_hour": 5 * 60, "seven_day": 7 * 24 * 60, "seven_day_opus": 7 * 24 * 60, "seven_day_sonnet": 7 * 24 * 60}

// claudeQuota は rate_limit_event を読む。利用率は 0〜1 の割合、リセットは UNIX 秒。
// 利用率を読めない枠は、リセットの時刻も含めて読み飛ばす。
func claudeQuota(line []byte) []Window {
	type window struct {
		Utilization rate     `json:"utilization"`
		ResetsAt    *float64 `json:"resetsAt"`
	}
	var l struct {
		Info struct {
			window
			Type    string                     `json:"rateLimitType"`
			Windows map[string]json.RawMessage `json:"unifiedWindows"`
		} `json:"rate_limit_info"`
	}
	_ = decode(line, &l)
	var out []Window
	bad := map[string]bool{l.Info.Type: l.Info.Utilization.bad}
	add := func(name string, w window) {
		x := Window{Name: name, Minutes: claudeMinutes[name], Used: w.Utilization.percent(100), ResetsAt: epoch(w.ResetsAt), Source: claudeSource}
		if x.Used == nil && bad[name] { // 同じ枠を 2 か所で知らせ、片方が読めないときも、値の無い記録で置き換えない
			return
		}
		if name != "" && (x.Used != nil || x.ResetsAt != nil) && !slices.ContainsFunc(out, func(y Window) bool { return y.Name == name }) {
			out = append(out, x)
		}
	}
	for name, raw := range l.Info.Windows {
		var w window
		if decode(raw, &w) {
			bad[name] = bad[name] || w.Utilization.bad
			add(name, w)
		}
	}
	add(l.Info.Type, l.Info.window) // 枠ごとの値が無い版では、いま効いている枠だけが分かる
	slices.SortFunc(out, func(a, b Window) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// codexQuota は、account/rateLimits/read の答えと account/rateLimits/updated の知らせを読む。利用率は %、リセットは UNIX 秒。
// 利用率を読めない枠は、リセットの時刻も含めて読み飛ばす。
func codexQuota(raw []byte) []Window {
	type window struct {
		Used    rate     `json:"usedPercent"`
		Resets  *float64 `json:"resetsAt"`
		Minutes *int64   `json:"windowDurationMins"`
	}
	type snapshot struct {
		LimitID   string  `json:"limitId"`
		Primary   *window `json:"primary"`
		Secondary *window `json:"secondary"`
	}
	var l struct {
		Limits *snapshot `json:"rateLimits"`
		Params struct {
			Limits *snapshot `json:"rateLimits"`
		} `json:"params"`
	}
	_ = decode(raw, &l)
	s := l.Limits
	if s == nil {
		s = l.Params.Limits
	}
	if s == nil || (s.LimitID != "" && s.LimitID != "codex") { // 別の課金単位の枠を、契約の枠に混ぜない
		return nil
	}
	var out []Window
	for _, x := range []struct {
		name string
		w    *window
	}{{"primary", s.Primary}, {"secondary", s.Secondary}} {
		if x.w == nil || x.w.Used.bad {
			continue
		}
		w := Window{Name: x.name, Used: x.w.Used.percent(1), ResetsAt: epoch(x.w.Resets), Source: codexSource}
		if x.w.Minutes != nil {
			w.Minutes = *x.w.Minutes
		}
		if w.Used != nil || w.ResetsAt != nil {
			out = append(out, w)
		}
	}
	return out
}

package invoker

import (
	"context"
	"io"
	"sort"
	"time"

	"github.com/masanami/flywheel/internal/adapters/codex"
	"github.com/masanami/flywheel/internal/core"
)

func (l *Launcher) codexRuntimeInfo(ctx context.Context, dir string) (core.ChatRuntimeInfo, error) {
	bin, err := l.look("codex")
	if err != nil {
		return core.ChatRuntimeInfo{}, core.ErrChatEngineNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, err := codex.Start(bin, dir, nil, io.Discard)
	if err != nil {
		return core.ChatRuntimeInfo{}, err
	}
	defer c.Close()
	if err := c.Initialize(ctx); err != nil {
		return core.ChatRuntimeInfo{}, err
	}
	out := core.ChatRuntimeInfo{Engine: "codex", MeasuredAt: time.Now(), Models: []core.ChatModel{}, RateLimits: []core.ChatRateLimit{}}
	params := map[string]any{}
	for page := 0; page < 20; page++ {
		var list struct {
			Data []struct {
				ID          string `json:"id"`
				Model       string `json:"model"`
				DisplayName string `json:"displayName"`
				Hidden      bool   `json:"hidden"`
				IsDefault   bool   `json:"isDefault"`
				Efforts     []struct {
					Value string `json:"reasoningEffort"`
				} `json:"supportedReasoningEfforts"`
			} `json:"data"`
			NextCursor string `json:"nextCursor"`
		}
		if err := c.Call(ctx, "model/list", params, &list); err != nil {
			return out, err
		}
		for _, m := range list.Data {
			if m.Hidden || m.Model == "" {
				continue
			}
			efforts := []string{}
			for _, e := range m.Efforts {
				if e.Value != "" {
					efforts = append(efforts, e.Value)
				}
			}
			item := core.ChatModel{Value: m.Model, Name: m.DisplayName, Efforts: efforts}
			if m.IsDefault {
				def := item
				def.Value = "default"
				out.Models = append(out.Models, def)
			}
			out.Models = append(out.Models, item)
		}
		if list.NextCursor == "" {
			break
		}
		params["cursor"] = list.NextCursor
	}
	type window struct {
		UsedPercent float64 `json:"usedPercent"`
		ResetsAt    *int64  `json:"resetsAt"`
		Minutes     *int64  `json:"windowDurationMins"`
	}
	type snapshot struct {
		Primary   *window `json:"primary"`
		Secondary *window `json:"secondary"`
	}
	var limits struct {
		RateLimits snapshot            `json:"rateLimits"`
		ByID       map[string]snapshot `json:"rateLimitsByLimitId"`
	}
	if c.Call(ctx, "account/rateLimits/read", map[string]any{}, &limits) != nil {
		return out, nil
	}
	// 取得時刻は、枠の値が返った時刻（呼び出しの前の out.MeasuredAt ではない）。
	limitsAt := time.Now()
	base := limits.RateLimits
	if v, ok := limits.ByID["codex"]; ok {
		base = v
	}
	add := func(kind string, w *window) {
		if w == nil || w.UsedPercent < 0 || w.UsedPercent > 100 {
			return
		}
		r := core.ChatRateLimit{Kind: kind, UsedPercent: w.UsedPercent, MeasuredAt: limitsAt}
		if w.ResetsAt != nil {
			r.ResetsAt = time.Unix(*w.ResetsAt, 0)
		}
		out.RateLimits = append(out.RateLimits, r)
	}
	makeKind := func(w *window, fallback string) string {
		if w != nil && w.Minutes != nil {
			switch *w.Minutes {
			case 300:
				return "session"
			case 10080:
				return "weekly_all"
			}
		}
		return fallback
	}
	add(makeKind(base.Primary, "primary"), base.Primary)
	add(makeKind(base.Secondary, "secondary"), base.Secondary)
	keys := make([]string, 0, len(limits.ByID))
	for k := range limits.ByID {
		if k != "codex" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := limits.ByID[k]
		add(k+":primary", v.Primary)
		add(k+":secondary", v.Secondary)
	}
	return out, nil
}

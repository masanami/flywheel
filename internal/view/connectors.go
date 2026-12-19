package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは `flywheel connectors add-flow-operation` の成功の JSON の形を持つ（画面の API には出さない）。

// ConnectorOperationAddResponse は宣言（connectors.json）へ操作を足した結果。commit は書き換えた宣言のコミットの結果
// （failed でも書き換えは残る）、version は書いた後の宣言の版。
type ConnectorOperationAddResponse struct {
	Commit    SettingsCommit `json:"commit"`
	Connector string         `json:"connector"`
	Flow      string         `json:"flow"`
	Operation string         `json:"operation"`
	Version   string         `json:"version"`
}

// FromConnectorOperationAdd は core の結果を JSON の形へ写す。
func FromConnectorOperationAdd(r core.AddFlowOperationResult) ConnectorOperationAddResponse {
	optional := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	return ConnectorOperationAddResponse{
		Commit: SettingsCommit{
			Commit:  optional(r.Commit.Commit),
			Detail:  optional(r.Commit.Detail),
			Outcome: string(r.Commit.Outcome),
		},
		Connector: r.Connector,
		Flow:      r.Flow,
		Operation: r.Operation,
		Version:   r.Version,
	}
}

// SettingsFlowsUpdateResponse は `flywheel settings set --flow` の成功の形。changed は connectors.json を書き換えたか
// （選択が変わらなければ false）、before・after は変更の前後の選択（フローの内部の名前）、notices は選ぶ時点の知らせ、
// version は connectors.json の版。
type SettingsFlowsUpdateResponse struct {
	After   []string       `json:"after"`
	Before  []string       `json:"before"`
	Changed []string       `json:"changed"`
	Commit  SettingsCommit `json:"commit"`
	Notices []string       `json:"notices"`
	Version string         `json:"version"`
}

// FromPlanFlowsUpdate は core の結果を JSON の形へ写す。changed は、書き換えたとき ["connectors.json"]、書かなければ []。
func FromPlanFlowsUpdate(r core.PlanFlowsResult) SettingsFlowsUpdateResponse {
	optional := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	list := func(in []string) []string { return append([]string{}, in...) }
	changed := []string{}
	if r.Changed {
		changed = append(changed, "connectors.json")
	}
	return SettingsFlowsUpdateResponse{
		After:   list(r.After),
		Before:  list(r.Before),
		Changed: changed,
		Commit: SettingsCommit{
			Commit:  optional(r.Commit.Commit),
			Detail:  optional(r.Commit.Detail),
			Outcome: string(r.Commit.Outcome),
		},
		Notices: list(r.Notices),
		Version: r.Version,
	}
}

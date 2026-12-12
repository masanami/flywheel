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

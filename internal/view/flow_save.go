package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは、フローの保存の API（POST /api/v1/workspaces/{name}/flows/{flow}/save）の成功時の形を置く。
// 本文（要求）の型は internal/server が持つ。フィールドはキーの辞書順。

// FlowSaveChange は変えた項目 1 つ。Item は <ステップ>.prompt・<ステップ>.budget_usd・<ステップ>.timeout・limits.<名前>。
// プロンプトは Path（ワークスペースからの相対パス）と、Before・After に中身の sha256。上限は Before・After に値の文字列（書いていなければ Before は null）。
type FlowSaveChange struct {
	After  *string `json:"after"`
	Before *string `json:"before"`
	Item   string  `json:"item"`
	Path   *string `json:"path"`
}

// FlowSaveResponse は保存の成功の形。Version は保存した後の定義のバージョン、Unchanged は中身の変わらない保存（何も書かない。
// Commit.Outcome は unchanged）。Commit は複製と同じ形（失敗しても保存したファイルは残る）。
type FlowSaveResponse struct {
	Changes   []FlowSaveChange `json:"changes"`
	Commit    FlowCopyCommit   `json:"commit"`
	Unchanged bool             `json:"unchanged"`
	Version   string           `json:"version"`
}

// FromFlowSave は core の保存の結果を API の形へ写す。
func FromFlowSave(r core.FlowSaveResult) FlowSaveResponse {
	optional := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	changes := make([]FlowSaveChange, 0, len(r.Changes))
	for _, c := range r.Changes {
		changes = append(changes, FlowSaveChange{After: c.After, Before: c.Before, Item: c.Item, Path: c.Path})
	}
	return FlowSaveResponse{
		Changes: changes,
		Commit: FlowCopyCommit{
			Commit:  optional(r.Commit.Commit),
			Detail:  optional(r.Commit.Detail),
			Outcome: string(r.Commit.Outcome),
		},
		Unchanged: r.Unchanged,
		Version:   r.Version,
	}
}

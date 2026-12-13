package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは、フローの複製の API（POST /api/v1/workspaces/{name}/flows/{flow}/copy）の成功時の形を置く。
// 本文は空（`{}` か本文なし）。新しい内部の名前・表示名は複製の口（internal/flow）が付けたもので、API は決めない。
// フィールドはキーの辞書順。

// FlowCopyCommit は複製したフォルダーのコミットの結果。Outcome は committed・unchanged・not_git・ignored・failed。
// failed でも複製したファイルは残る（Detail に理由）。Commit は committed のときのコミットの SHA。
type FlowCopyCommit struct {
	Commit  *string `json:"commit"`
	Detail  *string `json:"detail"`
	Outcome string  `json:"outcome"`
}

// FlowCopyResponse は複製の成功の形。Name は新しい内部の名前、DisplayName は新しい表示名、Source は元の内部の名前、
// PromptsCopied は写したプロンプトの本数（サブエージェントの控えは数えない）。
type FlowCopyResponse struct {
	Commit        FlowCopyCommit `json:"commit"`
	DisplayName   string         `json:"display_name"`
	Name          string         `json:"name"`
	PromptsCopied int            `json:"prompts_copied"`
	Source        string         `json:"source"`
}

// FromFlowCopy は core の複製の結果を API の形へ写す。
func FromFlowCopy(r core.FlowCopyResult) FlowCopyResponse {
	optional := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	return FlowCopyResponse{
		Commit: FlowCopyCommit{
			Commit:  optional(r.Commit.Commit),
			Detail:  optional(r.Commit.Detail),
			Outcome: string(r.Commit.Outcome),
		},
		DisplayName:   r.DisplayName,
		Name:          r.Name,
		PromptsCopied: r.PromptsCopied,
		Source:        r.Source,
	}
}

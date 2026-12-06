package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは「目標と優先度」の画面の API（GET …/priorities）の JSON の形を持つ。

// PrioritiesResponse は優先度の節の API の成功の形。state は ok（節がある）・no_section（節が無い）・
// unreadable（ポジションのファイルを読めない）のどれか。heading・body は state が ok のときだけ入る（ほかは空文字）。
// body は Markdown。
type PrioritiesResponse struct {
	Body    string `json:"body"`
	Heading string `json:"heading"`
	State   string `json:"state"`
}

// FromPriorities は core の読み出し結果を API の形へ写す。
func FromPriorities(p core.PositionPriorities) PrioritiesResponse {
	return PrioritiesResponse{Body: p.Body, Heading: p.Heading, State: string(p.State)}
}

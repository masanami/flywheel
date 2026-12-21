package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは、画面のボタンで受ける操作（回答・取り込み・サイクルを止める）と、起きたことの知らせの
// JSON の形を持つ。API（internal/server）が返す・受ける形で、`flywheel` のコマンドの --json とは共有しない。

// HoldAnswerRequest は `POST …/challenges/{id}/holds/{hold}/answer` の本文。option は選んだ選択肢の識別、check は画面が保留を読んだときの照合の値
// （Hold.check をそのまま返す）。
//
// items は省略できる、下書きの問いの保留への問いごとの答え（問いの番号と選択肢の番号。どちらも 1 始まり）。省略と空の配列は区別する（空は断る）。
type HoldAnswerRequest struct {
	Check  string                  `json:"check"`
	Items  []HoldAnswerRequestItem `json:"items,omitempty"`
	Option string                  `json:"option"`
}

// HoldAnswerRequestItem は問いごとの答え 1 件。question は問いの番号、choice は選んだ選択肢の番号（どちらも 1 始まり）。
// 画面の口は番号だけを受ける（文の答えは受けない）ので、choice は必須。
type HoldAnswerRequestItem struct {
	Choice   *int64 `json:"choice"`
	Question int64  `json:"question"`
}

// HoldAnswerResponse は選ぶだけの回答が成立したときの本文。hold は回答を記録した保留、cycle は回答の後にサイクルを始めたか（承認の応答と同じ形）。
type HoldAnswerResponse struct {
	Cycle  CycleStart      `json:"cycle"`
	Hold   Hold            `json:"hold"`
	Notice OperationNotice `json:"notice"`
}

// RejectRequest は `POST …/challenges/{id}/reject`（計画の却下・完了の差し戻し）の本文。version は画面が承認の要約で読んだ課題の版、
// reason は差し戻しの理由（空白だけは断る）。
type RejectRequest struct {
	Reason  string `json:"reason"`
	Version int    `json:"version"`
}

// RejectResponse は差し戻しが成立したときの本文。approval は決定が rejected の記録、challenge は差し戻した後の課題。
// running_releases・withdrawn_releases は完了の差し戻しだけが値を持つ（前者は試行が終わっていないため止めなかった release の ID
// 〔マージされうる〕、後者は取り消した未実行の release の ID。無ければ空の配列）。
type RejectResponse struct {
	Approval          Approval        `json:"approval"`
	Challenge         Challenge       `json:"challenge"`
	Cycle             CycleStart      `json:"cycle"`
	Notice            OperationNotice `json:"notice"`
	RunningReleases   []string        `json:"running_releases"`
	WithdrawnReleases []string        `json:"withdrawn_releases"`
}

// PassRequest は `POST …/challenges/{id}/pass`（提案の見送り）の本文。version は画面が承認の要約で読んだ課題の版、
// reason は見送りの理由（省略可。空白だけは理由なし）。
type PassRequest struct {
	Reason  string `json:"reason,omitempty"`
	Version int    `json:"version"`
}

// PassResponse は見送りが成立したときの本文。approval は決定が passed の記録、challenge は分類済・P4 になった課題。
type PassResponse struct {
	Approval  Approval        `json:"approval"`
	Challenge Challenge       `json:"challenge"`
	Notice    OperationNotice `json:"notice"`
}

// SurveyRequest は `POST …/challenges/{id}/survey`（完了の承認のアンケートの答え）の本文。answer は good・fair・poor、
// reason は too_much・not_enough・wrong_direction・hard_to_use か null（省略は null と同じ。good のときは null だけ）。
// 送られた組で答えを置き換える（「普通」と「悪い」の間で理由を残すときは、画面が選んでいる理由を一緒に送る）。
type SurveyRequest struct {
	Answer string  `json:"answer"`
	Reason *string `json:"reason"`
}

// SurveyResponse は答えを保存したときの本文（保存されている答え）。
type SurveyResponse struct {
	Survey CompletionSurvey `json:"survey"`
}

// CompletionSurvey は完了の承認のアンケートの答え。reason は選んでいなければ null。
type CompletionSurvey struct {
	Answer     string  `json:"answer"`
	AnsweredAt string  `json:"answered_at"`
	Reason     *string `json:"reason"`
	UpdatedAt  string  `json:"updated_at"`
}

// FromCompletionSurvey は core.CompletionSurvey を変換する（答えが無ければ nil＝null）。
func FromCompletionSurvey(s *core.CompletionSurvey) *CompletionSurvey {
	if s == nil {
		return nil
	}
	out := &CompletionSurvey{Answer: string(s.Answer), AnsweredAt: FormatTimestamp(s.AnsweredAt), UpdatedAt: FormatTimestamp(s.UpdatedAt)}
	if s.Reason != nil {
		r := string(*s.Reason)
		out.Reason = &r
	}
	return out
}

// OperationNotice は、画面の判断の操作（承認・却下と差し戻し・見送り・回答）を受け付けたときの応答に付ける知らせ
// （docs/features/operation-feedback.md）。文はサーバーが作り、画面はそのまま右下に出す。
// done は何をどうしたか、next は次にどうなるか（無ければ空）、warnings は残して見せる警告（無ければ空の配列）。
// needs_start は setting（自動で始めない設定で進まない。進むかを調べられなかったときを含む）・unavailable（始められなかった）・空（始める必要が無い）。
type OperationNotice struct {
	Done       string   `json:"done"`
	Next       string   `json:"next"`
	NeedsStart string   `json:"needs_start"`
	Warnings   []string `json:"warnings"`
}

// IngestRequest は `POST …/ingest` の本文。items は取り込めるものの指定（`<owner>/<repo>#<番号>` か番号だけ。ターミナルの指定と同じ形）。
type IngestRequest struct {
	Items []string `json:"items"`
}

// IngestAcceptedResponse は取り込みが成立したときの本文（作った課題は指定の順。ターミナルの `ingest <指定>...` の ingested と同じ要素）。
// cycle は取り込みの後にサイクルを始めたか。list_failed_repos・unresolved_sources は、子を探せなかった場所（ターミナルと同じ）。
type IngestAcceptedResponse struct {
	Cycle             CycleStart     `json:"cycle"`
	Ingested          []IngestedItem `json:"ingested"`
	ListFailedRepos   []string       `json:"list_failed_repos"`
	UnresolvedSources []string       `json:"unresolved_sources"`
}

// CycleStopResponse は `POST …/cycle/stop` の本文。running は走っているサイクルがあったか、requested は止める指示を出したか
// （走っていなければ、何も変えず、どちらも false で cycle_id は null）。
type CycleStopResponse struct {
	CycleID   *string `json:"cycle_id"`
	Requested bool    `json:"requested"`
	Running   bool    `json:"running"`
}

// CycleStopRequest は `POST …/cycle/stop` の任意の本文。side（plan・exec・retro）が無ければ走っているすべての側を止める。
type CycleStopRequest struct {
	Side *string `json:"side,omitempty"`
}

// Notice は起きたことの知らせ 1 件（記録から導く。保存しない）。画面が、kind と値から決まった文を組み立てる（core は文を持たない）。
// challenge_id・challenge_title は、サイクルが終わった知らせでは null。task_id・task_title は、タスクに結び付かないとき null。
// added_count・origin は kind が task_added のとき（足した件数と出どころ）、cycle_id・end_reason は kind が cycle_ended のとき
// （終わった理由。CYCLE_END_REASON_CODES の値）に入り、ほかの kind では null。
type Notice struct {
	AddedCount     *int    `json:"added_count"`
	At             string  `json:"at"`
	ChallengeID    *string `json:"challenge_id"`
	ChallengeTitle *string `json:"challenge_title"`
	CycleID        *string `json:"cycle_id"`
	EndReason      *string `json:"end_reason"`
	Kind           string  `json:"kind"`
	Origin         *string `json:"origin"`
	TaskID         *string `json:"task_id"`
	TaskTitle      *string `json:"task_title"`
}

// NoticesResponse は `GET …/notices` の本文（新しい順に、直近の 20 件まで）。
type NoticesResponse struct {
	Notices []Notice `json:"notices"`
}

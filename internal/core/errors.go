package core

import (
	"errors"
	"fmt"
)

// core が返すストア関連の sentinel error。internal/cli はこれらを errors.Is で
// 判定し、cli.ErrorCode（usage_error 等と同じ閉集合）へ写像する。
//
// core 自身は ErrorCode 型のコード文字列を持たない（internal/cli/errors.go の
// コメントに書いた 2 案のうち (a) を採用: 「core が型付き sentinel error を返し
// cli 側で ErrorCode へ写像する」）。
var (
	// ErrStoreNotFound はワークスペースの探索でストアが見つからなかったことを表す
	// （init 以外のコマンド。fail-closed でストアは作らない）。
	ErrStoreNotFound = errors.New("core: store not found")

	// ErrStoreTooOld はストアのスキーマ版がこのバイナリの知る最新版より古く、移行が要ることを表す。
	// ストアを開く操作は黙って移行せず、ファイルを変えずにこの誤りで止まる。案内は、インストール済みの
	// flywheel なら `flywheel update` で移行すること。開発中のビルド（作業ツリーの go run など）は
	// 親ディレクトリへ遡って稼働中のストアに当たりうるので、そのビルドで移行しないことも併せて示す。
	ErrStoreTooOld = errors.New("core: store schema version is older than this binary. " +
		"If this is the installed flywheel, run `flywheel update` to migrate it (it backs up and migrates every store under the update lock). " +
		"If this is a development build (e.g. go run in a worktree), do not migrate a live store with it; it may have found a workspace in a parent directory")

	// ErrStoreTooNew はストアのスキーマ版がこのバイナリの知る最新版より新しい
	// ことを表す。ファイルは変更しない。
	ErrStoreTooNew = errors.New("core: store schema version is newer than this binary supports")

	// ErrStoreBusy は他のプロセスの書き込みトランザクションを待つ上限を超えた
	// ことを表す。
	ErrStoreBusy = errors.New("core: timed out waiting for the store's write lock")

	// ErrStoreError はストアを開けない・読めない・書けないその他の失敗を表す。
	ErrStoreError = errors.New("core: store error")

	// ErrNotFound は指定した ID（課題・不可逆操作）が存在しないことを表す。
	// ID の形式が閉集合（例: ^C-[1-9][0-9]*$）に一致しない場合も、存在しない ID と
	// 同じく ErrNotFound を返す（fail-closed。docs/features/m1-core.md
	// 「課題の起票・参照・編集」§ID の解釈）。
	ErrNotFound = errors.New("core: not found")

	// ErrValidation は入力が規則に反することを表す（必須値の欠落・閉集合外の値）。
	ErrValidation = errors.New("core: validation failed")

	// ErrTerminalState は完了（done）した課題を変えようとしたことを表す。
	ErrTerminalState = errors.New("core: challenge is in a terminal state")

	// ErrInvalidTransition は遷移表 Table に無い（状態, 操作）の組が要求された
	// ことを表す（docs/features/m1-core.md §状態機械「遷移表に無い操作は拒否し、
	// 状態と作業ログを変えない」）。完了状態からの操作は ErrTerminalState と
	// 区別する（Lookup より先に IsTerminal を判定する）。
	ErrInvalidTransition = errors.New("core: invalid transition")

	// ErrActorUnavailable は actor（OS のログインユーザー名）を解決できなかった
	// ことを表す（os/user.Current の Username → 環境変数 USER → LOGNAME の
	// いずれも得られない場合）。対象は一切変更しない。
	ErrActorUnavailable = errors.New("core: actor could not be resolved")

	// ErrTTYRequired は本人確認の方式（Verifier）の成立条件を満たさなかった
	// ことを表す（docs/features/m1-core.md §クリティカル設計決定 1。
	// tty_confirm では「標準入力が端末」「/dev/tty を開ける」
	// 「CLAUDECODE が未設定」のいずれかを満たさない場合）。
	ErrTTYRequired = errors.New("core: a terminal is required for this verification method")

	// ErrConfirmationMismatch は本人確認の入力が対象の ID と完全一致しな
	// かったことを表す（空行・"y"・別の ID・入力の終端＝EOF を含む）。
	ErrConfirmationMismatch = errors.New("core: confirmation input did not match the expected ID")

	// ErrVerificationRejected は (Channel, Verification) の組が登録簿に無い
	// ことを表す。Verifier の Confirm は呼ばれておらず、状態は一切変わらない
	// （§クリティカル設計決定 1「登録簿に無い組の要求を verification_rejected
	// で拒否する」）。
	ErrVerificationRejected = errors.New("core: this (channel, verification) pair is not in the registry")

	// ErrRelayEvidenceMissing は方式 relayed の会話の手がかり（session・quote）が
	// 空であることを表す。errors.Is(err, ErrVerificationRejected) も真で、
	// 呼び出し側の写像（verification_rejected）は変わらない。文だけが実際の原因を言う。
	ErrRelayEvidenceMissing error = relayEvidenceMissingError{}

	// ErrConflict は本人確認つきの操作（#12: approve・reject・answer）で、
	// 要約を表示した時点（Prepare*）の課題の版と、書き込み（Execute*）の
	// 時点の版が一致しなかったことを表す（§クリティカル設計決定 1「確認が
	// 成立したら、表示時点の対象の版を条件にして…版が変わっていれば
	// conflict」）。承認の記録・遷移・作業ログはいずれも残らない。
	ErrConflict = errors.New("core: the challenge changed after the approval summary was shown")

	// ErrConfigNotFound は .flywheel 配下の宣言ファイルが見つからないことを
	// 表す。sources.json（docs/features/m2-github-issue-ingest.md §宣言
	// 「宣言ファイルが無ければ、何も取得・変更せずに config_not_found で
	// 終わる」）・connectors.json（docs/features/m3-invoker-delegation.md
	// §宣言）が共有する（self-review 指摘: 文言が sources.json 限定だと、
	// connectors.json の不在時に CLI の表示が誤解を招く。呼び出し側は
	// fmt.Errorf("%w: %s", ErrConfigNotFound, path) のようにパスを付けて
	// ラップしてよい〈errors.Is での判定には影響しない〉。agent.json は
	// 「無ければ全既定値」なのでこのエラーを返さない。position_file の
	// 要求は AgentDeclaration.RequirePositionFile が ErrConfigInvalid を
	// 返す）。
	ErrConfigNotFound = errors.New("core: declaration file not found")

	// ErrConfigInvalid は .flywheel 配下の宣言が規則に反することを表す
	// （未知のキー・型違い・解釈できない JSON・閉集合外の値・重複を含む。
	// fail-closed）。sources.json（docs/features/m2-github-issue-ingest.md
	// §宣言）・agent.json・connectors.json
	// （docs/features/m3-invoker-delegation.md §宣言）が共有する。
	ErrConfigInvalid = errors.New("core: declaration is invalid")

	// ErrSelfDependency は課題を自分自身の依存先にしようとしたことを表す
	// （CLI の usage_error。何も書かない）。
	ErrSelfDependency = errors.New("core: a challenge cannot depend on itself")

	// ErrDependencyCycle は足すと依存の循環ができることを表す（CLI の dependency_cycle。
	// 何も書かず、循環を自動で解かない）。
	ErrDependencyCycle = errors.New("core: the dependency would create a cycle")

	// ErrSelfParent は課題を自分自身の親にしようとしたことを表す（何も書かない）。
	ErrSelfParent = errors.New("core: a challenge cannot be its own parent")

	// ErrParentCycle は親子の登録で輪ができることを表す（何も書かず、輪を自動で解かない）。
	ErrParentCycle = errors.New("core: the parent would create a cycle")
)

// ErrGitUnavailable は、スロットの検査・払い出しのために git を起動できない
// （PATH に無い）ことを表す。作業ツリー側の原因ではないため、スロットを
// needs_attention にせず AcquireSlot のエラーとして返す。
var ErrGitUnavailable = errors.New("core: git is not available")

// ErrSlotUnavailable は、リポジトリに使えるスロットが 1 本も無い（すべて使用中・
// needs_attention・宣言が無い）ため委譲を割り当てられないことを表す
// （M3P45。CLI の `slot_unavailable`・`not_started` の理由への写像は委譲の
// 起動の範囲）。
var ErrSlotUnavailable = errors.New("core: no usable slot for the repository")

// relayEvidenceMissingError は ErrRelayEvidenceMissing の型。
type relayEvidenceMissingError struct{}

func (relayEvidenceMissingError) Error() string {
	return "core: relayed verification requires a non-empty session and quote"
}

func (relayEvidenceMissingError) Unwrap() error { return ErrVerificationRejected }

// ReapprovalForbiddenError は、直前の試行の結果が merged_unapproved（承認なしにマージされた
// ため承認を取り消した）の release を承認し直そうとしたことを表す。errors.Is(err,
// ErrVerificationRejected) が真で、呼び出し側の写像（verification_rejected）は変わらない。
// 差し戻しは対象にならない。
type ReapprovalForbiddenError struct {
	OperationID string
}

func (e *ReapprovalForbiddenError) Error() string {
	return fmt.Sprintf("core: release %s was merged without approval and its approval was revoked; re-approval is forbidden", e.OperationID)
}

func (e *ReapprovalForbiddenError) Unwrap() error { return ErrVerificationRejected }

// ApprovalNotYetError は、課題が完了確認待ちになる前の本番反映（release）を承認しようとしたことを
// 表す。完了確認の後に承認できる。errors.Is(err, ErrVerificationRejected) が真で、呼び出し側の写像
// （verification_rejected）は ReapprovalForbiddenError と同じ。差し戻しは対象にならない。
type ApprovalNotYetError struct {
	OperationID string
	Reason      ApprovalBlockedReason
}

func (e *ApprovalNotYetError) Error() string {
	return fmt.Sprintf("core: release %s cannot be approved yet: the challenge has not reached the completion check (完了確認の後に承認できます)", e.OperationID)
}

func (e *ApprovalNotYetError) Unwrap() error { return ErrVerificationRejected }

// bindRejectedError は bind・unbind が条件を満たさずに拒んだことを表す型。errors.Is(err,
// ErrValidation) が真で（CLI は validation_failed へ写す）、拒んだ理由ごとに別の sentinel
// （ErrAlreadyBound など）で区別できる。理由の詳細（課題の ID・Issue の表記）は
// fmt.Errorf("%w: …", ErrAlreadyBound, …) で後ろへ足す。
type bindRejectedError struct{ msg string }

func (e *bindRejectedError) Error() string { return "core: " + e.msg }

func (e *bindRejectedError) Unwrap() error { return ErrValidation }

// bind・unbind が拒む理由（docs/features/m2-github-issue-ingest.md §課題と Issue の紐づけ）。
// どれも何も書かずに終わる。
var (
	// ErrAlreadyBound は bind の対象の課題に、既に上流の Issue との対応があることを表す。
	ErrAlreadyBound error = &bindRejectedError{"the challenge is already bound to an upstream issue"}
	// ErrIssueBoundElsewhere は bind の対象の Issue が、ほかの課題に対応していることを表す。
	ErrIssueBoundElsewhere error = &bindRejectedError{"the upstream issue is already bound to another challenge"}
	// ErrRepoNotDeclared は bind の対象の Issue のリポジトリが、宣言（sources.json）のどの
	// 取り込み元にも含まれないことを表す。
	ErrRepoNotDeclared error = &bindRejectedError{"the issue's repository is not in any declared source"}
	// ErrIssueNotOpen は bind の対象の Issue が open でないことを表す。
	ErrIssueNotOpen error = &bindRejectedError{"the upstream issue is not open"}
	// ErrNotBound は unbind の対象の課題に、上流の Issue との対応が無いことを表す。
	ErrNotBound error = &bindRejectedError{"the challenge is not bound to an upstream issue"}
)

// ErrUpstreamFetchFailed は bind が上流から Issue を取得できなかった（404・移管以外の失敗）
// ことを表す。CLI は upstream_unavailable へ写す。
var ErrUpstreamFetchFailed = errors.New("core: could not fetch the upstream issue")

// followupAwaitingOwnerError は、足す依頼がオーナー待ち（問いが回答待ち）のフォローアップを、捨てる・済みにしようとしたことを
// 表す型。errors.Is(err, ErrValidation) が真（CLI は validation_failed へ写す）。メッセージは利用者に見える日本語の文。
type followupAwaitingOwnerError struct{}

func (followupAwaitingOwnerError) Error() string {
	return "このフォローアップを指す足す依頼が、オーナーの回答を待っています。先に問いへ回答してください（足さずに進める選択肢を選べば、足す依頼が閉じます）。"
}

func (followupAwaitingOwnerError) Unwrap() error { return ErrValidation }

// ErrFollowupAwaitingOwner は、フォローアップを指す足す依頼がオーナー待ちの間は、そのフォローアップを捨てる・済みにできないことを表す。
var ErrFollowupAwaitingOwner error = followupAwaitingOwnerError{}

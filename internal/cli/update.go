package cli

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/adapters/github"
	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// runUpdate checks, stages, or explicitly applies a published version.
func runUpdate(a Args) (any, error) {
	if path, forget := a.Values["forget-workspace"]; forget {
		_, download := a.Values["download-to"]
		_, version := a.Values["version"]
		_, workspace := a.Values["workspace"]
		if a.Bools["check"] || download || version || workspace {
			return nil, NewError(CodeUsageError, "--forget-workspace は他の更新オプションと同時に指定できません")
		}
		return forgetUpdateWorkspace(a, path)
	}
	tag := a.Values["version"]
	if tag != "" && !core.ValidReleaseTag(tag) {
		return nil, NewError(CodeUsageError, "--version は vX.Y.Z 形式で指定してください")
	}
	if _, err := core.ReleaseAsset(runtime.GOOS, runtime.GOARCH); err != nil {
		return nil, NewError(CodeInternalError, err.Error())
	}
	_, download := a.Values["download-to"]
	if a.Bools["check"] && download {
		return nil, NewError(CodeUsageError, "--check と --download-to は同時に指定できません")
	}
	if !a.Bools["check"] && !download && a.Installation == nil {
		return nil, NewError(CodeUsageError, "自動更新はアカウントの共通インストール（~/.local/bin/flywheel）から実行してください")
	}
	current, err := a.readVersion()
	if err != nil {
		return nil, mapCoreErr(err)
	}
	client, err := github.New(github.Options{LookPath: a.lookPath(), Timeout: 5 * time.Minute})
	if err != nil {
		return nil, NewError(CodeUpstreamUnavailable, err.Error())
	}
	ctx := context.Background()
	release, err := client.ReadRelease(ctx, tag)
	if err != nil {
		return nil, NewError(CodeUpstreamUnavailable, err.Error())
	}
	result := view.UpdateResponse{
		AvailableCommit: release.Commit,
		AvailableTag:    release.Tag,
		CurrentCommit:   current.CommitLabel(),
		SameBuild:       current.Commit == release.Commit && !current.Modified,
	}
	text := fmt.Sprintf("現在: %s\n取得できる版: %s (%s)\n", result.CurrentCommit, result.AvailableTag, result.AvailableCommit)
	if result.SameBuild {
		text += "同じコミットのビルドです。\n"
	}
	if dir, ok := a.Values["download-to"]; ok {
		state, err := core.StageReleaseBinary(ctx, client, release, runtime.GOOS, runtime.GOARCH, dir)
		if err != nil {
			if errors.Is(err, core.ErrReleaseFetchFailed) {
				return nil, NewError(CodeUpstreamUnavailable, err.Error())
			}
			return nil, NewError(CodeInternalError, err.Error())
		}
		result.StagedBinary = state
		text += fmt.Sprintf("検証済みのバイナリ: %s\n", state)
	}
	if a.Bools["check"] || a.Values["download-to"] != "" {
		text += "稼働中のバイナリ・ワークスペースは変更していません。\n"
		return textOutput{json: result, text: text}, nil
	}
	if result.SameBuild {
		// 同じビルドでも、対象のワークスペースに古いストア（置換の後に移行が失敗したもの・後から
		// fleet に足したもの）があれば、更新と同じ排他の中で控えを取って移行する。
		known, err := a.Installation.UpdateWorkspaces(a.Values["workspace"])
		if err != nil {
			return nil, updateCLIError(err)
		}
		if !core.HasOldUpdateWorkspaces(ctx, known, current.SchemaVersion) {
			if added := addUpdateGitignoreLines(ctx, a, known, &result); added != "" {
				text += "稼働中のバイナリ・ストアは変更していません。\n" + added
			} else {
				text += "稼働中のバイナリ・ワークスペースは変更していません。\n"
			}
			return textOutput{json: result, text: text}, nil
		}
		record, restarted, err := migrateManagedOldStores(ctx, a, current)
		if err != nil {
			if record != nil {
				return nil, NewError(CodeInternalError, fmt.Sprintf("%v (バックアップ: %s)", err, record.BackupDir))
			}
			return nil, updateCLIError(err)
		}
		result.ServerRestarted = restarted
		added := addUpdateGitignoreLines(ctx, a, known, &result)
		if record == nil {
			if added != "" {
				text += "稼働中のバイナリ・ストアは変更していません。\n" + added
			} else {
				text += "稼働中のバイナリ・ワークスペースは変更していません。\n"
			}
			if restarted {
				text += "Web サーバーを再起動しました。\n"
			}
			return textOutput{json: result, text: text}, nil
		}
		result.MigratedStores = true
		result.BackupDir = record.BackupDir
		text += fmt.Sprintf("古いストアを移行しました（バイナリは変えていません）。\nバックアップ: %s\n", record.BackupDir)
		text += added
		if restarted {
			text += "Web サーバーを再起動しました。\n"
		}
		return textOutput{json: result, text: text}, nil
	}
	record, restarted, err := applyManagedUpdate(ctx, a, client, release, current)
	if record != nil {
		// 置換の後の失敗（durability の確認など）で誤りと一緒に返る record の警告も出す。
		for _, w := range record.Warnings {
			warnUpdate(a, w)
		}
	}
	if err != nil {
		if record != nil {
			return nil, NewError(CodeInternalError, fmt.Sprintf("%v (バックアップ: %s)", err, record.BackupDir))
		}
		return nil, updateCLIError(err)
	}
	result.Applied = true
	result.BackupDir = record.BackupDir
	result.ServerRestarted = restarted
	result.Warnings = record.Warnings
	text += fmt.Sprintf("更新しました。\nバックアップ: %s\n", record.BackupDir)
	text += gitignoreAddedText(record.GitignoreAdded)
	if restarted {
		text += "Web サーバーを再起動しました。\n"
	}
	return textOutput{json: result, text: text}, nil
}

// addUpdateGitignoreLines は同じビルドの update で、対象のワークスペースの .flywheel/.gitignore へ足りない行を足し、
// 足した内容の表示を返す（何も足さなければ空）。失敗は更新を失敗にせず、標準エラーと result.Warnings へ警告を出す。
// 更新の排他を持たずに足す。別の更新や migrate と重なっても、同じ行が 2 回入るだけで（追記だけで既存の行を
// 消さない）Git の除外としては無害なので、排他は取らない（core.AddFleetGitignoreLines）。
func addUpdateGitignoreLines(ctx context.Context, a Args, workspaces []core.FleetWorkspace, result *view.UpdateResponse) string {
	var added []core.GitignoreUpdate
	for _, r := range core.AddFleetGitignoreLines(ctx, workspaces) {
		if r.Err != nil {
			w := fmt.Sprintf("%s: .flywheel/.gitignore に足りない行を足せませんでした: %v", r.Workspace, r.Err)
			warnUpdate(a, w)
			result.Warnings = append(result.Warnings, w)
			continue
		}
		added = append(added, r)
	}
	return gitignoreAddedText(added)
}

// gitignoreAddedText は、ワークスペースごとに .flywheel/.gitignore へ足した行の表示を返す。
func gitignoreAddedText(added []core.GitignoreUpdate) string {
	var text strings.Builder
	for _, r := range added {
		fmt.Fprintf(&text, "%s の .flywheel/.gitignore へ足した行: %s\n", r.Workspace, strings.Join(r.Added, " "))
	}
	return text.String()
}

func warnUpdate(a Args, message string) {
	if a.Stderr != nil {
		_, _ = fmt.Fprintf(a.Stderr, "警告: %s\n", message)
	}
}

// commandLeaseError は更新以外のコマンドが共通インストールの排他を取れなかったときの誤り。
// 更新の失敗とは別の文言にする（更新を試みたのではないため）。
func commandLeaseError(err error, serve bool) *Error {
	if !errors.Is(err, core.ErrUpdateInUse) {
		return NewError(CodeInternalError, err.Error())
	}
	if serve {
		return NewError(CodeConflict, fmt.Sprintf("Web サーバーを起動できません。同じインストールの Web サーバーがすでに動いているか（共通のバイナリでは 1 つだけ起動できる）、更新中です: %v", err))
	}
	return NewError(CodeConflict, fmt.Sprintf("Flywheel の更新中のため実行できません。更新が終わった後に再実行してください: %v", err))
}

func updateCLIError(err error) *Error {
	if errors.Is(err, core.ErrUpdateInUse) || errors.Is(err, core.ErrUpdateWorkspaceActive) {
		return NewError(CodeConflict, fmt.Sprintf("Flywheel が使用中のため更新できません。作業が終了した後に再実行してください: %v", err))
	}
	if errors.Is(err, core.ErrReleaseFetchFailed) {
		return NewError(CodeUpstreamUnavailable, err.Error())
	}
	return NewError(CodeInternalError, err.Error())
}

func forgetUpdateWorkspace(a Args, path string) (any, error) {
	if a.Installation == nil || path == "" {
		return nil, NewError(CodeUsageError, "共通インストールから退役したワークスペースのパスを指定してください")
	}
	intent, err := a.Installation.AcquireUpdateIntent()
	if err != nil {
		return nil, updateCLIError(err)
	}
	defer func() { _ = intent.Close() }()
	lease, err := core.AcquireInstallationLease(a.Installation.StateDir, true)
	if err != nil {
		return nil, updateCLIError(err)
	}
	defer func() { _ = lease.Close() }()
	serverLease, err := a.Installation.AcquireServerControlLease()
	if err != nil {
		return nil, updateCLIError(err)
	}
	defer func() { _ = serverLease.Close() }()
	forgotten, err := a.Installation.ForgetWorkspace(path)
	if err != nil {
		return nil, updateCLIError(err)
	}
	return textOutput{json: view.UpdateForgetResponse{ForgottenWorkspace: forgotten},
		text: fmt.Sprintf("更新対象から登録を解除しました（データは変更していません）: %s\n", forgotten)}, nil
}

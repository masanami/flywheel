package cli

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"

	"github.com/masanami/flywheel/internal/adapters/github"
	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// runUpdate checks or stages a published version. There is deliberately no
// replacement of the running executable or mutation of operational workspaces.
func runUpdate(a Args) (any, error) {
	tag := a.Values["version"]
	if tag != "" && !core.ValidReleaseTag(tag) {
		return nil, NewError(CodeUsageError, "--version は vX.Y.Z 形式で指定してください")
	}
	if _, err := core.ReleaseAsset(runtime.GOOS, runtime.GOARCH); err != nil {
		return nil, NewError(CodeInternalError, err.Error())
	}
	if _, download := a.Values["download-to"]; a.Bools["check"] && download {
		return nil, NewError(CodeUsageError, "--check と --download-to は同時に指定できません")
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
	text += "稼働中のバイナリ・ワークスペースは変更していません。\n"
	return textOutput{json: result, text: text}, nil
}

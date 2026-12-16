package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// runClassify は `flywheel classify <ID> --priority <P0|P1|P2|P3|P4>`（T2）と
// `flywheel classify --auto [<ID>]`（#84。J1）の実装を振り分ける。
// commands.go の OneOfGroups が --priority と --auto のちょうど1つを既に
// 保証している。
func runClassify(a Args) (any, error) {
	if a.Bools["auto"] {
		return runClassifyAuto(a)
	}
	if len(a.Positional) != 1 {
		return nil, NewError(CodeUsageError, "classify --priority には課題の ID が必要です")
	}
	c, err := a.Store.ClassifyChallenge(context.Background(), core.ChannelCLI, a.Positional[0], core.ClassifyInput{
		Priority: a.Values["priority"],
	})
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.ChallengeResponse{Challenge: view.FromChallenge(*c)}, text: challengeText(*c)}, nil
}

// runPlan は `flywheel plan <ID> (--file <path> | --stdin)` の実装（T3・T4）と
// `flywheel plan --auto [<ID>]`（#85。J2）の実装を振り分ける。
// --file はファイルを読んで本文にする（パスが無ければ usage_error。他の
// 入出力の失敗は internal_error）。--stdin は標準入力を全部読む。ちょうど 1 つの指定は commands.go の
// OneOfGroups が既に保証している。
func runPlan(a Args) (any, error) {
	if a.Bools["auto"] {
		return runPlanAuto(a)
	}
	if len(a.Positional) != 1 {
		return nil, NewError(CodeUsageError, "plan --file／--stdin には課題の ID が必要です")
	}
	body, cliErr := readPlanBody(a)
	if cliErr != nil {
		return nil, cliErr
	}

	c, plan, err := a.Store.PlanChallenge(context.Background(), core.ChannelCLI, a.Positional[0], core.PlanInput{Body: body})
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{
		json: view.ChallengeWithPlanResponse{Challenge: view.FromChallenge(*c), Plan: view.FromPlan(*plan)},
		text: challengeText(*c),
	}, nil
}

// readPlanBody は計画の本文を --stdin または --file から読む。--file の
// パスが存在しない場合だけ usage_error（引数の誤り）。それ以外の入出力の失敗
// （読み取り中のエラー・権限・ディレクトリ指定など）は「想定外の失敗」として
// internal_error にする（エラーコード表の意味に合わせる。code-reviewer 指摘）。
// いずれも終了コードは 2。
func readPlanBody(a Args) (string, *Error) {
	if a.Bools["stdin"] {
		data, err := io.ReadAll(a.Stdin)
		if err != nil {
			return "", NewError(CodeInternalError, "標準入力の読み取りに失敗しました: "+err.Error())
		}
		return string(data), nil
	}
	path := a.Values["file"]
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", NewError(CodeUsageError, "--file が見つかりません: "+err.Error())
		}
		return "", NewError(CodeInternalError, "--file の読み取りに失敗しました: "+err.Error())
	}
	return string(data), nil
}

// runSubmit は `flywheel submit <ID>` の実装（T7）。操作固有の入力は無い。
func runSubmit(a Args) (any, error) {
	c, err := a.Store.SubmitChallenge(context.Background(), core.ChannelCLI, a.Positional[0])
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.ChallengeResponse{Challenge: view.FromChallenge(*c)}, text: challengeText(*c)}, nil
}

// runVerify は `flywheel verify <ID> --result <met|not_met|uncertain> [--question <q>]`
// の実装（T8・T9・T10）と `flywheel verify --auto [<ID>]`（J5）の実装を振り分ける。--result met/not_met に --question を添えると
// usage_error（AC-30）。それ以外の入力規則（閉集合・問いの必須）は core が持つ。
func runVerify(a Args) (any, error) {
	question, hasQuestion := a.Values["question"]
	title, hasTitle := a.Values["question-title"]
	if hasTitle && a.Values["result"] != "uncertain" {
		return nil, NewError(CodeUsageError, "--question-title は --result uncertain のときだけ指定できます")
	}
	if a.Bools["auto"] {
		if hasQuestion {
			return nil, NewError(CodeUsageError, "--auto と --question は同時に指定できません")
		}
		return runVerifyAuto(a)
	}
	if len(a.Positional) != 1 {
		return nil, NewError(CodeUsageError, "verify --result には課題の ID が必要です")
	}
	result := a.Values["result"]

	if hasQuestion {
		if r, ok := core.ParseVerifyResult(result); ok && r != core.VerifyResultUncertain {
			return nil, NewError(CodeUsageError, "--result met / --result not_met と --question は同時に指定できません")
		}
	}

	in := core.VerifyInput{Result: result, QuestionTitle: title}
	if hasQuestion {
		in.Question = &question
	}

	c, err := a.Store.VerifyChallenge(context.Background(), core.ChannelCLI, a.Positional[0], in)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.ChallengeResponse{Challenge: view.FromChallenge(*c)}, text: challengeText(*c)}, nil
}

// runHold は `flywheel hold <ID> [--question <q>] [--kind <human|parent_direct>]` の実装（T11）。--question の
// 省略は空の問いとして core へ渡し、core が validation_failed にする
// （usage_error にはしない＝仕様）。--kind の省略は人の対応を待つ保留（human）。閉集合外の値も core が
// validation_failed にする。
func runHold(a Args) (any, error) {
	c, err := a.Store.HoldChallenge(context.Background(), core.ChannelCLI, a.Positional[0], core.HoldInput{
		Question: a.Values["question"], QuestionTitle: a.Values["question-title"],
		Kind: a.Values["kind"],
	})
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.ChallengeResponse{Challenge: view.FromChallenge(*c)}, text: challengeText(*c)}, nil
}

// runCompleteDirect は `flywheel complete-direct <ID> --artifact <ref>... [--note <s>]` の実装（T17。課題 #452）。
// 親が直接行った作業を成果物の参照つきで記録し、完了確認待ちへ進める。完了の検証（J5）は起動しない。
// 完了確認は従来どおり approve で行う。本人確認は求めない（submit・hold と同じ、エージェントの記録）。
// --artifact の省略は引数の誤り（usage_error）で、空の参照・使えない保留の種類・状態の規則・開いたままの PR は core が検査する。
func runCompleteDirect(a Args) (any, error) {
	in := core.CompleteDirectInput{Artifacts: a.Multi["artifact"], Checks: newCheckSource(a.lookPath())}
	if note, ok := a.Values["note"]; ok {
		in.Note = &note
	}
	c, dc, err := a.Store.CompleteDirect(context.Background(), core.ChannelCLI, a.Positional[0], in)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{
		json: view.ChallengeDirectCompletionResponse{Challenge: view.FromChallenge(*c), DirectCompletion: view.FromDirectCompletion(*dc)},
		text: challengeText(*c),
	}, nil
}

// runTaskComplete は `flywheel task mark-done <T-ID> --pr <PR の URL>` の実装。
func runTaskComplete(a Args) (any, error) {
	t, err := a.Store.CompleteTakenOverTask(context.Background(), core.ChannelCLI, a.Positional[0], a.Values["pr"], newBranchSource(a.lookPath()))
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{
		json: view.TaskCompleteResponse{Task: view.FromTasks([]core.Task{*t})[0]},
		text: fmt.Sprintf("タスク %s（%s）に成果物を記録した（状態: %s）。成果物: %s\n", t.ID, escapeControl(t.Title), t.Status.Label(), escapeControl(a.Values["pr"])),
	}, nil
}

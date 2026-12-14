package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/masanami/flywheel/internal/adapters/git"
	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/invoker"
	"github.com/masanami/flywheel/internal/server"
)

// runServe は `flywheel serve` の実装。127.0.0.1 だけへ bind し、SIGINT・SIGTERM で
// 処理中の要求を待ってから終了コード 0 で終わる。待ち受けの規則（Host と Origin の
// 検査など）は internal/server に置き、ここは引数の解釈とエラーコードへの写像だけを持つ。
func runServe(a Args) (any, error) {
	port := server.DefaultPort
	if v, ok := a.Values["port"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 65535 {
			return nil, NewError(CodeUsageError, fmt.Sprintf("--port は 0〜65535 の整数で指定してください: %q", v))
		}
		port = n
	}

	handoff, err := takeUpdateHandoff()
	if err != nil {
		return nil, NewError(CodeInternalError, err.Error())
	}
	ack := handoff.ack
	if ack != nil {
		defer func() { _ = ack.Close() }()
	}
	restarting := handoff.serverFD >= 3
	if restarting && a.Installation == nil {
		return nil, NewError(CodeInternalError, "更新後の共通インストールを特定できない")
	}

	var control *managedUpdateControl
	var updateRequests <-chan net.Conn
	var managedCommit string
	if a.Installation != nil {
		v, err := a.readVersion()
		if err != nil {
			return nil, NewError(CodeInternalError, err.Error())
		}
		managedCommit = v.Commit
		control, err = listenManagedUpdateControl(a.Installation, handoff.serverFD)
		if err != nil {
			return nil, commandLeaseError(err, true)
		}
		defer control.close()
		updateRequests = control.requests
		if restarting {
			// The original server owns the inherited control lease already.
			// Wait if a concurrent attempt transiently took installation.lock.
			a.InstallationLease, err = a.Installation.AcquireRestartCommandLease(context.Background())
			if err != nil {
				return nil, updateCLIError(err)
			}
			defer func() { _ = a.InstallationLease.Close() }()
		}
	}

	var workspaces []core.FleetWorkspace
	if restarting {
		workspaces, err = core.RestoreUpdateFleet(handoff.fleet)
		if err != nil {
			return nil, NewError(CodeInternalError, fmt.Sprintf("更新後の対象ストア確認に失敗: %v", err))
		}
	} else {
		var cliErr *Error
		workspaces, cliErr = resolveFleet(a)
		if cliErr != nil {
			return nil, cliErr
		}
	}
	if a.Installation != nil {
		for _, ws := range workspaces {
			if err := a.Installation.RegisterServedWorkspace(ws.Path); err != nil {
				return nil, NewError(CodeInternalError, err.Error())
			}
		}
	}

	ln, err := server.Listen(port)
	if err != nil {
		return nil, NewError(CodeListenFailed, fmt.Sprintf("127.0.0.1:%d で待ち受けられない: %v", port, err))
	}
	srv := server.New(ln, workspaces)
	// 対話の欄の実行エンジン。起動器が会話の単位の core.ChatConversationInvoker を満たすことは、SetChatInvoker の引数の型でコンパイル時に確かめる（実装側にも var _ がある）。
	srv.SetChatInvoker(invoker.NewLauncherWithLookPath(a.LookPath))
	srv.SetWorkspaceGit(git.NewWorkspace())
	// フローの一覧と詳細の API が定義を読む口（同じ実行ファイルの flow list・flow show を起動する）。実行ファイルのパスが取れなければ渡さない（API は 503）。
	if exe, exeErr := os.Executable(); exeErr == nil {
		srv.SetFlowReader(invoker.NewLauncherWithLookPath(a.LookPath), exe)
		// フローの複製の API が複製を行う口（同じ実行ファイルの flow copy --json を起動する。実行ファイルのパスは読み取りの口と同じ）。
		srv.SetFlowCopier(invoker.NewLauncherWithLookPath(a.LookPath))
		// フローの保存の API が保存を行う口（同じ実行ファイルの flow save を起動する）。
		srv.SetFlowSaver(invoker.NewLauncherWithLookPath(a.LookPath))
	}
	if control != nil && restarting {
		if err := srv.VerifyUpdateReady(); err != nil {
			_ = ln.Close()
			_ = srv.Shutdown()
			return nil, NewError(CodeInternalError, fmt.Sprintf("更新後のストア確認に失敗: %v", err))
		}
	}

	// シグナルは待ち受けを始める前に登録する（登録前に届いた SIGTERM で既定の動作に
	// なり、終了コード 0 にならないのを避ける）。
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigs)

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve() }()
	if control != nil {
		go control.accept(managedCommit, srv.Addr().(*net.TCPAddr).Port)
	}

	stderr := a.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	_, _ = fmt.Fprintf(stderr, "listening on %s\n", srv.Addr())
	if ack != nil {
		_ = json.NewEncoder(ack).Encode(updateControlResponse{State: "running", Commit: managedCommit, PID: os.Getpid(), Port: srv.Addr().(*net.TCPAddr).Port})
		_ = ack.Close()
	}

serveLoop:
	for {
		select {
		case err := <-serveErr:
			if err != nil {
				return nil, NewError(CodeInternalError, err.Error())
			}
			break serveLoop
		case <-sigs:
			if err := srv.Shutdown(); err != nil {
				return nil, NewError(CodeInternalError, fmt.Sprintf("終了処理に失敗: %v", err))
			}
			<-serveErr
			break serveLoop
		case conn := <-updateRequests:
			stopped, err := handleManagedUpdatePause(a, srv, control, conn, serveErr, port, workspaces)
			if err != nil {
				return nil, NewError(CodeInternalError, fmt.Sprintf("再起動失敗: %v", err))
			}
			if stopped {
				break serveLoop
			}
		}
	}
	return textOutput{json: map[string]any{"stopped": true}, text: ""}, nil
}

// resolveFleet は serve が束ねるワークスペースを決める。
//   - --fleet と --workspace の同時指定は usage_error。
//   - --fleet <path> は、そのファイルを読む（無ければ config_not_found）。
//   - --workspace <dir> は、その 1 つのワークスペースだけを束ねる（既定の場所の
//     fleet.json は見ない）。
//   - どちらも無ければ、既定の場所（os.UserConfigDir() の flywheel/fleet.json）に
//     宣言があればそれを、無ければ M1 の探索規則で見つけた 1 つのワークスペースを束ねる。
//
// 宣言が不正なら何も配信せず config_invalid。
func resolveFleet(a Args) ([]core.FleetWorkspace, *Error) {
	fleetPath, hasFleet := a.Values["fleet"]
	workspaceFlag, hasWorkspace := a.Values["workspace"]
	switch {
	case hasFleet && hasWorkspace:
		return nil, NewError(CodeUsageError, "--fleet と --workspace は同時に指定できません")
	case hasFleet:
		ws, err := core.LoadFleetDeclaration(fleetPath)
		if err != nil {
			return nil, mapCoreErr(err)
		}
		return ws, nil
	case !hasWorkspace:
		if def, err := core.DefaultFleetPath(); err == nil {
			ws, err := core.LoadFleetDeclaration(def)
			switch {
			case err == nil:
				return ws, nil
			case !errors.Is(err, core.ErrConfigNotFound):
				return nil, mapCoreErr(err)
			}
		}
	}
	dir, err := core.ResolveWorkspaceDir(workspaceFlag)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, NewError(CodeInternalError, err.Error())
	}
	return []core.FleetWorkspace{{Name: core.FleetNameFromPath(abs), Path: abs}}, nil
}

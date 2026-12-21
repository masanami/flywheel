// Package server は `flywheel serve` の HTTP サーバである。手元の待ち受け
// （127.0.0.1 だけ）・Host と Origin の検査・終了の口を持つ。状態の読み書きは
// core の公開 API だけを通し、server 自身はストアの外に状態を持たない（例外は、対話の欄の動いている
// 実行エンジンのプロセスと、その入出力の管、休ませるための時計）
// （docs/features/m4-ui-server.md）。このパッケージはストアのパッケージ・
// internal/cli・internal/invoker を import しない。
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// 要求を拒否するときのエラーコード。internal/cli のエラーコードの表
// （CodeForbiddenOrigin）と同じ値で、cli のテストが一致を検査する。
const (
	CodeForbiddenOrigin = "forbidden_origin"
	CodeNotFound        = "not_found"
)

// LoopbackHost は手元の待ち受けの bind 先。変える口は持たない。
const LoopbackHost = "127.0.0.1"

// DefaultPort は --port の既定（旧 board の 4317 と並走するため 4318）。
const DefaultPort = 4318

// shutdownTimeout は Shutdown が処理中の要求を待つ上限。超えたら接続を閉じる。
const shutdownTimeout = 5 * time.Second

// Listen は 127.0.0.1:<port> だけに bind する。port 0 は OS が空きを選ぶ。
func Listen(port int) (net.Listener, error) {
	return net.Listen("tcp4", net.JoinHostPort(LoopbackHost, strconv.Itoa(port)))
}

// Server は 1 つの待ち受けを配信する。
type Server struct {
	ln         net.Listener
	fleet      *Fleet
	checks     *checkCache
	http       *http.Server
	done       chan struct{}
	doneOnce   sync.Once
	hub        *eventHub
	cfg        eventsConfig
	chat       *chatRunner
	updateGate sync.RWMutex
	updating   bool
	// workspaceGit は設定の書き換えをコミットする口。SetWorkspaceGit が渡す。
	workspaceGit core.WorkspaceGit
	// flowReader はフローの一覧と詳細の API が定義を読む口。SetFlowReader が渡す。
	flowReader core.FlowReadClient
	// flowCopier はフローの複製の API が複製を行う口。SetFlowCopier が渡す。
	flowCopier core.FlowCopier
	// flowSaver はフローの保存の API が保存を行う口。SetFlowSaver が渡す。
	flowSaver core.FlowSaver
}

// New は ln（Listen の戻り値）で、workspaces（宣言の順）を束ねて配信する Server を
// 作る。許可する Host と Origin は、ln が実際に bind したポートから導く。ストアは
// 要求ごとに開く・判定し直す（開けないワークスペースがあっても作れる）。
func New(ln net.Listener, workspaces []core.FleetWorkspace) *Server {
	return newServerWithLauncher(ln, workspaces, eventsConfig{startRelease: StartRelease}, StartCycle)
}

// newServer は SSE の時間の設定を渡せる版（テストが間隔を短くする）。サイクルの起動は常に失敗させ、
// テストが自分のバイナリを別プロセスとして起動しないようにする。
func newServer(ln net.Listener, workspaces []core.FleetWorkspace, cfg eventsConfig) *Server {
	return newServerWithLauncher(ln, workspaces, cfg, func(string, string, core.CycleSide) (CycleLaunch, error) {
		return CycleLaunch{}, errors.New("サイクルの起動はこの server では無効")
	})
}

// newServerWithLauncher はサイクルの起動の仕方を渡せる版（テストが偽の実行ファイルを使う）。
func newServerWithLauncher(ln net.Listener, workspaces []core.FleetWorkspace, cfg eventsConfig, launch CycleStarter) *Server {
	cfg = cfg.withDefaults()
	s := &Server{ln: ln, fleet: NewFleet(workspaces), checks: newCheckCache(defaultCheckTTL), done: make(chan struct{}), cfg: cfg, hub: newEventHub(workspaces)}
	s.checks.publish = s.hub.publish
	s.chat = newChatRunner(s.fleet)
	// 前の起動が落ちて残った返事と確認を片付ける（ストアの無いワークスペースは飛ばす）。
	// 待ち受けを始める前（要求を受ける前）に済ませる。
	s.chat.recoverInterrupted(context.Background())
	removeStaleChatBins()
	port := ln.Addr().(*net.TCPAddr).Port
	cfg.workspaceGit = func() core.WorkspaceGit { return s.workspaceGit }
	cfg.flowReader = func() core.FlowReadClient { return s.flowReader }
	cfg.flowCopier = func() core.FlowCopier { return s.flowCopier }
	cfg.flowSaver = func() core.FlowSaver { return s.flowSaver }
	s.http = &http.Server{
		Handler:           s.updateAdmission(newHandler(port, s.fleet, s.checks, s.hub, s.done, cfg, launch, s.chat)),
		ReadHeaderTimeout: 10 * time.Second,
	}
	s.http.RegisterOnShutdown(func() { s.doneOnce.Do(func() { close(s.done) }) })
	return s
}

// SetChatInvoker は対話の欄の実行エンジン（core.ChatConversationInvoker）を渡す。Serve の前に呼ぶ。渡さなければ、
// 文を送る口は 503 を返す。
func (s *Server) SetChatInvoker(inv core.ChatConversationInvoker) {
	s.chat.mu.Lock()
	s.chat.invoker = inv
	s.chat.mu.Unlock()
}

// SetWorkspaceGit はワークスペースの Git の口（設定の書き換えのコミットに使う）を渡す。Serve の前に呼ぶ。
// 渡さなければ、書き換えの結果は「コミットできなかった」になる。
func (s *Server) SetWorkspaceGit(git core.WorkspaceGit) { s.workspaceGit = git }

// SetFlowReader はフローの定義を読む口（core.FlowReadClient）と、その口が起動する自分の実行ファイルの絶対パスを渡す。
// Serve の前に呼ぶ。実行ファイルのパスは、各ワークスペースのストアを開くときにストアへ渡す（core はパスを決めない）。
// 渡さなければ、フローの一覧と詳細の API は 503 を返す。
func (s *Server) SetFlowReader(reader core.FlowReadClient, executable string) {
	s.flowReader = reader
	s.fleet.setFlowExecutable(executable)
}

// SetFlowCopier はフローの複製の API が複製を行う口（core.FlowCopier）を渡す。Serve の前に呼ぶ。渡さなければ、複製の API は 503 を返す。
func (s *Server) SetFlowCopier(c core.FlowCopier) { s.flowCopier = c }

// SetFlowSaver はフローの保存の API が保存を行う口（core.FlowSaver）を渡す。Serve の前に呼ぶ。渡さなければ、保存の API は 503 を返す。
func (s *Server) SetFlowSaver(c core.FlowSaver) { s.flowSaver = c }

// Addr は待ち受けのアドレス。
func (s *Server) Addr() net.Addr { return s.ln.Addr() }

// Done は Shutdown が始まると閉じる。SSE のような長い接続のハンドラは、
// これを見て自分で接続を閉じる（http.Server.Shutdown は長い接続を待つため）。
func (s *Server) Done() <-chan struct{} { return s.done }

// Serve は Shutdown されるまで配信する。Shutdown による正常な終了は nil。
func (s *Server) Serve() error {
	err := s.http.Serve(s.ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown は新しい要求を受け付けず、処理中の要求を待ってから返る。
// 待ちが上限（shutdownTimeout）を超えたら残りの接続を閉じて nil を返す
// （終了コード 0 で終わるため。上限を超えた要求は打ち切られる）。
func (s *Server) Shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	err := s.http.Shutdown(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		err = s.http.Close()
	}
	// 対話の欄のプロセスは、ストアを閉じる前にすべて止める。
	s.chat.stopAll()
	s.checks.close() // 裏で聞いている GitHub への問い合わせを止めて、終わりを待つ
	s.hub.wait()
	s.fleet.Close()
	return err
}

func newHandler(port int, fleet *Fleet, checks *checkCache, hub *eventHub, done <-chan struct{}, cfg eventsConfig, launch CycleStarter, chat *chatRunner) http.Handler {
	token, err := newCSRF(port)
	if err != nil {
		panic(err) // crypto/rand が読めない環境では安全な値を作れない
	}
	mux := http.NewServeMux()
	mux.Handle("/api/v1/events", eventsHandler(hub, done, cfg))
	mux.HandleFunc("/api/v1/workspaces", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		writeJSON(w, http.StatusOK, workspaceList(fleet.Statuses(r.Context())))
	})
	mux.HandleFunc("/api/v1/workspaces/{name}/status", statusHandler(fleet, checks, newIssueCache(defaultIssueListTTL)))
	mux.HandleFunc("/api/v1/workspaces/{name}/challenges", challengesHandler(fleet, checks, cfg.now))
	mux.HandleFunc("/api/v1/workspaces/{name}/tree", treeHandler(fleet, cfg.now))
	mux.HandleFunc("/api/v1/workspaces/{name}/flow-metrics", flowMetricsHandler(fleet, cfg.now))
	mux.HandleFunc("/api/v1/workspaces/{name}/before-start-metrics", beforeStartMetricsHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/challenges/{id}", challengeHandler(fleet, checks, cfg))
	mux.HandleFunc("/api/v1/workspaces/{name}/challenges/{id}/approval", approvalSummaryHandler(fleet, newGitHubSource))
	mux.HandleFunc("/api/v1/workspaces/{name}/challenges/{id}/spec", challengeSpecHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/challenges/{id}/approve", approveHandler(fleet, checks, cfg, launch, newGitHubSource))
	mux.HandleFunc("/api/v1/workspaces/{name}/challenges/{id}/reject", rejectHandler(fleet, launch))
	mux.HandleFunc("/api/v1/workspaces/{name}/challenges/{id}/pass", passHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/challenges/{id}/survey", surveyHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat", chatGetHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat/waiting", chatWaitingHandler(chat))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat/messages", chatMessagesHandler(chat))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat/runtime", chatRuntimeHandler(chat))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat/stop", chatStopHandler(chat))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat/compact", chatCompactHandler(chat))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat/new", chatNewHandler(chat))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat/prompts/{id}/answer", chatAnswerHandler(chat))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat/additions/{id}/cancel", chatAdditionCancelHandler(chat))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat/sessions", chatSessionsHandler(chat))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat/sessions/{id}/resume", chatResumeHandler(chat))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat/sessions/{id}/name", chatSessionNameHandler(chat))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat/name", chatNameHandler(chat))
	mux.HandleFunc("/api/v1/workspaces/{name}/chat/sessions/{id}/transcript", chatTranscriptHandler(chat))
	mux.HandleFunc("/api/v1/workspaces/{name}/challenges/{id}/holds/{hold}/answer", holdAnswerHandler(fleet, launch))
	mux.HandleFunc("/api/v1/workspaces/{name}/operations/{id}/answer", operationAnswerHandler(fleet, cfg.startRelease))
	mux.HandleFunc("/api/v1/workspaces/{name}/close-issue/{id}", issueCloseHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/ingest", ingestHandler(fleet, newGitHubIssueSource, launch))
	mux.HandleFunc("/api/v1/workspaces/{name}/notices", noticesHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/provisional-decisions", provisionalDecisionsHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/provisional-decisions/confirm", provisionalConfirmHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/provisional-decisions/{id}/correct", provisionalCorrectHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/goals", goalsHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/goals/add", goalsWriteHandler(fleet, goalWriteAdd))
	mux.HandleFunc("/api/v1/workspaces/{name}/goals/{id}/edit", goalsWriteHandler(fleet, goalWriteEdit))
	mux.HandleFunc("/api/v1/workspaces/{name}/goals/{id}/withdraw", goalsWriteHandler(fleet, goalWriteWithdraw))
	mux.HandleFunc("/api/v1/workspaces/{name}/settings", settingsHandler(fleet, cfg.workspaceGit))
	mux.HandleFunc("/api/v1/workspaces/{name}/priorities", prioritiesHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/flows", flowsListHandler(fleet, cfg.flowReader))
	mux.HandleFunc("/api/v1/workspaces/{name}/flows/{flow}", flowDetailHandler(fleet, cfg.flowReader))
	mux.HandleFunc("/api/v1/workspaces/{name}/flows/{flow}/copy", flowCopyHandler(fleet, cfg.flowCopier, cfg.workspaceGit))
	mux.HandleFunc("/api/v1/workspaces/{name}/benchmark/sets", benchmarkSetsHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/benchmark/runs", benchmarkRunsHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/benchmark/results", benchmarkResultsHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/flows/{flow}/save", flowSaveHandler(fleet, cfg.flowSaver, cfg.workspaceGit))
	mux.HandleFunc("/api/v1/workspaces/{name}/cycle", cycleHandler(fleet, launch))
	mux.HandleFunc("/api/v1/workspaces/{name}/cycle/scope", cycleScopeHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/cycle/stop", cycleStopHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/runs", runsHandler(fleet))
	mux.HandleFunc("/api/v1/workspaces/{name}/runs/{id}/report", runReportHandler(fleet))
	mux.HandleFunc("/api/v1/needs-human", needsHumanHandler(fleet))
	mux.HandleFunc("/api/v1/questions", questionsHandler(fleet))
	notFound := func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, CodeNotFound, "not found")
	}
	mux.Handle("/", uiHandler(uiFS(), notFound, token))
	// 試作を配る口は、ServeMux のパスの整え（`..` や `//` を含むパスの転送）より前で受ける。guard と csrfGuard は通る。
	protos := prototypeHandler(fleet)
	top := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, prototypesPrefix) {
			protos(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
	return guard(port, csrfGuard(token, top))
}

// guard は Host と Origin を検査し、許可されない要求を core（next）を
// 呼ばずに 403 で拒否する（DNS rebinding と他のサイトからの要求への対策）。
func guard(port int, next http.Handler) http.Handler {
	p := strconv.Itoa(port)
	allowedHosts := []string{"localhost:" + p, LoopbackHost + ":" + p}
	allowedOrigins := []string{"http://localhost:" + p, "http://" + LoopbackHost + ":" + p}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !containsFold(allowedHosts, r.Host) {
			writeError(w, http.StatusForbidden, CodeForbiddenOrigin, fmt.Sprintf("host %q は許可されていない", r.Host))
			return
		}
		for _, o := range r.Header.Values("Origin") {
			if !containsFold(allowedOrigins, o) {
				writeError(w, http.StatusForbidden, CodeForbiddenOrigin, fmt.Sprintf("origin %q は許可されていない", o))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func containsFold(list []string, v string) bool {
	for _, a := range list {
		if strings.EqualFold(a, v) {
			return true
		}
	}
	return false
}

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Problems は、保存した後の定義が検査を通らないときの 400 だけが持つ誤りの一覧（ほかの誤りは欄を出さない）。
	Problems []view.FlowProblem `json:"problems,omitempty"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorBody{Error: errorDetail{Code: code, Message: message}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func workspaceList(statuses []WorkspaceStatus) view.WorkspaceList {
	out := view.WorkspaceList{Workspaces: make([]view.Workspace, 0, len(statuses))}
	for _, st := range statuses {
		vw := view.Workspace{Name: st.Name, Path: st.Path, State: st.State}
		if st.State != StateOK && st.Err != nil {
			msg := st.Err.Error()
			vw.Error = &msg
		}
		out.Workspaces = append(out.Workspaces, vw)
	}
	return out
}

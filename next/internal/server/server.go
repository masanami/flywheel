// Package server は、画面と API の窓口。鍵を確かめ、操作を work と engine に渡し、記録を画面の形で返す。
package server

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/engine"
	"github.com/masanami/flywheel/next/internal/harness"
	"github.com/masanami/flywheel/next/internal/isolate"
	"github.com/masanami/flywheel/next/internal/method"
	"github.com/masanami/flywheel/next/internal/resource"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/view"
	"github.com/masanami/flywheel/next/internal/work"
)

//go:embed all:dist
var dist embed.FS

type Server struct {
	Engine *engine.Engine
	Work   *work.Service
	Token  string
	Hosts  []string // 受け付ける Host（このサーバの番号だけ）
	Log    *slog.Logger
}

// Handler は全部の道。/api は鍵が要る。画面のファイルに記録は含まれない。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", s.state)
	mux.HandleFunc("GET /api/run", s.run)
	mux.HandleFunc("GET /api/setup", s.setup)
	mux.HandleFunc("POST /api/action", s.action)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { fail(w, 404, "その操作はありません") })
	mux.HandleFunc("/", static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		// 別の名前でこの番号に来た要求（DNS の付け替え）と、別のサイトからの要求を断る。
		ok := false
		for _, host := range s.Hosts {
			ok = ok || r.Host == host
		}
		if o := r.Header.Get("Origin"); !ok || (o != "" && o != "http://"+r.Host) {
			fail(w, 403, "この接続元からは使えません")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
			key, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !found || subtle.ConstantTimeCompare([]byte(key), []byte(s.Token)) != 1 {
				h.Set("WWW-Authenticate", "Bearer")
				fail(w, 401, "接続の鍵がありません。起動時に表示された URL から開いてください")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func static(w http.ResponseWriter, r *http.Request) {
	root, _ := fs.Sub(dist, "dist")
	name := strings.TrimPrefix(r.URL.Path, "/")
	if st, err := fs.Stat(root, name); name == "" || err != nil || st.IsDir() {
		if strings.Contains(name, ".") {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
	}
	b, err := fs.ReadFile(root, name)
	if err != nil {
		http.Error(w, "画面が組み込まれていません。make build で作り直してください", http.StatusNotFound)
		return
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if t := mime.TypeByExtension(filepath.Ext(name)); t != "" {
		w.Header().Set("Content-Type", t)
	}
	_, _ = w.Write(b)
}

func fail(w http.ResponseWriter, status int, msg string) {
	write(w, status, map[string]any{"error": msg})
}

func write(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":"応答を作れません"}`, 500)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func (s *Server) error(w http.ResponseWriter, err error) {
	var e *work.Error
	switch {
	case errors.As(err, &e):
		fail(w, e.Status, e.Msg)
	case errors.Is(err, store.ErrNotFound):
		fail(w, 404, err.Error())
	default:
		s.Log.Error("操作に失敗しました", "err", err)
		fail(w, 500, "操作に失敗しました: "+err.Error())
	}
}

// ---- 参照 ----

type workspaceInfo struct {
	Name     string `json:"name"`
	Demo     bool   `json:"demo"`
	Repo     string `json:"repo"`
	Dir      string `json:"dir"`
	Confined bool   `json:"confined"` // 検査の書き込み先と通信を OS で制限できるか
}

// chatBody は会話の一覧の 1 件に、続ける仕組みの様子を添えたもの。
type chatBody struct {
	view.Chat
	engine.ChatState
}

type stateBody struct {
	view.State
	Chats     []chatBody       `json:"conversations"`
	Workspace workspaceInfo    `json:"workspace"`
	Slots     []slotBody       `json:"slots"`
	Limits    []resource.Limit `json:"limits"`
	Quotas    []resource.Quota `json:"quotas"`  // 契約枠。取得できないハーネスも、その理由とともに示す
	Unknown   []string         `json:"unknown"` // 読めなかったもの: slots|limits|quotas。空いている、制限が無い、取得していない、とは言えない
}

// slotBody は枠の使用状況。枠は PC 全体で共有するが、別のワークスペースの名前や仕事は渡さない。
type slotBody struct {
	Name    string    `json:"name"`
	Limit   int       `json:"limit"`
	Holders []useBody `json:"holders"`
}

type useBody struct {
	By    string `json:"by"` // self|other|unknown
	RunID string `json:"runId,omitempty"`
	Role  string `json:"role,omitempty"`
}

// slotUse は、記した値が一致する使用だけを自分のものとする。値を記さない前の版が取った枠は、
// 名前の同じワークスペースが並ぶことがあるので、自分のものとは言い切らない。
func slotUse(all []resource.SlotState, owner, name string) []slotBody {
	out := []slotBody{}
	for _, s := range all {
		b := slotBody{Name: s.Name, Limit: s.Limit, Holders: []useBody{}}
		for _, h := range s.Holders {
			u := useBody{By: "other"}
			switch {
			case h.Owner == owner:
				u = useBody{By: "self", RunID: h.Run, Role: h.Role}
			case h.Owner == "" && (h.Holder == "" || strings.HasPrefix(h.Holder, name+" ")):
				u.By = "unknown"
			}
			b.Holders = append(b.Holders, u)
		}
		out = append(out, b)
	}
	return out
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	rec, err := records(s.Engine.Store)
	if err != nil {
		s.error(w, err)
		return
	}
	unknown := []string{}
	slots, err := s.Engine.Machine.Slots()
	if err != nil { // 枠を読めなくても、仕事と判断は見られるようにする
		s.Log.Error("枠の使用状況を読めません", "err", err)
		unknown = append(unknown, "slots")
	}
	body := stateBody{State: view.Build(*rec), Slots: slotUse(slots, s.Engine.Owner(), filepath.Base(s.Engine.Dir)), Limits: []resource.Limit{}, Quotas: []resource.Quota{}, Workspace: workspaceInfo{
		Name: filepath.Base(s.Engine.Repo.Source), Demo: s.Engine.Demo, Repo: s.Engine.Repo.Source, Dir: s.Engine.Dir, Confined: isolate.CanConfine()}}
	body.Chats = []chatBody{}
	for _, c := range body.State.Chats {
		b := chatBody{Chat: c}
		if !c.Past {
			if b.ChatState, err = s.Engine.Chat(c.ID); err != nil {
				s.error(w, err)
				return
			}
			if b.Lost == "" {
				b.Lost = c.Broken
			}
		}
		body.Chats = append(body.Chats, b)
	}
	for _, name := range slices.Sorted(maps.Keys(s.Engine.Harness)) {
		l, err := s.Engine.Machine.Blocked(name)
		if err != nil {
			s.Log.Error("利用制限を読めません", "harness", name, "err", err)
			unknown = append(unknown, "limits")
		} else if l != nil {
			l.Reason = "" // 別のワークスペースの処理の出力が入ることがある
			body.Limits = append(body.Limits, *l)
		}
		q, err := s.Engine.Machine.Quota(name)
		if err != nil { // 記録が読めなくても、画面の全体は出す
			s.Log.Error("契約枠の記録を読めません", "harness", name, "err", err)
			unknown = append(unknown, "quotas")
		}
		q.How = harness.QuotaSource(name)
		body.Quotas = append(body.Quotas, q)
	}
	slices.Sort(unknown)
	body.Unknown = slices.Compact(unknown)
	b, err := json.Marshal(body)
	if err != nil {
		s.error(w, err)
		return
	}
	sum := sha256.Sum256(b)
	tag := `"` + hex.EncodeToString(sum[:12]) + `"`
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(b)
}

// records は、一貫した時点の全部の記録を読む。
func records(st *store.Store) (*view.Records, error) {
	r := &view.Records{Now: time.Now().UnixMilli()}
	return r, st.Read(func(t *store.Tx) error {
		var err error
		get := func(fn func() error) {
			if err == nil {
				err = fn()
			}
		}
		get(func() (e error) { r.Settings, e = t.Settings(); return })
		get(func() (e error) { r.Requests, e = store.List[domain.Request](t); return })
		get(func() (e error) { r.Issues, e = store.List[domain.Issue](t); return })
		get(func() (e error) { r.Runs, e = store.List[domain.Run](t); return })
		get(func() (e error) { r.Attempts, e = store.List[domain.Attempt](t); return })
		get(func() (e error) { r.Evidence, e = store.List[domain.Evidence](t); return })
		get(func() (e error) { r.Decisions, e = store.List[domain.Decision](t); return })
		get(func() (e error) { r.Candidates, e = store.List[domain.Candidate](t); return })
		get(func() (e error) { r.Messages, e = store.List[domain.Message](t); return })
		get(func() (e error) { r.Methods, e = store.List[domain.Method](t); return })
		get(func() (e error) { r.Events, e = t.Recent(200); return })
		get(func() (e error) { r.Since, e = t.Events(r.Settings.Seen, 0); return })
		get(func() (e error) { r.LastSeq, e = t.LastSeq(); return })
		return err
	})
}

type runBody struct {
	Run      view.Run          `json:"run"`
	Attempts []domain.Attempt  `json:"attempts"`
	Evidence []domain.Evidence `json:"evidence"`
	Method   *domain.Method    `json:"method"`
	Diff     string            `json:"diff"`
	Tests    []testFile        `json:"tests"`
	Fetch    string            `json:"fetch"` // 提出版を手元で見るためのコマンド
}

type testFile struct {
	Name string `json:"name"`
	Body string `json:"body"`
}

func (s *Server) run(w http.ResponseWriter, r *http.Request) {
	b := runBody{Tests: []testFile{}}
	id := r.URL.Query().Get("id")
	err := s.Engine.Store.Read(func(t *store.Tx) error {
		run, err := store.Get[domain.Run](t, id)
		if err != nil {
			return err
		}
		if b.Attempts, err = store.Under[domain.Attempt](t, id); err != nil {
			return err
		}
		if b.Evidence, err = store.Under[domain.Evidence](t, id); err != nil {
			return err
		}
		b.Run = view.BuildRun(*run, b.Attempts, b.Evidence)
		if run.MethodVersion != "" {
			b.Method, err = store.Get[domain.Method](t, run.MethodVersion)
		}
		return err
	})
	if err != nil {
		s.error(w, err)
		return
	}
	x := b.Run.Run
	if x.Base != "" && x.Revision != "" {
		if b.Diff, err = s.Engine.Diff(r.Context(), x.Base, x.Revision); err != nil {
			s.error(w, err)
			return
		}
		if n := len(x.Submissions); n > 0 {
			b.Fetch = s.Engine.FetchCommand(x)
		}
	}
	if x.Suite != nil {
		b.Tests = readTests(s.Engine.SuiteDir(x.Suite.Hash))
	}
	write(w, 200, b)
}

func readTests(dir string) []testFile {
	out := []testFile{}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || len(out) >= 20 {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer func() { _ = f.Close() }()
		body, _ := io.ReadAll(io.LimitReader(f, 32<<10))
		rel, _ := filepath.Rel(dir, p)
		if bytes.IndexByte(body, 0) >= 0 {
			body = []byte("（文字ではないファイル）")
		}
		out = append(out, testFile{Name: rel, Body: string(body)})
		return nil
	})
	return out
}

type harnessInfo struct {
	Name        string   `json:"name"`
	Ready       string   `json:"ready"` // 使えない理由。空なら起動できる
	Enforced    []string `json:"enforced"`
	NotEnforced []string `json:"notEnforced"`
}

type setupBody struct {
	Methods   []domain.Method `json:"methods"`
	Problems  []string        `json:"problems"`
	Harnesses []harnessInfo   `json:"harnesses"`
	Knowledge string          `json:"knowledge"`
	Fleet     string          `json:"fleet"`
	Confined  bool            `json:"confined"`
}

// setup は、設定と改善の画面に要る、いまの構成。
func (s *Server) setup(w http.ResponseWriter, _ *http.Request) {
	dir := filepath.Join(s.Engine.Dir, "methods")
	b := setupBody{Methods: []domain.Method{}, Problems: []string{}, Harnesses: []harnessInfo{}, Knowledge: filepath.Join(s.Engine.Dir, "knowledge"), Fleet: s.Engine.Machine.Home(), Confined: isolate.CanConfine()}
	names, err := method.Names(dir)
	if err != nil {
		s.error(w, err)
		return
	}
	for _, n := range names {
		m, err := method.Load(dir, n)
		if err != nil {
			b.Problems = append(b.Problems, err.Error())
		} else {
			b.Methods = append(b.Methods, *m)
		}
	}
	for _, name := range []string{"claude", "codex", "demo"} {
		cfg, ok := s.Engine.Harness[name]
		if !ok {
			continue
		}
		h := harness.New(name)
		info := harnessInfo{Name: name}
		if err := h.Available(cfg); err != nil {
			info.Ready = err.Error()
		}
		info.Enforced, info.NotEnforced = h.Limits(cfg)
		b.Harnesses = append(b.Harnesses, info)
	}
	write(w, 200, b)
}

// ---- 操作 ----

func (s *Server) action(w http.ResponseWriter, r *http.Request) {
	if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/json" {
		fail(w, 415, "Content-Type は application/json にしてください")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		fail(w, 413, "内容が大きすぎます")
		return
	}
	var a struct {
		work.Action
		Retry   bool           `json:"retry"`
		Develop *domain.Agent  `json:"develop"`
		Accept  *domain.Agent  `json:"accept"`
		Review  *domain.Agent  `json:"review"`
		Advise  *domain.Agent  `json:"advise"`
		Verify  *string        `json:"verify"`
		Slots   map[string]int `json:"slots"`

		Answers map[string]string `json:"answers"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		fail(w, 400, "内容を読めません: "+err.Error())
		return
	}
	var out work.Result
	switch a.Action.Action {
	case "candidate":
		out, err = s.Engine.Candidate(r.Context(), a.Retry)
	case "method":
		out, err = s.saveMethod(a.ID, a.Verify, a.Develop, a.Accept, a.Review, a.Advise)
	case "consult-answer":
		out, err = s.Engine.ReplyAsk(a.Key, a.ConversationID, a.ID, a.Answers)
	case "slots":
		if err = s.Engine.Machine.SetLimits(a.Slots); err != nil {
			err = &work.Error{Status: 400, Msg: err.Error()}
		}
		out.OK = err == nil
	default:
		out, err = s.Work.Do(a.Action)
	}
	if err != nil {
		s.error(w, err)
		return
	}
	write(w, 200, out)
}

func (s *Server) saveMethod(name string, verify *string, agents ...*domain.Agent) (work.Result, error) {
	dir := filepath.Join(s.Engine.Dir, "methods")
	m, err := method.Load(dir, name)
	if m == nil {
		return work.Result{}, &work.Error{Status: 404, Msg: err.Error()}
	}
	for i, to := range []*domain.Agent{&m.Develop, &m.Accept, &m.Review, &m.Advise} {
		if agents[i] == nil {
			continue
		}
		if _, ok := s.Engine.Harness[agents[i].Harness]; !ok {
			return work.Result{}, &work.Error{Status: 400, Msg: "ハーネス " + agents[i].Harness + " はこの環境で使えません"}
		}
		*to = *agents[i]
	}
	if verify != nil {
		m.Verify = *verify
	}
	if err := method.Save(dir, *m); err != nil {
		return work.Result{}, &work.Error{Status: 400, Msg: err.Error()}
	}
	err = s.Engine.Store.Write(func(t *store.Tx) error {
		return t.Emit(domain.Event{Kind: "method.changed", Actor: "user", Text: m.Title})
	})
	return work.Result{OK: true, ID: name}, err
}

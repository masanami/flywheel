// Package store は SQLite への永続化。状態の更新とイベントを同じトランザクションで記録する。
//
// 種類ごとの表に、検索と一意性に使う列と、内容の JSON を置く。書き込みは 1 本の接続で直列になるので、
// トランザクションの中で読み直してから更新すれば、同時の操作でも片方だけが成立する。
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"modernc.org/sqlite"
)

var (
	ErrNotFound = errors.New("見つかりません")
	// ErrExists は、同じ実行権を別の処理が先に取った。
	ErrExists = errors.New("すでに記録があります")
)

// applicationID はこの製品の DB の印（"FwNx"）。旧版や別の道具の DB を開いたときに気付く。
const applicationID = 0x46774e78

const schemaVersion = 1

// tables は種類ごとの表と、ID の接頭辞。
var tables = map[string]string{
	"requests": "R", "issues": "I", "runs": "E", "attempts": "A", "evidence": "V",
	"decisions": "D", "candidates": "C", "messages": "M", "methods": "", "benches": "B",
	"versions": "L", "flaws": "F", "landings": "P",
}

type Store struct {
	db     *sql.DB
	mu     sync.Mutex
	notify chan struct{} // 書き込みのたびに閉じて作り直す
}

// Open は DB を開く。create が false なら、無いファイルを作らない。
func Open(path string, create bool) (*Store, error) {
	st, err := os.Stat(path)
	if err != nil && (!errors.Is(err, os.ErrNotExist) || !create) {
		return nil, fmt.Errorf("DB を開けません: %w", err)
	}
	fresh := err != nil || st.Size() == 0
	if fresh && !create {
		return nil, fmt.Errorf("DB %s が空です", path)
	}
	// SQLite に新規作成を任せると、umask によっては他の利用者にも読める。
	// 既存のファイルの権限は変えず、新しい DB だけを所有者専用で作る。
	if errors.Is(err, os.ErrNotExist) {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err != nil {
			return nil, fmt.Errorf("DB を作成できません: %w", err)
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
	}
	q := url.Values{"_txlock": {"immediate"}, "_pragma": {"busy_timeout(10000)", "foreign_keys(1)", "synchronous(FULL)"}}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, notify: make(chan struct{})}
	if fresh {
		err = s.create()
	} else {
		err = s.verify()
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) create() error {
	var b strings.Builder
	b.WriteString("BEGIN IMMEDIATE;\n")
	for t := range tables {
		b.WriteString(tableSQL(t))
	}
	b.WriteString(`CREATE TABLE events (seq INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, actor TEXT NOT NULL,
 request TEXT NOT NULL, issue TEXT NOT NULL, run TEXT NOT NULL, text TEXT NOT NULL, at INTEGER NOT NULL);
CREATE TABLE cursors (name TEXT PRIMARY KEY, seq INTEGER NOT NULL);
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE commands (key TEXT PRIMARY KEY, request TEXT NOT NULL, response TEXT NOT NULL, at INTEGER NOT NULL);
`)
	fmt.Fprintf(&b, "PRAGMA application_id=%d;\nPRAGMA user_version=%d;\nCOMMIT;", applicationID, schemaVersion)
	_, err := s.db.Exec(b.String())
	return err
}

func tableSQL(t string) string {
	return fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (n INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE, parent TEXT NOT NULL, claim TEXT UNIQUE, doc TEXT NOT NULL);\n", t) +
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s_parent ON %s(parent);\n", t, t)
}

func (s *Store) verify() error {
	var app, version int
	if err := s.db.QueryRow("PRAGMA application_id").Scan(&app); err != nil {
		return fmt.Errorf("DB を読めません: %w", err)
	}
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if app != applicationID {
		return errors.New("この DB は刷新版 Flywheel のものではありません。内容は変更していません")
	}
	if version != schemaVersion {
		return fmt.Errorf("DB の版 %d には対応していません（対応は %d）", version, schemaVersion)
	}
	// 後から増えた表。前の版はこの表を読まないので、DB の版は変えず、前の版にも戻せるままにする。
	for _, t := range []string{"benches", "versions", "flaws", "landings"} {
		if _, err := s.db.Exec(tableSQL(t)); err != nil {
			return err
		}
	}
	return nil
}

// Changed は、次の書き込みで閉じるチャンネル。
func (s *Store) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.notify
}

type Tx struct {
	tx    *sql.Tx
	now   int64
	wrote bool
}

// Now はこのトランザクションの時刻（ミリ秒）。
func (t *Tx) Now() int64 { return t.now }

// Write は fn を 1 つのトランザクションで行う。fn の中で AI・プロセス・Git・通信を待たない。
func (s *Store) Write(fn func(*Tx) error) error {
	wrote, err := s.run(fn)
	if err == nil && wrote {
		s.mu.Lock()
		close(s.notify)
		s.notify = make(chan struct{})
		s.mu.Unlock()
	}
	return err
}

func (s *Store) run(fn func(*Tx) error) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	t := &Tx{tx: tx, now: time.Now().UnixMilli()}
	if err := fn(t); err != nil {
		return false, err
	}
	return t.wrote, tx.Commit()
}

// Read は一貫した時点の状態を読む。
func (s *Store) Read(fn func(*Tx) error) error {
	_, err := s.run(func(t *Tx) error {
		if err := fn(t); err != nil {
			return err
		}
		if t.wrote {
			return errors.New("読み取りの中で書き込もうとしました")
		}
		return nil
	})
	return err
}

// ---- 種類ごとの記録 ----

// row は、記録の置き場所。claim は「同時に 1 つだけ」を DB で守るための値。
func row(v any) (table, id, parent, claim string) {
	switch d := v.(type) {
	case *domain.Request:
		return "requests", d.ID, "", ""
	case *domain.Issue:
		return "issues", d.ID, d.RequestID, ""
	case *domain.Run:
		c := ""
		if d.Kind == domain.KindTrial {
			return "runs", d.ID, d.BenchID, "trial:" + d.ID // 終わっても空けない。同じ試行は 1 度だけ
		} else if d.Kind == domain.KindChoose && d.Active() {
			c = "choose:" + d.IssueID
		} else if (d.Kind == domain.KindReview || d.Kind == domain.KindUpstream) && d.Active() {
			c = d.Kind // 保存先に 1 つずつ
		} else if d.Kind == domain.KindDevelop && d.Active() {
			c = "issue:" + d.IssueID // 1 つの課題で動く開発は同時に 1 つ
		} else if d.Active() && d.RequestID != "" && d.MessageID == "" {
			c = d.Kind + ":" + d.RequestID
		}
		return "runs", d.ID, d.RequestID, c
	case *domain.Attempt:
		return "attempts", d.ID, d.RunID, fmt.Sprintf("%s/%s/%d/%d", d.RunID, d.Role, d.Round, d.Try)
	case *domain.Evidence:
		return "evidence", d.ID, d.RunID, d.AttemptID // 同じ試行の結果は 1 度だけ取り込む
	case *domain.Decision:
		return "decisions", d.ID, d.RequestID, ""
	case *domain.Candidate:
		c := ""
		if d.Status != "failed" {
			c = d.Key // 同じ組のフル検査は 1 度だけ
		}
		return "candidates", d.ID, "", c
	case *domain.Message:
		return "messages", d.ID, d.Kind + ":" + d.TargetID, ""
	case *domain.Method:
		return "methods", d.Version, d.Name, ""
	case *domain.Bench:
		return "benches", d.ID, "", ""
	case *domain.Version:
		return "versions", d.ID, "", fmt.Sprintf("after:%d", d.N-1) // 同じ版の次になれるのは 1 つだけ
	case *domain.Flaw:
		return "flaws", d.ID, d.RunID, d.RunID + "/" + d.Finding.ID // 同じ指摘は 1 度だけ取り込む
	case *domain.Landing:
		c := ""
		if d.Status == domain.LandReady {
			c = "ready" // 進めている反映は 1 つだけ
		}
		return "landings", d.ID, d.CandidateID, c
	}
	panic(fmt.Sprintf("store: 知らない型 %T", v))
}

// Insert は新しい記録を加える。ID が空なら採番する。実行権がぶつかれば ErrExists。
func Insert[T any](t *Tx, v *T) error {
	table, id, _, _ := row(v)
	if id == "" {
		var n int64
		if err := t.tx.QueryRow("SELECT COALESCE(MAX(n),0)+1 FROM " + table).Scan(&n); err != nil {
			return err
		}
		setID(v, tables[table]+"-"+strconv.FormatInt(n, 10))
	}
	table, id, parent, claim := row(v)
	doc, err := json.Marshal(v)
	if err != nil {
		return err
	}
	t.wrote = true
	_, err = t.tx.Exec("INSERT INTO "+table+"(id,parent,claim,doc) VALUES(?,?,?,?)", id, parent, null(claim), string(doc))
	return unique(err)
}

// Update は既存の記録を置き換える。
func Update[T any](t *Tx, v *T) error {
	table, id, parent, claim := row(v)
	doc, err := json.Marshal(v)
	if err != nil {
		return err
	}
	t.wrote = true
	res, err := t.tx.Exec("UPDATE "+table+" SET parent=?,claim=?,doc=? WHERE id=?", parent, null(claim), string(doc), id)
	if err != nil {
		return unique(err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, fmt.Errorf("%s %w", id, ErrNotFound))
	}
	return nil
}

func setID(v any, id string) {
	switch d := v.(type) {
	case *domain.Request:
		d.ID = id
	case *domain.Issue:
		d.ID = id
	case *domain.Run:
		d.ID = id
	case *domain.Attempt:
		d.ID = id
	case *domain.Evidence:
		d.ID = id
	case *domain.Decision:
		d.ID = id
	case *domain.Candidate:
		d.ID = id
	case *domain.Message:
		d.ID = id
	case *domain.Bench:
		d.ID = id
	case *domain.Version:
		d.ID = id
	case *domain.Flaw:
		d.ID = id
	case *domain.Landing:
		d.ID = id
	}
}

func null(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func unique(err error) error {
	var e *sqlite.Error
	if errors.As(err, &e) && (e.Code() == 2067 || e.Code() == 1555) { // UNIQUE・PRIMARY KEY の衝突
		return ErrExists
	}
	return err
}

// Get は 1 件を読む。無ければ ErrNotFound。
func Get[T any](t *Tx, id string) (*T, error) {
	v := new(T)
	table, _, _, _ := row(v)
	var doc string
	if err := t.tx.QueryRow("SELECT doc FROM "+table+" WHERE id=?", id).Scan(&doc); errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%s が%w", id, ErrNotFound)
	} else if err != nil {
		return nil, err
	}
	return v, json.Unmarshal([]byte(doc), v)
}

// List は古い順に全部を読む。
func List[T any](t *Tx) ([]T, error) { return query[T](t, "", nil) }

// Under は、親が parent のものを古い順に読む（課題・実行・判断は要求、試行・証拠は実行）。
func Under[T any](t *Tx, parent string) ([]T, error) {
	return query[T](t, " WHERE parent=?", []any{parent})
}

func query[T any](t *Tx, where string, args []any) ([]T, error) {
	table, _, _, _ := row(new(T))
	rows, err := t.tx.Query("SELECT doc FROM "+table+where+" ORDER BY n", args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []T{}
	for rows.Next() {
		var doc sql.RawBytes
		if err := rows.Scan(&doc); err != nil {
			return nil, err
		}
		var v T
		if err := json.Unmarshal(doc, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ---- イベント ----

// Emit は起きたことを記録する。
func (t *Tx) Emit(e domain.Event) error {
	if e.Actor == "" {
		e.Actor = "flywheel"
	}
	t.wrote = true
	_, err := t.tx.Exec("INSERT INTO events(kind,actor,request,issue,run,text,at) VALUES(?,?,?,?,?,?,?)",
		e.Kind, e.Actor, e.RequestID, e.IssueID, e.RunID, e.Text, t.now)
	return err
}

// Events は after より後を古い順に読む。limit が 0 なら全部。
func (t *Tx) Events(after int64, limit int) ([]domain.Event, error) {
	if limit <= 0 {
		limit = -1
	}
	return t.events("SELECT seq,kind,actor,request,issue,run,text,at FROM events WHERE seq>? ORDER BY seq LIMIT ?", after, limit)
}

// Recent は新しいものから limit 件を、古い順に返す。
func (t *Tx) Recent(limit int) ([]domain.Event, error) {
	return t.events("SELECT * FROM (SELECT seq,kind,actor,request,issue,run,text,at FROM events ORDER BY seq DESC LIMIT ?) ORDER BY seq", limit)
}

func (t *Tx) events(q string, args ...any) ([]domain.Event, error) {
	rows, err := t.tx.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Event{}
	for rows.Next() {
		var e domain.Event
		if err := rows.Scan(&e.Seq, &e.Kind, &e.Actor, &e.RequestID, &e.IssueID, &e.RunID, &e.Text, &e.At); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// LastSeq は最後のイベントの番号。
func (t *Tx) LastSeq() (int64, error) {
	var n int64
	err := t.tx.QueryRow("SELECT COALESCE(MAX(seq),0) FROM events").Scan(&n)
	return n, err
}

// Consume は、name が未処理のイベントを順に fn へ渡し、処理した位置を同じトランザクションで進める。
func (s *Store) Consume(name string, fn func(*Tx, domain.Event) error) error {
	return s.Write(func(t *Tx) error {
		var seq int64
		if err := t.tx.QueryRow("SELECT seq FROM cursors WHERE name=?", name).Scan(&seq); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		events, err := t.Events(seq, 200)
		if err != nil || len(events) == 0 {
			return err
		}
		for _, e := range events {
			if err := fn(t, e); err != nil {
				return err
			}
			seq = e.Seq
		}
		t.wrote = true
		_, err = t.tx.Exec("INSERT INTO cursors(name,seq) VALUES(?,?) ON CONFLICT(name) DO UPDATE SET seq=excluded.seq", name, seq)
		return err
	})
}

// ---- 設定と操作の記録 ----

// Meta は無ければ空。
func (t *Tx) Meta(key string) (string, error) {
	var v string
	err := t.tx.QueryRow("SELECT value FROM meta WHERE key=?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (t *Tx) SetMeta(key, value string) error {
	t.wrote = true
	_, err := t.tx.Exec("INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, value)
	return err
}

func (t *Tx) Settings() (domain.Settings, error) {
	var s domain.Settings
	v, err := t.Meta("settings")
	if err != nil || v == "" {
		return s, err
	}
	err = json.Unmarshal([]byte(v), &s)
	auto := s.Auto() // 設定が増える前の記録にも、効いている値を示す
	s.AutoProposals = &auto
	return s, err
}

func (t *Tx) SetSettings(s domain.Settings) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return t.SetMeta("settings", string(b))
}

// Command は、同じ鍵の操作にすでに返した応答。無ければ空。
func (t *Tx) Command(key string) (request, response string, err error) {
	err = t.tx.QueryRow("SELECT request,response FROM commands WHERE key=?", key).Scan(&request, &response)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return request, response, err
}

func (t *Tx) SetCommand(key, request, response string) error {
	t.wrote = true
	_, err := t.tx.Exec("INSERT INTO commands(key,request,response,at) VALUES(?,?,?,?)", key, request, response, t.now)
	return err
}

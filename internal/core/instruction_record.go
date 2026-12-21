package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 計画の AI と対話の AI への指示の変更の記録（docs/features/before-start-evaluation.md の「2. 変更の記録」）。
//
// 指示を使う直前に中身のハッシュを取り、同じ対象・同じ種類（flywheel の分か利用者の文書か）の直前の記録と違うときだけ
// 表 instruction_record へ 1 行足す。残すのはハッシュ・相対のパス・時刻だけで、指示の中身・差分・絶対のパスは
// 行にも作業ログにも書き出しにも入れない。記録の失敗は、呼び出し元（計画の判断点・対話の起動）を止めない。

// InstructionChangeTarget は変更の対象。
type InstructionChangeTarget string

// InstructionChangeTarget の値。
const (
	// InstructionTargetSpecDraft は仕様の下書きのやり方（下書きづくりの実行の記録から求める）。
	InstructionTargetSpecDraft InstructionChangeTarget = "spec_draft"
	// InstructionTargetPlanner は計画の AI への指示。
	InstructionTargetPlanner InstructionChangeTarget = "planner"
	// InstructionTargetChat は対話の AI への指示。
	InstructionTargetChat InstructionChangeTarget = "chat"
)

// InstructionChangeKind は変更の種類。
type InstructionChangeKind string

// InstructionChangeKind の値。
const (
	// InstructionKindFlywheelUpdate は flywheel の更新で変わったもの。
	InstructionKindFlywheelUpdate InstructionChangeKind = "flywheel_update"
	// InstructionKindUserDocument は利用者の文書（担当範囲の文書・対話の AI が読む指示の文書）。
	InstructionKindUserDocument InstructionChangeKind = "user_document"
	// InstructionKindAgentCustomized は仕様の下書きのやり方のうち、このエージェントで変えたもの。
	InstructionKindAgentCustomized InstructionChangeKind = "agent_customized"
)

const (
	recordKindFlywheel     = "flywheel"
	recordKindUserDocument = "user_document"
)

// 対話の AI が読む、ワークスペース直下の指示の文書の名前（実行エンジンごと）。
const (
	chatUserDocumentClaude = "CLAUDE.md"
	chatUserDocumentCodex  = "AGENTS.md"
)

// JudgmentInstructionHasher は、判断点の指示文（埋め込み）のハッシュを返す口。internal/invoker の Launcher が実装する
// （core は指示文の中身を知らない）。判断の呼び出しの実行者がこの口を持つときだけ、flywheel の分を記録する。
type JudgmentInstructionHasher interface {
	// JudgmentInstructionSHA256 は j の指示文の本文の sha256（16 進）。
	JudgmentInstructionSHA256(j JudgmentPoint) (string, error)
}

// ChatInstructionHasher は、対話の欄の指示の全体（実行エンジンへ渡すもの）のハッシュを返す口。
// internal/invoker の Launcher が実装する。
type ChatInstructionHasher interface {
	// ChatInstructionSHA256 は対話の欄の指示の全体の sha256（16 進）。
	ChatInstructionSHA256() (string, error)
}

// ChatUserDocumentName は実行エンジンが読む、ワークスペース直下の指示の文書の名前。codex は AGENTS.md、
// それ以外（claude・空）は CLAUDE.md（invoker は engine == "codex" のときだけ Codex を起動し、ほかは Claude Code）。
func ChatUserDocumentName(engine string) string {
	if engine == "codex" {
		return chatUserDocumentCodex
	}
	return chatUserDocumentClaude
}

func contentSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// RecordChatInstructions は対話の AI を起動する直前に呼ぶ。flywheelSHA が空でなければ flywheel の分を、
// engine が読む指示の文書（ワークスペース直下）を利用者の文書として記録する。どちらかが失敗しても、もう一方は記録する。
// 返す誤りは呼び出し元が見るだけで、起動を止める理由にしない。
func (s *Store) RecordChatInstructions(ctx context.Context, engine, flywheelSHA string) error {
	var errs []error
	if flywheelSHA != "" {
		if err := s.recordInstructionHash(ctx, InstructionTargetChat, recordKindFlywheel, "", flywheelSHA); err != nil {
			if errors.Is(err, ErrStoreBusy) {
				return err // 混んでいるときは続けて待たない
			}
			errs = append(errs, err)
		}
	}
	if err := s.recordUserDocument(ctx, InstructionTargetChat, ChatUserDocumentName(engine), nil); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// recordPlannerInstructions は計画の判断点を起動する直前に呼ぶ。invoker が指示のハッシュの口を持つときだけ flywheel の分を、
// pos が非 nil のとき（呼び出しが担当範囲の文書を読んで渡したとき）だけ担当範囲の文書を記録する。
// 担当範囲の文書は、渡したものと同じバイト列からハッシュを取る（読み直さない）。誤りは返すだけで、呼び出し元は無視する。
func (s *Store) recordPlannerInstructions(ctx context.Context, inv JudgmentInvoker, pos *j2Position) error {
	var errs []error
	if h, ok := inv.(JudgmentInstructionHasher); ok {
		sha, err := h.JudgmentInstructionSHA256(JudgmentJ2)
		if err == nil && !isSHA256Hex(sha) {
			err = fmt.Errorf("core: instruction hash of the planner is not a sha256")
		}
		if err == nil {
			err = s.recordInstructionHash(ctx, InstructionTargetPlanner, recordKindFlywheel, "", sha)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	if pos != nil {
		content := pos.Content
		if err := s.recordUserDocument(ctx, InstructionTargetPlanner, pos.Path, &content); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// recordUserDocument は利用者の文書 path（ワークスペースからの相対、または絶対）を記録する。content が非 nil ならそのバイト列から、
// nil ならファイルを読んで、ハッシュを取る。ファイルが無いときは「無い」として記録する。読めないとき・ワークスペースの外のとき・
// 相対のパスで表せないときは、何も足さずに誤りを返す。
func (s *Store) recordUserDocument(ctx context.Context, target InstructionChangeTarget, path string, content *[]byte) error {
	rel, err := s.workspaceRelativePath(path)
	if err != nil {
		return err
	}
	full := filepath.Join(s.workspace, filepath.FromSlash(rel))
	// リンクをたどった先がワークスペースの外なら、相対のパスで表せない文書として記録の失敗にする。
	resolved, rerr := filepath.EvalSymlinks(full)
	absent := false
	switch {
	case rerr == nil:
		root, err := filepath.EvalSymlinks(s.workspace)
		if err != nil {
			return fmt.Errorf("core: the instruction document %q cannot be checked", rel)
		}
		if r, err := filepath.Rel(root, resolved); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
			return fmt.Errorf("core: the instruction document %q is not under the workspace", rel)
		}
		// 通常のファイルだけを読む（名前付きパイプなどを開いて待たない）。
		if fi, err := os.Stat(resolved); err != nil || !fi.Mode().IsRegular() {
			return fmt.Errorf("core: the instruction document %q is not a readable regular file", rel)
		}
	case errors.Is(rerr, os.ErrNotExist):
		absent = true
	default:
		return fmt.Errorf("core: read the instruction document %q: unreadable", rel)
	}
	var sha *string
	switch {
	case absent && content == nil:
		// 無いものは「無い」として記録する（NULL）。
	case content != nil:
		h := contentSHA256(*content)
		sha = &h
	default:
		b, err := os.ReadFile(resolved)
		if err != nil {
			// 中身は出さず、読めなかったことだけを返す（誤りの文に絶対のパスを入れない）。
			return fmt.Errorf("core: read the instruction document %q: unreadable", rel)
		}
		h := contentSHA256(b)
		sha = &h
	}
	return s.recordInstructionRow(ctx, target, recordKindUserDocument, rel, sha)
}

// workspaceRelativePath は path をワークスペースから見た相対のパス（/ 区切り）にする。ワークスペースの外・空・
// ワークスペース自身を指すものは、記録の失敗として誤りにする。
func (s *Store) workspaceRelativePath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("core: the instruction document path is empty")
	}
	abs := path
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(s.workspace, path)
	}
	rel, err := filepath.Rel(filepath.Clean(s.workspace), filepath.Clean(abs))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("core: the instruction document is not under the workspace")
	}
	return filepath.ToSlash(rel), nil
}

func (s *Store) recordInstructionHash(ctx context.Context, target InstructionChangeTarget, kind, path, sha string) error {
	if !isSHA256Hex(sha) {
		return fmt.Errorf("core: instruction hash is not a sha256")
	}
	return s.recordInstructionRow(ctx, target, kind, path, &sha)
}

// recordInstructionRow は、同じ対象・種類の直前の行とハッシュ（NULL は「無い」）が違うときだけ 1 行足す。比べる所と足す所は
// 1 つの書き込みのトランザクションで、同時に呼ばれても同じ中身を 2 行にしない。直前の行が無ければ（最初の記録）足す。
func (s *Store) recordInstructionRow(ctx context.Context, target InstructionChangeTarget, kind, path string, sha *string) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var last sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT content_sha256 FROM instruction_record WHERE target = ? AND kind = ? ORDER BY id DESC LIMIT 1`, string(target), kind).Scan(&last)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		default:
			if last.Valid == (sha != nil) && (sha == nil || last.String == *sha) {
				return nil
			}
		}
		var p any
		if kind == recordKindUserDocument {
			p = path
		}
		var h any
		if sha != nil {
			h = *sha
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO instruction_record (target, kind, path, content_sha256, recorded_at) VALUES (?, ?, ?, ?, ?)`,
			string(target), kind, p, h, formatTimestamp(s.currentTime()))
		return err
	})
	return classifyReadWriteErr(err)
}

// InstructionChange は、指示かやり方が変わった 1 件。
type InstructionChange struct {
	Target InstructionChangeTarget
	Kind   InstructionChangeKind
	// Path は利用者の文書のワークスペースから見た相対のパス（ほかは nil）。
	Path *string
	// At は変わったものが初めて使われた時刻（formatTimestamp の形）。
	At string
}

// ListInstructionChanges は、計画の AI への指示・対話の AI への指示・仕様の下書きのやり方の変更を、時刻の古い順の 1 つの並びで返す
// （同じ時刻は対象・記録の順）。読み取りだけで、ストアを書かない。対象・種類ごとの最初の記録は変更に数えない。
// 仕様の下書きのやり方は、下書きづくり（contract_run の kind = 'spec'）の実行を始めた順に並べ、直前の実行と定義のハッシュが違う実行を変更にする。
func (s *Store) ListInstructionChanges(ctx context.Context) ([]InstructionChange, error) {
	var out []InstructionChange
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, target, kind, path, content_sha256, recorded_at FROM instruction_record ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		type groupKey struct{ target, kind string }
		last := map[groupKey]sql.NullString{}
		seen := map[groupKey]bool{}
		for rows.Next() {
			var id int64
			var target, kind, at string
			var path, sha sql.NullString
			if err := rows.Scan(&id, &target, &kind, &path, &sha, &at); err != nil {
				return err
			}
			k := groupKey{target, kind}
			prev, had := last[k], seen[k]
			last[k], seen[k] = sha, true
			if !had || (prev.Valid == sha.Valid && prev.String == sha.String) {
				continue
			}
			c := InstructionChange{Target: InstructionChangeTarget(target), Kind: InstructionKindFlywheelUpdate, At: at}
			if kind == recordKindUserDocument {
				c.Kind = InstructionKindUserDocument
				if path.Valid {
					p := path.String
					c.Path = &p
				}
			}
			out = append(out, c)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		spec, err := specDraftChanges(ctx, tx)
		if err != nil {
			return err
		}
		out = append(out, spec...)
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	order := map[InstructionChangeTarget]int{InstructionTargetSpecDraft: 0, InstructionTargetPlanner: 1, InstructionTargetChat: 2}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At < out[j].At
		}
		return order[out[i].Target] < order[out[j].Target]
	})
	return out, nil
}

// specRun は下書きづくりの実行 1 件の、定義の比べに使う値。
type specRun struct {
	flow, source, sha, contentSHA sql.NullString
	at                            string
}

// specDraftChanges は下書きづくりの実行の並びから、定義の変わった実行を求める。
func specDraftChanges(ctx context.Context, tx *sql.Tx) ([]InstructionChange, error) {
	rows, err := tx.QueryContext(ctx, `SELECT flow, definition_source, definition_sha256, definition_content_sha256, started_at FROM contract_run WHERE kind = 'spec' ORDER BY started_at, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var prev *specRun
	var out []InstructionChange
	for rows.Next() {
		var r specRun
		if err := rows.Scan(&r.flow, &r.source, &r.sha, &r.contentSHA, &r.at); err != nil {
			return nil, err
		}
		if prev != nil {
			if changed, comparable := specDefinitionChanged(*prev, r); comparable && changed {
				kind := InstructionKindAgentCustomized
				if prev.flow == r.flow && prev.source.String == FlowDefinitionSourceBuiltin && r.source.String == FlowDefinitionSourceBuiltin {
					kind = InstructionKindFlywheelUpdate
				}
				out = append(out, InstructionChange{Target: InstructionTargetSpecDraft, Kind: kind, At: r.at})
			}
		}
		cur := r
		prev = &cur
	}
	return out, rows.Err()
}

// specDefinitionChanged は 2 つの下書きづくりの実行の定義を比べる。両方に全部の中身のハッシュがあればそれで、
// 無ければ両方の YAML だけのハッシュで比べる。どちらでも比べられなければ comparable は偽。
func specDefinitionChanged(a, b specRun) (changed, comparable bool) {
	if a.contentSHA.Valid && b.contentSHA.Valid {
		return a.contentSHA.String != b.contentSHA.String, true
	}
	if a.sha.Valid && b.sha.Valid {
		return a.sha.String != b.sha.String, true
	}
	return false, false
}

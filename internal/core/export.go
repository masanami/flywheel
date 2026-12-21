package core

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

// ストアの全状態の書き出しと再構築（docs/features/m5-tom-migration-and-switchover.md
// §書き出し・§再構築・§IF / API「書き出しの形」）。run のディレクトリのファイルは読み書きしない。
// LLM も呼ばない。

// ExportResult は書き出し（ExportToFile）の結果。
type ExportResult struct {
	// Path は書き出したファイルの絶対パス。
	Path string
	// SchemaVersion は書き出した時点のスキーマの版（PRAGMA user_version）。
	SchemaVersion int
}

// ImportResult は再構築（ImportFromFile）の結果。
type ImportResult struct {
	// Path は読み込んだファイルの絶対パス。
	Path string
	// SchemaVersion は読み込んだ書き出しのスキーマの版。
	SchemaVersion int
}

// isInternalTable は SQLite の内部の表（名前が sqlite_ で始まるもの）かを返す。
// LIKE の `_` は任意の 1 文字に一致するため、SQL ではなく接頭辞で判定する。
func isInternalTable(name string) bool { return strings.HasPrefix(name, "sqlite_") }

type exportColumn struct {
	name string
	pk   int // 主キーの中の位置（1 始まり）。主キーでなければ 0
}

// userTables は sqlite_master の表のうち sqlite_ で始まらないものを名前の昇順で返す。
func userTables(tx *sql.Tx) ([]string, error) {
	rows, err := tx.Query(`SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		if !isInternalTable(n) {
			names = append(names, n)
		}
	}
	return names, rows.Err()
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func tableColumns(tx *sql.Tx, table string) ([]exportColumn, error) {
	rows, err := tx.Query(`SELECT name, pk FROM pragma_table_info(?)`, table)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var cols []exportColumn
	for rows.Next() {
		var c exportColumn
		if err := rows.Scan(&c.name, &c.pk); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}

// orderBy は主キーの列の宣言順の ORDER BY 句（主キーが無い表は rowid）。
func orderBy(cols []exportColumn) string {
	var pks []exportColumn
	for _, c := range cols {
		if c.pk > 0 {
			pks = append(pks, c)
		}
	}
	if len(pks) == 0 {
		return "rowid"
	}
	sort.SliceStable(pks, func(i, j int) bool { return pks[i].pk < pks[j].pk })
	parts := make([]string, len(pks))
	for i, c := range pks {
		parts[i] = quoteIdent(c.name)
	}
	return strings.Join(parts, ", ")
}

// Export はストアの全状態を、1 つの読み取りのトランザクションで読み、書き出しの JSON のバイト列で返す。
// 返す整数は書き出したスキーマの版。ストアを書かない。同じ状態からはバイト単位で同じ列を返す
// （オブジェクトのキーは辞書順、各表の行は主キーの昇順）。
func (s *Store) Export(ctx context.Context) ([]byte, int, error) {
	var version int
	sequences := map[string]any{}
	tables := map[string]any{}
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		names, err := userTables(tx)
		if err != nil {
			return err
		}
		for _, name := range names {
			cols, err := tableColumns(tx, name)
			if err != nil {
				return err
			}
			rows, err := exportRows(ctx, tx, name, cols)
			if err != nil {
				return fmt.Errorf("table %s: %w", name, err)
			}
			tables[name] = rows
		}
		var hasSeq int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'sqlite_sequence'`).Scan(&hasSeq); err != nil {
			return err
		}
		if hasSeq == 0 {
			return nil
		}
		srows, err := tx.QueryContext(ctx, `SELECT name, seq FROM sqlite_sequence ORDER BY name`)
		if err != nil {
			return err
		}
		defer func() { _ = srows.Close() }()
		for srows.Next() {
			var n string
			var seq int64
			if err := srows.Scan(&n, &seq); err != nil {
				return err
			}
			sequences[n] = seq
		}
		return srows.Err()
	})
	if err = classifyReadWriteErr(err); err != nil {
		if errors.Is(err, ErrStoreTooNew) || errors.Is(err, ErrStoreBusy) {
			return nil, 0, err
		}
		return nil, 0, fmt.Errorf("%w: export: %w", ErrStoreError, err)
	}
	doc := map[string]any{"schema_version": version, "sequences": sequences, "tables": tables}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil { // map のキーは encoding/json が辞書順に並べる
		return nil, 0, fmt.Errorf("%w: export: %w", ErrStoreError, err)
	}
	return buf.Bytes(), version, nil
}

func exportRows(ctx context.Context, tx *sql.Tx, table string, cols []exportColumn) ([]map[string]any, error) {
	rows, err := tx.QueryContext(ctx, "SELECT * FROM "+quoteIdent(table)+" ORDER BY "+orderBy(cols))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(names))
		ptrs := make([]any, len(names))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(names))
		for i, n := range names {
			switch v := vals[i].(type) {
			case nil, int64, float64:
				row[n] = v
			case string:
				// encoding/json は UTF-8 として不正なバイト列を黙って U+FFFD に置き換え、往復が一致しなくなる。
				if !utf8.ValidString(v) {
					return nil, fmt.Errorf("column %s holds TEXT that is not valid UTF-8, which the export format cannot keep", n)
				}
				row[n] = v
			case []byte:
				return nil, fmt.Errorf("column %s holds a BLOB, which the export format does not define", n)
			default:
				return nil, fmt.Errorf("column %s holds an unsupported value of type %T", n, v)
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ExportToFile は Export の結果を path へ書く（同じディレクトリの一時ファイルへ書いてから置き換える。
// 既存のファイルは置き換え、途中で失敗しても元のファイルを壊さない）。ストアを書かない。
func (s *Store) ExportToFile(ctx context.Context, path string) (*ExportResult, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("%w: export: %w", ErrStoreError, err)
	}
	data, version, err := s.Export(ctx)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(abs, data); err != nil {
		return nil, fmt.Errorf("%w: export: write %s: %w", ErrStoreError, abs, err)
	}
	return &ExportResult{Path: abs, SchemaVersion: version}, nil
}

func writeFileAtomic(path string, data []byte) error {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return fmt.Errorf("%s is a directory", path)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".export-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func importInvalid(format string, args ...any) error {
	return fmt.Errorf("%w: import: %s", ErrValidation, fmt.Sprintf(format, args...))
}

// parsedExport は読み込んだ書き出し。数は json.Number のまま持つ（INTEGER を float64 で丸めない）。
type parsedExport struct {
	version   int
	sequences map[string]any // 値は json.Number であること（文字列などは importTx が拒否する）
	tables    map[string][]map[string]any
}

func parseExport(data []byte) (*parsedExport, error) {
	// 数の扱い（UseNumber）は値ごとの decodeUseNumber で決める。ここは RawMessage へ分けるだけ。
	dec := json.NewDecoder(bytes.NewReader(data))
	var raw map[string]json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return nil, importInvalid("not a JSON object: %v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, importInvalid("unexpected data after the JSON document")
	}
	for k := range raw {
		if k != "schema_version" && k != "sequences" && k != "tables" {
			return nil, importInvalid("unknown top-level key %q", k)
		}
	}
	for _, k := range []string{"schema_version", "sequences", "tables"} {
		if _, ok := raw[k]; !ok {
			return nil, importInvalid("missing top-level key %q", k)
		}
	}
	p := &parsedExport{}
	var ver json.Number
	if err := decodeUseNumber(raw["schema_version"], &ver); err != nil {
		return nil, importInvalid("schema_version is not an integer")
	}
	v, err := strconv.Atoi(ver.String())
	if err != nil {
		return nil, importInvalid("schema_version is not an integer: %s", ver)
	}
	p.version = v
	if err := decodeUseNumber(raw["sequences"], &p.sequences); err != nil || p.sequences == nil {
		return nil, importInvalid("sequences is not an object of integers")
	}
	if err := decodeUseNumber(raw["tables"], &p.tables); err != nil || p.tables == nil {
		return nil, importInvalid("tables is not an object of row arrays")
	}
	return p, nil
}

func decodeUseNumber(raw json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(dst)
}

// sqlValue は JSON の値を SQLite の値へ写す（整数は int64、小数は float64、文字列、null）。
func sqlValue(v any) (any, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case string:
		return x, nil
	case json.Number:
		if i, err := strconv.ParseInt(x.String(), 10, 64); err == nil {
			return i, nil
		}
		f, err := strconv.ParseFloat(x.String(), 64)
		if err != nil {
			return nil, fmt.Errorf("number %s is out of range", x)
		}
		return f, nil
	default:
		return nil, fmt.Errorf("unsupported value %v", v)
	}
}

// Import は Export が書いた JSON を、すべての表に行が無いストアへ読み込む。1 つの書き込みの
// トランザクションで全表の行と採番の状態（sqlite_sequence）を書き、途中で失敗したら何も残さない。
// 返す整数は読み込んだ書き出しのスキーマの版。次のいずれかなら何も書かず ErrValidation を返す:
// 行のある表がある／スキーマの版が違う／外部キーの違反がある／書き出しが表・列の構成と合わない／
// sequences のキーが tables に無い表の名前／値が整数でない・その表の行の最大の ID より小さい。
//
// 外部キーは循環している（challenge.issues_hold_id→hold、hold.challenge_id→challenge、
// run.resumed_from_run_id→run 自身）ので、トランザクションの中で PRAGMA defer_foreign_keys = ON にして
// 検査をコミットの時点へ遅らせ、コミットの直前に PRAGMA foreign_key_check を自分で実行して、違反は
// ErrValidation にする（コミットの失敗〔SQLite の汎用のエラー〕にしない）。
func (s *Store) Import(ctx context.Context, data []byte) (int, error) {
	p, err := parseExport(data)
	if err != nil {
		return 0, err
	}
	err = s.db.Write(ctx, func(tx *sql.Tx) error { return importTx(ctx, tx, p) })
	if err = classifyReadWriteErr(err); err != nil {
		if errors.Is(err, ErrValidation) || errors.Is(err, ErrStoreTooNew) || errors.Is(err, ErrStoreBusy) {
			return 0, err
		}
		return 0, fmt.Errorf("%w: import: %w", ErrStoreError, err)
	}
	return p.version, nil
}

// ImportFromFile は path のファイルを Import する。読めないファイルは ErrValidation。
// 中身の先頭が gzip の印（0x1f 0x8b。名前は見ない）なら、展開しながら末尾の検査（チェックサムと長さ）まで
// 読み切ってから、圧縮していない書き出しと同じ Import へ渡す。切れた控え・印だけのもの・壊れた圧縮は
// 何も書かず ErrValidation。展開した中身はファイルに残さない。
func (s *Store) ImportFromFile(ctx context.Context, path string) (*ImportResult, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, importInvalid("cannot resolve %s: %v", path, err)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, importInvalid("cannot read %s: %v", abs, err)
	}
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, importInvalid("%s is not a valid gzip file: %v", abs, err)
		}
		data, err = io.ReadAll(zr)
		if err != nil {
			return nil, importInvalid("%s is a broken gzip file: %v", abs, err)
		}
	}
	version, err := s.Import(ctx, data)
	if err != nil {
		return nil, err
	}
	return &ImportResult{Path: abs, SchemaVersion: version}, nil
}

func importTx(ctx context.Context, tx *sql.Tx, p *parsedExport) error {
	var storeVersion int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&storeVersion); err != nil {
		return err
	}
	// 版 65〜89 の書き出しは、版 90 のストアへだけ読み込める。無い表と列は、無い状態として読む:
	// 版 89 までは supervisor_action.operation_id（NULL。反映の操作に結び付かない記録）が無い。
	// 版 88 までは表 operation_question（反映の操作に付く問い）が無い（問いを持たない）。
	// 版 87 までは表 completion_survey（完了の承認のアンケートの答え）が無い（答えを持たない）。
	// 版 86 までは表 instruction_record（計画・対話の AI への指示の変更の記録）が無い（記録を持たない）。
	// 版 86 は索引だけを足したので、版 85 の書き出しに、版 86 で補う列は無い。
	// 版 84 までは表 source_issue_close（取り込んだ Issue を閉じるための記録。移行の前に完了していた課題には作らない）が無い。
	// 版 83 までは chat_session.name（空の文字列。名前の無い会話）が無い。
	// 版 82 までは chat_message.kind（空。圧縮の行ではない発言）が無い。
	// 版 81 までは provisional_decision.review_class（approve_plan だけ record_only、ほかは review）・summary・reason・alternatives（NULL）が無い。
	// 版 80 までは hold.explanation（NULL。説明を持たない問い）が無い。
	// 版 79 までは chat_rate_limit（枠の値がまだ無い）と、chat_session.actual_effort_measured_at・context_measured_at（移行と同じ規則で、
	// 値のある項目に usage_measured_at を写す）が無い。
	// 版 78 までは run.observation_count（1。件数 1 の束の行）・observation_last_run_id・observation_last_started_at（NULL。まだ寄せていない）が無い。
	// 版 77 までは chat_prompt.position_body_chars・position_activity_count（NULL。位置を持たない確認）が無い。
	// 版 76 までは request_document.prototype_name（NULL。試作の置き場を結び付けていない）が無い。
	// 版 75 までは hold.question_title（NULL）が無い。
	// 版 74 までは chat_waiting_notified と chat_provisional_prompt が無い（知らせ済みの待ちと仮決めの問いが無い）。
	// 版 73 までは provisional_decision.correction_effect・correction_challenge_id が無い（NULL。直していない状態）。
	// 版 72 までは provisional_decision.by_recommendation（偽）が無い。
	// 版 71 までは表 provisional_decision（SV の仮決め）が無い（仮決めを持たない）。
	// 版 70 までは supervisor_action.plan_version（NULL）と recommendation（空文字）が無い。
	// 版 69 までは challenge.source_issue_scope が無い（NULL）。版 68 までは benchmark_trial の docker_architecture（空）と docker_mem_total（NULL）が無い。
	// 版 67 までは benchmark_ で始まる表が無い（ベンチマークの実行が無い）。版 66 までは contract_run.definition_content_sha256 が
	// 無い（NULL）。版 65 は表 request_document も無い（要求の文書を持たない）。
	legacy := storeVersion == supervisorActionOperationSchemaVersion && p.version >= requestDocumentSchemaVersion-1 && p.version < storeVersion
	if p.version != storeVersion && !legacy {
		return importInvalid("schema version %d differs from the store's %d", p.version, storeVersion)
	}
	legacyWithoutContentHash := legacy && p.version < contentHashSchemaVersion
	mayLack := func(table string) bool {
		switch table {
		case "chat_waiting_notified", "chat_provisional_prompt":
			return legacy && p.version < chatWaitingSchemaVersion
		case "request_document":
			return legacy && p.version < requestDocumentSchemaVersion
		case "benchmark_run", "benchmark_trial", "benchmark_trial_step":
			return legacy && p.version < benchmarkSchemaVersion
		case "provisional_decision":
			return legacy && p.version < provisionalDecisionSchemaVersion
		case "chat_rate_limit":
			return legacy && p.version < chatValueTimesSchemaVersion
		case "instruction_record":
			return legacy && p.version < instructionRecordSchemaVersion
		case "completion_survey":
			return legacy && p.version < completionSurveySchemaVersion
		case "source_issue_close":
			return legacy && p.version < sourceIssueCloseSchemaVersion
		case "operation_question":
			return legacy && p.version < operationQuestionSchemaVersion
		}
		return false
	}
	names, err := userTables(tx)
	if err != nil {
		return err
	}
	isTable := make(map[string]bool, len(names))
	for _, n := range names {
		isTable[n] = true
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+quoteIdent(n)).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return importInvalid("table %s already has rows; import needs a store with no rows", n)
		}
	}
	for n := range p.tables {
		if !isTable[n] {
			return importInvalid("tables has %q, which is not a table of the store", n)
		}
	}
	for _, n := range names {
		if _, ok := p.tables[n]; ok || mayLack(n) {
			continue
		}
		return importInvalid("tables lacks the table %q", n)
	}
	seqNames := make([]string, 0, len(p.sequences))
	seqValues := make(map[string]int64, len(p.sequences))
	for n, raw := range p.sequences {
		if !isTable[n] {
			return importInvalid("sequences has %q, which is not a table in tables", n)
		}
		num, isNumber := raw.(json.Number)
		if !isNumber {
			return importInvalid("sequences[%q] = %v is not an integer", n, raw)
		}
		v, err := strconv.ParseInt(num.String(), 10, 64)
		if err != nil || v < 0 {
			return importInvalid("sequences[%q] = %s is not a non-negative integer", n, num)
		}
		seqNames = append(seqNames, n)
		seqValues[n] = v
	}
	sort.Strings(seqNames)

	if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys = ON"); err != nil {
		return err
	}
	if legacyWithoutContentHash {
		for _, row := range p.tables["contract_run"] {
			// null の行（nil の map）へは代入できない。補わずに、insertRows の行の形の検査で誤りにする。
			if _, ok := row["definition_content_sha256"]; !ok && row != nil {
				row["definition_content_sha256"] = nil
			}
		}
	}
	if legacy && p.version < holdExplanationSchemaVersion {
		for _, row := range p.tables["hold"] {
			if _, ok := row["explanation"]; !ok && row != nil {
				row["explanation"] = nil
			}
		}
	}
	if legacy && p.version < chatValueTimesSchemaVersion {
		for _, row := range p.tables["chat_session"] {
			// null の行（nil の map）へは代入できない。補わずに、insertRows の行の形の検査で誤りにする。
			if row == nil {
				continue
			}
			// 移行（0080）と同じ規則: 値のある項目だけに実行モデルの取得時刻（usage_measured_at）を写す。
			// 列が無い・型が違う行は panic させず、行の形の検査に任せる。
			at, _ := row["usage_measured_at"].(string)
			if _, ok := row["actual_effort_measured_at"]; !ok {
				effort, _ := row["actual_effort"].(string)
				row["actual_effort_measured_at"] = ifNonEmpty(effort != "", at)
			}
			if _, ok := row["context_measured_at"]; !ok {
				row["context_measured_at"] = ifNonEmpty(exportPositiveNumber(row["context_window"]), at)
			}
		}
	}
	if legacy && p.version < observationBundleSchemaVersion {
		for _, row := range p.tables["run"] {
			// null の行（nil の map）へは代入できない。補わずに、insertRows の行の形の検査で誤りにする。
			if row == nil {
				continue
			}
			if _, ok := row["observation_count"]; !ok {
				row["observation_count"] = json.Number("1")
			}
			for _, col := range []string{"observation_last_run_id", "observation_last_started_at"} {
				if _, ok := row[col]; !ok {
					row[col] = nil
				}
			}
		}
	}
	if legacy && p.version < chatSessionNameSchemaVersion {
		for _, row := range p.tables["chat_session"] {
			// null の行（nil の map）へは代入できない。補わずに、insertRows の行の形の検査で誤りにする。
			if row == nil {
				continue
			}
			if _, ok := row["name"]; !ok {
				row["name"] = ""
			}
		}
	}
	if legacy && p.version < chatMessageKindSchemaVersion {
		for _, row := range p.tables["chat_message"] {
			// null の行（nil の map）へは代入できない。補わずに、insertRows の行の形の検査で誤りにする。
			if row == nil {
				continue
			}
			if _, ok := row["kind"]; !ok {
				row["kind"] = ""
			}
		}
	}
	if legacy && p.version < provisionalReviewClassSchemaVersion {
		for _, row := range p.tables["provisional_decision"] {
			// null の行（nil の map）へは代入できない。補わずに、insertRows の行の形の検査で誤りにする。
			if row == nil {
				continue
			}
			if _, ok := row["review_class"]; !ok {
				// 移行 0082 と同じ規則: 種類 approve_plan だけ記録だけ、ほかは見てほしいもの。
				if kind, _ := row["kind"].(string); kind == string(ProvisionalKindApprovePlan) {
					row["review_class"] = string(ReviewClassRecordOnly)
				} else {
					row["review_class"] = string(ReviewClassReview)
				}
			}
			for _, col := range []string{"summary", "reason", "alternatives"} {
				if _, ok := row[col]; !ok {
					row[col] = nil
				}
			}
		}
	}
	if legacy && p.version < chatPromptPositionSchemaVersion {
		for _, row := range p.tables["chat_prompt"] {
			// null の行（nil の map）へは代入できない。補わずに、insertRows の行の形の検査で誤りにする。
			if row == nil {
				continue
			}
			for _, col := range []string{"position_body_chars", "position_activity_count"} {
				if _, ok := row[col]; !ok {
					row[col] = nil
				}
			}
		}
	}
	if legacy && p.version < requestDocumentPrototypeSchemaVersion {
		for _, row := range p.tables["request_document"] {
			// null の行（nil の map）へは代入できない。補わずに、insertRows の行の形の検査で誤りにする。
			if _, ok := row["prototype_name"]; !ok && row != nil {
				row["prototype_name"] = nil
			}
		}
	}
	if legacy && p.version < holdQuestionTitleSchemaVersion {
		for _, row := range p.tables["hold"] {
			if _, ok := row["question_title"]; !ok && row != nil {
				row["question_title"] = nil
			}
		}
	}
	if legacy && p.version < provisionalByRecommendationSchemaVersion {
		for _, row := range p.tables["provisional_decision"] {
			// null の行（nil の map）へは代入できない。補わずに、insertRows の行の形の検査で誤りにする。
			if _, ok := row["by_recommendation"]; !ok && row != nil {
				row["by_recommendation"] = json.Number("0")
			}
		}
	}
	if legacy && p.version < provisionalCorrectionSchemaVersion {
		for _, row := range p.tables["provisional_decision"] {
			if row == nil {
				continue
			}
			for _, col := range []string{"correction_effect", "correction_challenge_id"} {
				if _, ok := row[col]; !ok {
					row[col] = nil
				}
			}
		}
	}
	if legacy && p.version < supervisorActionOperationSchemaVersion {
		for _, row := range p.tables["supervisor_action"] {
			if row == nil {
				continue
			}
			if _, ok := row["operation_id"]; !ok {
				row["operation_id"] = nil
			}
		}
	}
	if legacy && p.version < planApprovalActionSchemaVersion {
		for _, row := range p.tables["supervisor_action"] {
			if row == nil {
				continue
			}
			if _, ok := row["plan_version"]; !ok {
				row["plan_version"] = nil
			}
			if _, ok := row["recommendation"]; !ok {
				row["recommendation"] = ""
			}
		}
	}
	if legacy && p.version < sourceIssueScopeSchemaVersion {
		for _, row := range p.tables["challenge"] {
			if _, ok := row["source_issue_scope"]; !ok && row != nil {
				row["source_issue_scope"] = nil
			}
		}
	}
	if legacy && p.version < benchmarkHostSchemaVersion {
		for _, row := range p.tables["benchmark_trial"] {
			if row == nil {
				continue
			}
			if _, ok := row["docker_architecture"]; !ok {
				row["docker_architecture"] = ""
			}
			if _, ok := row["docker_mem_total"]; !ok {
				row["docker_mem_total"] = nil
			}
		}
	}
	for _, n := range names {
		if err := insertRows(ctx, tx, n, p.tables[n]); err != nil {
			return err
		}
	}
	// 採番の状態は書き出しの値にする。AUTOINCREMENT の挿入が作った行（と、空のストアに既にある
	// run|0 の行）を捨てて、sequences の行だけを置く。
	if _, err := tx.ExecContext(ctx, "DELETE FROM sqlite_sequence"); err != nil {
		return err
	}
	for _, n := range seqNames {
		// 最大の ID の検査は rowid が ID である表（INTEGER PRIMARY KEY を持つ表）に限る。TEXT・複合の
		// 主キーの表では rowid は ID ではない。
		isRowidAlias, err := hasIntegerPrimaryKey(tx, n)
		if err != nil {
			return err
		}
		var maxID sql.NullInt64
		if isRowidAlias {
			if err := tx.QueryRowContext(ctx, "SELECT MAX(rowid) FROM "+quoteIdent(n)).Scan(&maxID); err != nil {
				return err
			}
		}
		if maxID.Valid && seqValues[n] < maxID.Int64 {
			return importInvalid("sequences[%q] = %d is smaller than the largest ID %d in the table", n, seqValues[n], maxID.Int64)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO sqlite_sequence (name, seq) VALUES (?, ?)", n, seqValues[n]); err != nil {
			return err
		}
	}
	return checkForeignKeys(ctx, tx)
}

func insertRows(ctx context.Context, tx *sql.Tx, table string, rows []map[string]any) error {
	if len(rows) == 0 {
		return nil
	}
	cols, err := tableColumns(tx, table)
	if err != nil {
		return err
	}
	colNames := make([]string, len(cols))
	quoted := make([]string, len(cols))
	marks := make([]string, len(cols))
	for i, c := range cols {
		colNames[i] = c.name
		quoted[i] = quoteIdent(c.name)
		marks[i] = "?"
	}
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO "+quoteIdent(table)+" ("+strings.Join(quoted, ", ")+") VALUES ("+strings.Join(marks, ", ")+")")
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for i, row := range rows {
		if len(row) != len(cols) {
			return importInvalid("tables[%q][%d] has %d columns, the table has %d", table, i, len(row), len(cols))
		}
		args := make([]any, len(cols))
		for j, name := range colNames {
			raw, ok := row[name]
			if !ok {
				return importInvalid("tables[%q][%d] lacks the column %q", table, i, name)
			}
			v, err := sqlValue(raw)
			if err != nil {
				return importInvalid("tables[%q][%d].%s: %v", table, i, name, err)
			}
			args[j] = v
		}
		if _, err := stmt.ExecContext(ctx, args...); err != nil {
			// NOT NULL・CHECK・主キー・UNIQUE の違反は書き出しの内容の誤り。
			if store.IsInvalidData(err) {
				return importInvalid("tables[%q][%d]: %v", table, i, err)
			}
			return err
		}
	}
	return nil
}

// hasIntegerPrimaryKey は table の主キーが INTEGER と宣言された 1 列だけか（rowid の別名か）を返す。
func hasIntegerPrimaryKey(tx *sql.Tx, table string) (bool, error) {
	rows, err := tx.Query(`SELECT type FROM pragma_table_info(?) WHERE pk > 0`, table)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	var types []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return false, err
		}
		types = append(types, t)
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	return len(types) == 1 && strings.EqualFold(types[0], "INTEGER"), nil
}

func checkForeignKeys(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fkid int
		if err := rows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			return err
		}
		return importInvalid("foreign key violation: a row of %s refers to a missing row of %s", table, parent)
	}
	return rows.Err()
}

// ifNonEmpty は cond が真のときだけ s を返し、偽のときは空文字を返す。
func ifNonEmpty(cond bool, s string) string {
	if cond {
		return s
	}
	return ""
}

// exportPositiveNumber は書き出しの JSON の数値 v が 0 より大きいか。数値でなければ偽。
func exportPositiveNumber(v any) bool {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return err == nil && f > 0
	case float64:
		return n > 0
	case int64:
		return n > 0
	}
	return false
}

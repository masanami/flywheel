package core

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// このファイルは、下書きづくりが読む要求の文書（docs/features/request-document.md「下書きづくりの入力」）を持つ:
// 文面のファイルの節「## 要求の文書」の組み立てと、始める前にハッシュを記録して終わった後に照合する処理。
// 要求の文書は書き換えない記録なので、core は照合に外れた実行を失敗にするだけで、元に戻さない。

// requestDocumentBeforeFileName は、始める前の要求の文書のハッシュのファイルの名前（実行の記録の置き場の下）。
// 中身は 1 行で、要求の文書が無ければ none、あれば「種類 ハッシュ」。ストアの版を上げずに、始める前の値を実行ごとに持つ。
const requestDocumentBeforeFileName = "request-document-before.txt"

// requestDocumentNone は、要求の文書が無いことを表す、ハッシュのファイルの中身の値。
const requestDocumentNone = "none"

// requestDocumentStamp は要求の文書 doc の、ハッシュのファイルに書く 1 行（改行なし）。doc は nil でよい。
func requestDocumentStamp(doc *RequestDocument) string {
	if doc == nil {
		return requestDocumentNone
	}
	return string(doc.Kind) + " " + requestDocumentFingerprint(doc.Body)
}

// requestDocumentGuarded は、種類 kind の要求の文書が、下書きづくりの前後で変わっていないことを確かめる対象か。
// 種類 issue は取り込みが正しく変えることがあるので確かめない。
func requestDocumentGuarded(kind RequestDocumentKind) bool {
	return kind == RequestDocumentKindChallenge || kind == RequestDocumentKindRequirement
}

// parseRequestDocumentStamp はハッシュの 1 行を、種類とハッシュに分ける。要求の文書が無いときは kind が空。形が違えば ok が偽。
func parseRequestDocumentStamp(stamp string) (kind RequestDocumentKind, sha string, ok bool) {
	stamp = strings.TrimSpace(stamp)
	if stamp == requestDocumentNone {
		return "", "", true
	}
	k, sha, found := strings.Cut(stamp, " ")
	switch RequestDocumentKind(k) {
	case RequestDocumentKindChallenge, RequestDocumentKindRequirement, RequestDocumentKindIssue:
	default:
		return "", "", false
	}
	if !found || len(sha) != 64 {
		return "", "", false
	}
	return RequestDocumentKind(k), sha, true
}

// specBriefRequestSection は文面のファイルの節「## 要求の文書」の中身（1 行目に種類と出どころ、空行の後に本文の全文）。
func specBriefRequestSection(doc *RequestDocument) string {
	var origin string
	switch doc.Kind {
	case RequestDocumentKindChallenge:
		origin = "課題自身の要求の文書"
	case RequestDocumentKindRequirement:
		origin = "課題が指す要求の記録の要求の文書"
		if doc.RequirementID != nil {
			origin = fmt.Sprintf("要求の記録 %s の要求の文書", *doc.RequirementID)
		}
	default:
		origin = "取り込んだ Issue の本文"
		if doc.RequirementID != nil {
			origin = fmt.Sprintf("要求の記録 %s の元の Issue の本文", *doc.RequirementID)
		}
		if doc.ExternalKey != nil {
			origin += " " + oneLine(*doc.ExternalKey)
		}
		if doc.URL != nil {
			origin += " " + oneLine(*doc.URL)
		}
	}
	return fmt.Sprintf("種類: %s（%s）\n\n%s", doc.Kind, origin, doc.Body)
}

// specBriefOmitsDescription は、文面のファイルに節「## 説明」を書かないか。課題自身の取り込み元の Issue の本文を要求の文書にするとき
// （解決の 4。要求の記録を経ない種類 issue）は、課題の説明が要求の文書の本文と同じなので書かない。
func specBriefOmitsDescription(doc *RequestDocument) bool {
	return doc != nil && doc.Kind == RequestDocumentKindIssue && doc.RequirementID == nil
}

// writeRequestDocumentBefore は、始める前の要求の文書（文面のファイルに入れたもの）のハッシュを、実行の記録の置き場へ書く。
func writeRequestDocumentBefore(runDir string, doc *RequestDocument) error {
	if err := os.WriteFile(filepath.Join(runDir, requestDocumentBeforeFileName), []byte(requestDocumentStamp(doc)+"\n"), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", requestDocumentBeforeFileName, err)
	}
	return nil
}

// requestDocumentChange は、下書きづくりの前後で要求の文書が変わった（か、確かめられなかった）ことの内容。
type requestDocumentChange struct {
	// Detail は保留の問いの文に書く内容。
	Detail string
	// Before・After は作業ログ request_document_changed の before・after。After は、確かめられなかったときは error を持つ。
	Before, After map[string]any
}

// stampFields はハッシュの 1 行を、作業ログの値（kind・sha256）に直す。
func stampFields(kind RequestDocumentKind, sha string) map[string]any {
	if kind == "" {
		return map[string]any{"kind": requestDocumentNone}
	}
	return map[string]any{"kind": string(kind), "sha256": sha}
}

// changedRequestDocument は、終わった下書きづくりの実行 end について、課題の要求の文書（種類 challenge・requirement）のハッシュが
// 始める前と同じかを確かめる。同じなら nil。違うか、読めない・確かめられないときは、その内容を返す。何も書かない。
// 始める前も後も種類 issue か無いときは確かめない。
func (s *Store) changedRequestDocument(ctx context.Context, end *specDraftEnd) *requestDocumentChange {
	unverified := func(before map[string]any, format string, args ...any) *requestDocumentChange {
		reason := fmt.Sprintf(format, args...)
		return &requestDocumentChange{
			Detail: "要求の文書が変わっていないかを確かめられませんでした: " + reason + "\nflywheel は要求の文書を戻しません。確かめてください。",
			Before: before, After: map[string]any{"error": reason},
		}
	}
	data, err := os.ReadFile(filepath.Join(runDirPath(s.workspace, formatRunID(end.run.StartRunID)), requestDocumentBeforeFileName))
	if err != nil {
		return unverified(nil, "read %s: %v", requestDocumentBeforeFileName, err)
	}
	beforeKind, beforeSHA, ok := parseRequestDocumentStamp(string(data))
	if !ok {
		return unverified(nil, "%s is malformed", requestDocumentBeforeFileName)
	}
	before := stampFields(beforeKind, beforeSHA)
	var doc *RequestDocument
	if err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		doc, err = loadRequestDocument(ctx, tx, end.run.ChallengeID)
		return err
	}); err != nil {
		return unverified(before, "read the request document: %v", err)
	}
	afterKind, afterSHA := RequestDocumentKind(""), ""
	if doc != nil {
		// 保存したハッシュの欄ではなく本文から計算する（本文だけが変わっても見つけるため）。
		afterKind, afterSHA = doc.Kind, requestDocumentFingerprint(doc.Body)
	}
	if !requestDocumentGuarded(beforeKind) && !requestDocumentGuarded(afterKind) {
		return nil
	}
	if beforeKind == afterKind && beforeSHA == afterSHA {
		return nil
	}
	return &requestDocumentChange{
		Detail: "要求の文書が変わりました: 下書きづくりの前後で、課題の要求の文書のハッシュ（または種類）が違います。" +
			"要求の文書は書き換えない記録です。flywheel は元に戻しません。確かめてください。\n" +
			fmt.Sprintf("- 始める前: %s\n- 終わった後: %s", describeStamp(beforeKind, beforeSHA), describeStamp(afterKind, afterSHA)),
		Before: before, After: stampFields(afterKind, afterSHA),
	}
}

func describeStamp(kind RequestDocumentKind, sha string) string {
	if kind == "" {
		return "要求の文書なし"
	}
	return fmt.Sprintf("%s %s", kind, sha)
}

package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// このファイルは、要求の文書（docs/features/request-document.md）の記録・作る口の検査・解決の順を持つ。
// 要求の文書は課題か要求の記録が指す、オーナーの文章の文書。作った後に書き換えず、消さない。

// RequestDocumentMaxRunes は要求の文書の本文の長さの上限（Unicode のコードポイントの数）。
// GitHub の Issue の本文の上限（65,536 文字）から、達成条件・元の Issue へのリンク・照合の印の分を残した値。
const RequestDocumentMaxRunes = 60000

// requestDocumentSchemaVersion は表 request_document を足したストアのスキーマ版（0066）。
const requestDocumentSchemaVersion = 66

// contentHashSchemaVersion は列 contract_run.definition_content_sha256 を足したストアのスキーマ版（0067）。
const contentHashSchemaVersion = 67

// sourceIssueScopeSchemaVersion は列 challenge.source_issue_scope を足したストアのスキーマ版（0070）。
const sourceIssueScopeSchemaVersion = 70

// planApprovalActionSchemaVersion は列 supervisor_action.plan_version・recommendation を足したストアのスキーマ版（0071）。
const planApprovalActionSchemaVersion = 71

// provisionalDecisionSchemaVersion は表 provisional_decision（SV の仮決め）を足したストアのスキーマ版（0072）。
const provisionalDecisionSchemaVersion = 72

// provisionalByRecommendationSchemaVersion は列 provisional_decision.by_recommendation（推奨による仮決めの印）を足したストアのスキーマ版（0073）。
const provisionalByRecommendationSchemaVersion = 73

// provisionalCorrectionSchemaVersion は列 provisional_decision.correction_effect・correction_challenge_id を足したストアのスキーマ版（0074）。
const provisionalCorrectionSchemaVersion = 74

// chatWaitingSchemaVersion は待ちの知らせと仮決めの問いの印を足した版。
const chatWaitingSchemaVersion = 75

// holdQuestionTitleSchemaVersion は hold.question_title を追加した版。
const holdQuestionTitleSchemaVersion = 76

// requestDocumentPrototypeSchemaVersion は列 request_document.prototype_name を足したストアのスキーマ版（0077）。
const requestDocumentPrototypeSchemaVersion = 77

// chatPromptPositionSchemaVersion は chat_prompt.position_body_chars・position_activity_count（問いが返事のどこで出たか）を追加した版（0078）。
const chatPromptPositionSchemaVersion = 78

// observationBundleSchemaVersion は run.observation_count・observation_last_run_id・observation_last_started_at（変化の無い確認を
// 1 行へまとめて表す列）を追加した版（0079）。
const observationBundleSchemaVersion = 79

// chatValueTimesSchemaVersion は chat_session.actual_effort_measured_at・context_measured_at と表 chat_rate_limit
// （対話の値の項目ごとの取得時刻と枠の値）を足したストアのスキーマ版（0080）。
const chatValueTimesSchemaVersion = 80

// holdExplanationSchemaVersion は hold.explanation（問いの説明。空を許す JSON）を追加した版（0081）。
const holdExplanationSchemaVersion = 81

// provisionalReviewClassSchemaVersion は provisional_decision.review_class・summary・reason・alternatives（区分と行ごとの表示の値）を足したストアのスキーマ版（0082）。
const provisionalReviewClassSchemaVersion = 82

// chatMessageKindSchemaVersion は chat_message.kind（圧縮の行の種類）を足したストアのスキーマ版（0083）。
const chatMessageKindSchemaVersion = 83

// chatSessionNameSchemaVersion は chat_session.name（オーナーが付けた会話の名前。空の文字列が名前の無い会話）を足したストアのスキーマ版（0084）。
const chatSessionNameSchemaVersion = 84

// sourceIssueCloseSchemaVersion は表 source_issue_close（取り込んだ Issue を閉じるための記録）を足したストアのスキーマ版（0085）。
const sourceIssueCloseSchemaVersion = 85

// instructionRecordSchemaVersion は表 instruction_record（計画・対話の AI への指示の変更の記録）を足したストアのスキーマ版（0087）。
const instructionRecordSchemaVersion = 87

// completionSurveySchemaVersion は表 completion_survey（完了の承認のアンケートの答え）を足したストアのスキーマ版（0088）。
const completionSurveySchemaVersion = 88

// operationQuestionSchemaVersion は表 operation_question（反映の操作に付く問い）を足したストアのスキーマ版（0089）。
const operationQuestionSchemaVersion = 89

// supervisorActionOperationSchemaVersion は対処の記録（supervisor_action）に反映の操作の ID の列 operation_id を足したストアのスキーマ版（0090）。
// importTx が前の版の書き出しを受ける「最新の版」の定数。
const supervisorActionOperationSchemaVersion = 90

// RequestDocumentKind は課題の要求の文書の種類（どこから読んだ文書か）。
type RequestDocumentKind string

// RequestDocumentKind の 3 値。
const (
	// RequestDocumentKindChallenge は課題自身の要求の文書。
	RequestDocumentKindChallenge RequestDocumentKind = "challenge"
	// RequestDocumentKindRequirement は課題が指す要求の記録の要求の文書。
	RequestDocumentKindRequirement RequestDocumentKind = "requirement"
	// RequestDocumentKindIssue は取り込んだ Issue の本文（写しを持たず、課題の説明を読む）。
	RequestDocumentKindIssue RequestDocumentKind = "issue"
)

// RequestDocument は課題が読む要求の文書。
type RequestDocument struct {
	// Body は本文（Markdown）。
	Body string
	// CreatedAt は作った日時。種類 issue では nil（写しを持たないため）。
	CreatedAt *time.Time
	// ExternalKey・URL は Issue の外部キーと URL（種類 issue のときだけ）。
	ExternalKey *string
	URL         *string
	Kind        RequestDocumentKind
	// RequirementID は要求の記録の ID（種類 requirement と、要求の記録を経た種類 issue のときだけ）。
	RequirementID *string
	// SHA256 は本文の UTF-8 のバイト列の SHA-256 の 16 進（64 桁）。
	SHA256 string
	// Prototype は文書を作ったときに試作の置き場があったものの、いまの試作の様子。記録が無い・種類 issue なら nil。
	// 課題の詳細（GetChallenge）だけが埋める。ファイルの有無は読むたびに確かめ、ストアには書かない。
	Prototype *RequestDocumentPrototype

	// prototypeName は文書を作ったときに記録した試作の名前（無ければ空）。Prototype の元。
	prototypeName string
}

// RequestDocumentPrototype は要求の文書の試作（.flywheel/request-inbox/prototypes/<名前>/）。
type RequestDocumentPrototype struct {
	// Name は試作の名前（記録した値）。
	Name string
	// Files はいま開ける、置き場の直下のファイルの名前。index.html があればそれ 1 件、無ければ名前順。空ならもう無い（nil にしない）。
	Files []string
}

// requestDocumentFingerprint は本文の UTF-8 のバイト列の SHA-256 の 16 進（64 桁）。
func requestDocumentFingerprint(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

// requestDocumentBody は --request-file で渡された要求の文書の、検査を済ませた本文とハッシュ。
type requestDocumentBody struct {
	body        string
	fingerprint string
	// prototypeName は文書が .flywheel/request-inbox/<名前>.md で、試作の置き場がその時点であったときの名前（無ければ空）。
	prototypeName string
}

// requestFileMaxBytes は読む量の上限。コードポイント 1 つは UTF-8 で最大 4 バイトなので、これを超えれば文字数の上限も超える。
const requestFileMaxBytes = RequestDocumentMaxRunes * utf8.UTFMax

// readRequestFile は --request-file のファイルを 1 回読み、検査して本文を返す。パスはワークスペースからの相対か絶対。
// 検査に外れれば ErrValidation（読めない・通常のファイルでない・空か空白だけ・UTF-8 として不正・NUL を含む・
// RequestDocumentMaxRunes 文字を超える）。ファイルは持ち続けず、消さず、書き換えない。
func readRequestFile(workspace, path string) (*requestDocumentBody, error) {
	invalid := func(format string, args ...any) error {
		return fmt.Errorf("%w: request file: %s", ErrValidation, fmt.Sprintf(format, args...))
	}
	if strings.TrimSpace(path) == "" {
		return nil, invalid("path is empty")
	}
	abs := path
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(workspace, abs)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, invalid("cannot read %s: %v", path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, invalid("%s is not a regular file", path)
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, invalid("cannot read %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, requestFileMaxBytes+1))
	if err != nil {
		return nil, invalid("cannot read %s: %v", path, err)
	}
	if len(data) > requestFileMaxBytes {
		return nil, invalid("%s is longer than %d characters", path, RequestDocumentMaxRunes)
	}
	if !utf8.Valid(data) {
		return nil, invalid("%s is not valid UTF-8", path)
	}
	body := string(data)
	if strings.ContainsRune(body, 0) {
		return nil, invalid("%s contains NUL", path)
	}
	if strings.TrimSpace(body) == "" {
		return nil, invalid("%s is empty or whitespace only", path)
	}
	if utf8.RuneCountInString(body) > RequestDocumentMaxRunes {
		return nil, invalid("%s is longer than %d characters", path, RequestDocumentMaxRunes)
	}
	return &requestDocumentBody{body: body, fingerprint: requestDocumentFingerprint(body), prototypeName: requestFilePrototypeName(workspace, abs)}, nil
}

// requestFilePrototypeName は、要求の文書のファイル abs を解決した結果がワークスペースの .flywheel/request-inbox/<名前>.md（直下）で、
// .flywheel/request-inbox/prototypes/<名前>/ がディレクトリとしてあるときに、その名前を返す。それ以外は空（誤りは返さない）。
// 親の比較は os.SameFile で行う（/var と /private/var・大文字小文字の違いを同じ場所として扱う）。request-inbox 自身がリンクなら一致させない。
// 名前は試作を開く口（OpenPrototype）が受け付けるものだけ（不正な UTF-8 はストアに入れない。Export が壊れる）。
func requestFilePrototypeName(workspace, abs string) string {
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return ""
	}
	inbox, err := os.Lstat(filepath.Join(workspace, ".flywheel", "request-inbox"))
	if err != nil || !inbox.IsDir() {
		return ""
	}
	parent, err := os.Stat(filepath.Dir(resolved))
	if err != nil || !os.SameFile(inbox, parent) {
		return ""
	}
	name, ok := strings.CutSuffix(filepath.Base(resolved), ".md")
	if !ok || !validPrototypeName(name) || !prototypeDirExists(workspace, name) {
		return ""
	}
	return name
}

// validPrototypeName は試作の名前としてストアに記録してよいか（試作を開く口の要素の検査に通り、UTF-8 として正しい）。
func validPrototypeName(name string) bool {
	return validPrototypeElem(name) && utf8.ValidString(name)
}

// insertRequestDocument は要求の文書を 1 件書く。指す先は課題か要求の記録のどちらか 1 つ（もう一方は 0）。
func insertRequestDocument(ctx context.Context, tx *sql.Tx, at time.Time, challengeID, requirementID int64, doc *requestDocumentBody) error {
	var cid, rid any
	if challengeID != 0 {
		cid = challengeID
	}
	if requirementID != 0 {
		rid = requirementID
	}
	var proto any
	if doc.prototypeName != "" {
		proto = doc.prototypeName
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO request_document (challenge_id, requirement_id, body, fingerprint, created_at, prototype_name) VALUES (?, ?, ?, ?, ?, ?)`,
		cid, rid, doc.body, doc.fingerprint, formatTimestamp(at), proto)
	return err
}

// requirementHasRequestDocument は要求の記録 rid が要求の文書を持つか。
func requirementHasRequestDocument(ctx context.Context, tx *sql.Tx, rid int64) (bool, error) {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM request_document WHERE requirement_id = ?`, rid).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// loadRequestDocument は課題 cid が読む要求の文書を、次の順に最初に当たったものとして読む。どれにも当たらなければ nil。
//  1. 課題自身の要求の文書（challenge）。
//  2. 課題が指す要求の記録の要求の文書（requirement）。
//  3. 課題が指す要求の記録が元の Issue を出どころにするとき、その記録の元の課題の説明（issue）。
//  4. 課題が取り込み元の対応を持ち、その Issue が flywheel が作った課題の Issue でなければ、課題の説明（issue）。
//
// 3・4 は写しを持たず、取り込みが上流に合わせて変える課題の説明をそのまま読む。
func loadRequestDocument(ctx context.Context, tx *sql.Tx, cid int64) (*RequestDocument, error) {
	var body, fingerprint, createdAt string
	var protoName sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT body, fingerprint, created_at, prototype_name FROM request_document WHERE challenge_id = ?`, cid).Scan(&body, &fingerprint, &createdAt, &protoName)
	switch {
	case err == nil:
		return newStoredRequestDocument(RequestDocumentKindChallenge, body, fingerprint, createdAt, nil, protoName)
	case !errors.Is(err, sql.ErrNoRows):
		return nil, err
	}

	var requirementID sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT requirement_id FROM challenge WHERE id = ?`, cid).Scan(&requirementID); err != nil {
		return nil, err
	}
	if requirementID.Valid {
		rid := formatRequirementID(requirementID.Int64)
		err := tx.QueryRowContext(ctx, `SELECT body, fingerprint, created_at, prototype_name FROM request_document WHERE requirement_id = ?`, requirementID.Int64).Scan(&body, &fingerprint, &createdAt, &protoName)
		switch {
		case err == nil:
			return newStoredRequestDocument(RequestDocumentKindRequirement, body, fingerprint, createdAt, &rid, protoName)
		case !errors.Is(err, sql.ErrNoRows):
			return nil, err
		}
		var (
			origin            string
			externalKey, url  sql.NullString
			originChallenge   sql.NullInt64
			originDescription sql.NullString
		)
		err = tx.QueryRowContext(ctx, `SELECT r.origin, r.external_key, r.url, r.origin_challenge_id, c.description
			FROM requirement r LEFT JOIN challenge c ON c.id = r.origin_challenge_id WHERE r.id = ?`, requirementID.Int64).
			Scan(&origin, &externalKey, &url, &originChallenge, &originDescription)
		if err != nil {
			return nil, err
		}
		if RequirementOrigin(origin) == RequirementOriginIssue && originChallenge.Valid && originDescription.Valid {
			return &RequestDocument{
				Body: originDescription.String, Kind: RequestDocumentKindIssue, SHA256: requestDocumentFingerprint(originDescription.String),
				ExternalKey: nullStr(externalKey), URL: nullStr(url), RequirementID: &rid,
			}, nil
		}
	}

	var description, externalKey, url string
	err = tx.QueryRowContext(ctx, `SELECT c.description, sb.external_key, sb.url FROM source_binding sb JOIN challenge c ON c.id = sb.challenge_id
		WHERE sb.challenge_id = ? AND NOT EXISTS (SELECT 1 FROM challenge_issue ci WHERE ci.external_key = sb.external_key AND ci.create_state = 'done')`, cid).
		Scan(&description, &externalKey, &url)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &RequestDocument{
		Body: description, Kind: RequestDocumentKindIssue, SHA256: requestDocumentFingerprint(description),
		ExternalKey: &externalKey, URL: &url,
	}, nil
}

func newStoredRequestDocument(kind RequestDocumentKind, body, fingerprint, createdAt string, requirementID *string, prototypeName sql.NullString) (*RequestDocument, error) {
	t, err := parseTimestamp(createdAt)
	if err != nil {
		return nil, err
	}
	return &RequestDocument{Body: body, CreatedAt: &t, Kind: kind, RequirementID: requirementID, SHA256: fingerprint, prototypeName: prototypeName.String}, nil
}

// fillPrototype は記録した試作の名前があれば、いまの試作の様子（開けるファイル）を d.Prototype に入れる。
// ファイルの有無はここで読むたびに確かめる。確かめられないときは「無い」（空の一覧）として扱い、誤りにしない。
func (d *RequestDocument) fillPrototype(workspace string) {
	if d == nil || d.prototypeName == "" {
		return
	}
	d.Prototype = &RequestDocumentPrototype{Name: d.prototypeName, Files: prototypeFiles(workspace, d.prototypeName)}
}

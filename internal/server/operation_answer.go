package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// maxOperationAnswerBody は操作の問いへの回答の本文（option・question_id・text）の上限。
const maxOperationAnswerBody = 256 << 10

func decodeOperationAnswerBody(r *http.Request) (view.OperationAnswerUIRequest, bool) {
	var req view.OperationAnswerUIRequest
	data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxOperationAnswerBody))
	if err != nil {
		return req, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return req, false
	}
	return req, true
}

// operationAnswerHandler は POST …/operations/{id}/answer（画面からの、上げる途中の問いへの回答）。経路 ui・本人確認 none で記録する。
// 判定（知らない選択肢・答え済み・必須の文が空・問いの番号の食い違い・経路）と記録は core の RecordOperationAnswer が行い、ここに規則を書かない。
// 記録の後、上げる依頼への送りは `op exec --challenge` を切り離して起動して行う（ワークスペースの借りを返した後。起動に失敗しても回答は残る）。
func operationAnswerHandler(fleet *Fleet, startRelease ReleaseStarter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		req, ok := decodeOperationAnswerBody(r)
		if !ok {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, `本文は {"option": <文字列>, "question_id": <整数>, "text": <文字列。省略可>} だけを受け付ける`)
			return
		}
		if req.QuestionID == 0 {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, "question_id（画面が読んだ問いの番号）が要る")
			return
		}
		ctx := r.Context()
		id := r.PathValue("id")
		var (
			res  *core.OperationAnswerResult
			path string
		)
		err := readForCards(ctx, fleet, r.PathValue("name"), func(st *core.Store) error {
			att, err := core.Verify(core.ChannelUI, noneVerifier{}, "", id)
			if err != nil {
				return err
			}
			conn, _ := core.LoadConnectorsDeclaration(st.Workspace())
			res, err = st.RecordOperationAnswer(ctx, core.OperationAnswerRequest{OperationID: id, Option: req.Option, Text: req.Text, QuestionID: req.QuestionID}, att, conn)
			path = st.Workspace()
			return err
		})
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		rel := view.ReleaseOnlyStart{ChallengeID: res.Question.ChallengeID}
		if startRelease == nil {
			rel.Error = "release の実行を起動できない: 起動の手段が無い"
		} else if err := startRelease(path, res.Question.ChallengeID); err != nil {
			rel.Error = err.Error()
		} else {
			rel.Started = true
		}
		writeJSON(w, http.StatusOK, view.OperationAnswerUIResponse{
			Question: view.FromOperationQuestions([]core.OperationQuestion{res.Question})[0],
			Release:  rel,
		})
	}
}

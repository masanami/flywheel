package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// 200 件 × 4 項目 × 500 文字を Unicode エスケープで送っても収まる。
const chatWaitingBodyLimit = 5 << 20

// 構造体への通常のデコードでは大文字小文字が区別されず、欠落と null も同じ値になる。
// 指定されたキーだけを一度ずつ読み、未指定の欄を fields に残す。
func readWaitingObject(dec *json.Decoder, fields map[string]any) bool {
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok || fields[key] == nil || dec.Decode(fields[key]) != nil {
			return false
		}
		delete(fields, key)
	}
	tok, err := dec.Token()
	return err == nil && tok == json.Delim('}')
}

func decodeChatWaiting(w http.ResponseWriter, r *http.Request, req *view.ChatWaitingRequest) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, chatWaitingBodyLimit))
	if err != nil || !utf8.Valid(data) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var raw json.RawMessage
	// 省略なら偽のまま。明示的な null は nil になるので区別できる。
	returned := new(bool)
	fields := map[string]any{"waiting": &raw, "returned": &returned}
	if !readWaitingObject(dec, fields) || raw == nil || returned == nil {
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return false
	}
	req.Returned = *returned
	if bytes.Equal(raw, []byte("null")) {
		return req.Returned
	}
	dec = json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return false
	}
	req.Waiting = []view.ChatWaitingItem{}
	for dec.More() {
		if len(req.Waiting) >= core.MaxChatWaitingItems {
			return false
		}
		var item view.ChatWaitingItem
		fields := map[string]any{
			"key": &item.Key, "kind_label": &item.KindLabel,
			"challenge_id": &item.ChallengeID, "challenge_title": &item.ChallengeTitle,
		}
		if !readWaitingObject(dec, fields) || len(fields) != 0 {
			return false
		}
		req.Waiting = append(req.Waiting, item)
	}
	tok, err := dec.Token()
	return err == nil && tok == json.Delim(']')
}

func chatWaitingHandler(c *chatRunner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		name := r.PathValue("name")
		if !c.knownAgent(w, r, name) {
			return
		}
		var req view.ChatWaitingRequest
		if !decodeChatWaiting(w, r, &req) {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, "待ちを知らせる本文が正しい形ではない")
			return
		}
		var waiting []core.ChatWaitingItem
		if req.Waiting != nil {
			waiting = make([]core.ChatWaitingItem, len(req.Waiting))
			for i, item := range req.Waiting {
				waiting[i] = core.ChatWaitingItem(item)
			}
		}
		a := c.agent(name)
		a.op.Lock()
		defer a.op.Unlock()
		if c.isClosing() {
			writeError(w, http.StatusServiceUnavailable, CodeEngineUnavailable, "サーバを停止している")
			return
		}
		st, release, le := c.fleet.Acquire(r.Context(), name)
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		defer release()
		decl, err := core.LoadAgentDeclaration(st.Workspace())
		if err != nil {
			writeCoreError(w, err)
			return
		}
		msg, err := st.RecordChatWaiting(r.Context(), waiting, req.Returned, decl.Engine(), name)
		if errors.Is(err, core.ErrChatReplying) {
			writeError(w, http.StatusConflict, CodeConflict, err.Error())
			return
		}
		if err != nil {
			writeCoreError(w, err)
			return
		}
		if msg == nil {
			writeJSON(w, http.StatusOK, nil)
			return
		}
		writeJSON(w, http.StatusOK, view.FromChatMessage(*msg))
	}
}

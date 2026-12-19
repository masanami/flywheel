package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// maxScreenBody は画面のボタンの書き込みの口（取り込み）の要求本文の上限。
const maxScreenBody = 64 << 10

// decodeScreenBody は要求本文を v へ厳密に読む（未知の欄・本文の後ろの続きは断る）。読めなければ 400 validation_failed を書いて false を返す。
func decodeScreenBody(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeScreenBodyLimit(w, r, v, maxScreenBody)
}

// decodeScreenBodyLimit は decodeScreenBody を、本文の上限 limit で行う（完了の承認の口と同じ上限にする口が使う）。
func decodeScreenBodyLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err = dec.Decode(v); err == nil {
			if _, terr := dec.Token(); !errors.Is(terr, io.EOF) {
				err = errors.New("trailing data")
			}
		}
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "本文が正しい形ではない")
		return false
	}
	return true
}

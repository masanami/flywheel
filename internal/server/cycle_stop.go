package server

import (
	"bufio"
	"errors"
	"io"
	"net/http"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// cycleStopHandler は POST …/cycle/stop（サイクルを止める指示）。成功の本文は view.CycleStopResponse。
// ターミナルの `cycle stop` と同じ core の口を呼ぶ（走っていなければ何も変えない）。本文の任意の side（plan・exec・retro）でその側だけを止め、
// 本文が無ければ走っているすべての側を止める。本人確認は要らず、登録簿・誰が出したかの記録は足さない。
func cycleStopHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		side, ok := decodeCycleStopSide(w, r)
		if !ok {
			return
		}
		st, release, le := fleet.Acquire(r.Context(), r.PathValue("name"))
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		defer release()
		res, err := st.RequestCycleStop(r.Context(), side)
		if err != nil {
			writeCoreError(w, err)
			return
		}
		s := view.FromCycleStopResult(res)
		// 走っていたか: 指示を出したなら走っていた。出さなかったのは、走っていなかったか、すでに指示が出ていたとき。
		writeJSON(w, http.StatusOK, view.CycleStopResponse{CycleID: s.CycleID, Requested: s.Requested, Running: s.CycleID != nil})
	}
}

// decodeCycleStopSide は要求本文から止める側を読む。本文が空か side が無ければすべての側（core.CycleSideNone）。
// 本文の形が違う・side が plan・exec・retro 以外なら、400 validation_failed を書いて false を返す（すべての側を止めることに化けさせない）。
func decodeCycleStopSide(w http.ResponseWriter, r *http.Request) (core.CycleSide, bool) {
	body := bufio.NewReader(r.Body)
	if _, err := body.Peek(1); errors.Is(err, io.EOF) {
		return core.CycleSideNone, true
	}
	r.Body = io.NopCloser(body)
	var req view.CycleStopRequest
	if !decodeScreenBody(w, r, &req) {
		return core.CycleSideNone, false
	}
	if req.Side == nil {
		return core.CycleSideNone, true
	}
	side := core.CycleSide(*req.Side)
	if side != core.CycleSidePlan && side != core.CycleSideExec && side != core.CycleSideRetro {
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "side は plan か exec か retro")
		return core.CycleSideNone, false
	}
	return side, true
}

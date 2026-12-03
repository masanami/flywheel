package cli

import (
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

func TestExitCodeFor_KnownCodes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		code ErrorCode
		want int
	}{
		{"usage_error", 2},
		{"store_not_found", 2},
		{"store_too_new", 2},
		{"store_too_old", 2},
		{"store_busy", 2},
		{"store_error", 2},
		{"internal_error", 2},
		{"not_found", 1},
		{"validation_failed", 1},
		{"invalid_transition", 1},
		{"terminal_state", 1},
		{"conflict", 1},
		{"tty_required", 1},
		{"confirmation_mismatch", 1},
		{"verification_rejected", 1},
		{"config_not_found", 2},
		{"config_invalid", 2},
		{"upstream_unavailable", 2},
		// M3 S1 の 4 つ（AC-158〜161。#86）。
		{"invoker_unavailable", 2},
		{"locked", 1},
		{"run_in_progress", 1},
		{"budget_exceeded", 1},
		{"slot_unavailable", 1},
		{"listen_failed", 2},
		{"forbidden_origin", 1},
		// M4.5 S2（M45P11）。
		{"dependency_cycle", 1},
	}
	if len(cases) != len(errorCodeTable) {
		t.Fatalf("checked %d error codes, implementation has %d", len(cases), len(errorCodeTable))
	}
	expected := map[ErrorCode]int{}
	for _, c := range cases {
		if _, exists := expected[c.code]; exists {
			t.Fatalf("duplicate expected code %q", c.code)
		}
		expected[c.code] = c.want

		if got := ExitCodeFor(c.code); got != c.want {
			t.Errorf("ExitCodeFor(%q) = %d, want %d", c.code, got, c.want)
		}
	}
	for _, row := range errorCodeTable {
		want, ok := expected[row.Code]
		if !ok || row.ExitCode != want {
			t.Errorf("registered error code %+v, want exit %d (present=%v)", row, want, ok)
		}
		delete(expected, row.Code)
	}
	if len(expected) != 0 {
		t.Errorf("missing error codes: %v", expected)
	}
}

func TestExitCodeFor_UnknownCodeFallsBackToInternalError(t *testing.T) {
	t.Parallel()
	if got := ExitCodeFor(ErrorCode("not_a_real_code")); got != 2 {
		t.Errorf("ExitCodeFor(unknown) = %d, want 2 (internal_error 相当)", got)
	}
}

// TestMapCoreErr_VerificationErrors は #11 で足した 3 つの sentinel error
// （core.ErrTTYRequired・ErrConfirmationMismatch・ErrVerificationRejected）が
// mapCoreErr で正しい ErrorCode（終了コード 1）へ写像されることを検証する
// （AC-37・AC-44・AC-50）。
func TestMapCoreErr_VerificationErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		want ErrorCode
	}{
		{"tty required", core.ErrTTYRequired, CodeTTYRequired},
		{"confirmation mismatch", core.ErrConfirmationMismatch, CodeConfirmationMismatch},
		{"verification rejected", core.ErrVerificationRejected, CodeVerificationRejected},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := mapCoreErr(c.err)
			if got.Code != c.want {
				t.Fatalf("mapCoreErr(%v).Code = %q, want %q", c.err, got.Code, c.want)
			}
			if ExitCodeFor(got.Code) != 1 {
				t.Fatalf("ExitCodeFor(%q) = %d, want 1", got.Code, ExitCodeFor(got.Code))
			}
		})
	}
}

// TestMapCoreErr_ConfigErrors は #54 で足した core.ErrConfigNotFound・
// core.ErrConfigInvalid が正しい ErrorCode（終了コード 2）へ写像されることを
// 検証する（AC-1・AC-2）。
func TestMapCoreErr_ConfigErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		want ErrorCode
	}{
		{"config not found", core.ErrConfigNotFound, CodeConfigNotFound},
		{"config invalid", core.ErrConfigInvalid, CodeConfigInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := mapCoreErr(c.err)
			if got.Code != c.want {
				t.Fatalf("mapCoreErr(%v).Code = %q, want %q", c.err, got.Code, c.want)
			}
			if ExitCodeFor(got.Code) != 2 {
				t.Fatalf("ExitCodeFor(%q) = %d, want 2", got.Code, ExitCodeFor(got.Code))
			}
		})
	}
}

// TestMapCoreErr_M3Errors は M3 S1 の core の sentinel（ErrLocked・ErrRunInProgress・
// ErrBudgetExceeded）が mapCoreErr で正しい ErrorCode（AC-159〜161: いずれも終了コード 1）へ
// 写像されることを検証する。invoker_unavailable（AC-158: 終了コード 2）は core の sentinel を
// 経由せず、runClassifyAuto・runPlanAuto・runCycle が invoker.ErrClaudeNotFound から直接作る
// （その終了コードは各コマンドのテストが検証する）。
func TestMapCoreErr_M3Errors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		want ErrorCode
	}{
		{"locked", core.ErrLocked, CodeLocked},                          // AC-159
		{"run in progress", core.ErrRunInProgress, CodeRunInProgress},   // AC-160
		{"budget exceeded", core.ErrBudgetExceeded, CodeBudgetExceeded}, // AC-161
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := mapCoreErr(c.err)
			if got.Code != c.want {
				t.Fatalf("mapCoreErr(%v).Code = %q, want %q", c.err, got.Code, c.want)
			}
			if ExitCodeFor(got.Code) != 1 {
				t.Fatalf("ExitCodeFor(%q) = %d, want 1", got.Code, ExitCodeFor(got.Code))
			}
		})
	}
}

// TestMapCoreErr_InvalidTransition は #10 で足した core.ErrInvalidTransition が
// CodeInvalidTransition（終了コード 1）へ写像されることを検証する（AC-24）。
func TestMapCoreErr_InvalidTransition(t *testing.T) {
	t.Parallel()
	got := mapCoreErr(core.ErrInvalidTransition)
	if got.Code != CodeInvalidTransition {
		t.Fatalf("mapCoreErr(ErrInvalidTransition).Code = %q, want %q", got.Code, CodeInvalidTransition)
	}
	if ExitCodeFor(got.Code) != 1 {
		t.Fatalf("ExitCodeFor(%q) = %d, want 1", got.Code, ExitCodeFor(got.Code))
	}
}

// TestMapCoreErr_Conflict は #12 で足した core.ErrConflict が CodeConflict
// （終了コード 1）へ写像されることを検証する（AC-46）。
func TestMapCoreErr_Conflict(t *testing.T) {
	t.Parallel()
	got := mapCoreErr(core.ErrConflict)
	if got.Code != CodeConflict {
		t.Fatalf("mapCoreErr(ErrConflict).Code = %q, want %q", got.Code, CodeConflict)
	}
	if ExitCodeFor(got.Code) != 1 {
		t.Fatalf("ExitCodeFor(%q) = %d, want 1", got.Code, ExitCodeFor(got.Code))
	}
}

func TestNewError_SetsCodeAndMessage(t *testing.T) {
	t.Parallel()
	err := NewError(CodeNotFound, "C-1 not found")
	if err.Code != CodeNotFound {
		t.Errorf("Code = %q, want %q", err.Code, CodeNotFound)
	}
	if err.Error() != "C-1 not found" {
		t.Errorf("Error() = %q, want %q", err.Error(), "C-1 not found")
	}
}

// M4.5 の表は 2 行（upstream_unavailable・dependency_cycle〔S2〕）。upstream_unavailable は M2 の表では
// 終了コード 2（`gh` が無い）、M4.5 の表では 1（承認の ① で release を承認の対象にできない）で、
// 表（errorCodeTable）は M2 の 2 を持ち、approve の経路が newReleaseNotApprovableError で 1 を出す。
// dependency_cycle は S2 で足し、表（errorCodeTable）に終了コード 1 で持つ。
func TestUpstreamUnavailableIsExit1OnTheApprovePath(t *testing.T) {
	t.Parallel()
	if got := ExitCodeFor(CodeUpstreamUnavailable); got != 2 {
		t.Errorf("table exit of upstream_unavailable = %d, want 2 (M2: gh is missing)", got)
	}
	e := newReleaseNotApprovableError("m")
	if e.Code != CodeUpstreamUnavailable || e.ExitCode != 1 {
		t.Errorf("newReleaseNotApprovableError = %+v", e)
	}
}

// AC-10: CLI が定義するエラーコードの一覧に serialized が無い。
// AC-10 は core の見直しの区切り S1（docs/features/core-redesign.md。番号は masanami/flywheel#732 の受入基準の並び順）の番号。
func TestErrorCodeTable_HasNoSerialized(t *testing.T) {
	t.Parallel()
	for _, e := range errorCodeTable {
		if e.Code == "serialized" {
			t.Errorf("errorCodeTable contains the removed code %q", e.Code)
		}
	}
}

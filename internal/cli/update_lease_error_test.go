package cli

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// 更新以外のコマンドが排他を取れないときは、更新の失敗の文言を出さない。
func TestCommandLeaseErrorDoesNotClaimUpdateFailure(t *testing.T) {
	busy := fmt.Errorf("%w: held", core.ErrUpdateInUse)
	for _, tc := range []struct {
		name  string
		serve bool
		want  string
	}{
		{"serve", true, "Web サーバーを起動できません"},
		{"command", false, "更新中のため実行できません"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := commandLeaseError(busy, tc.serve)
			if e.Code != CodeConflict || !strings.Contains(e.Message, tc.want) || strings.Contains(e.Message, "更新できません") {
				t.Fatalf("got %s: %s", e.Code, e.Message)
			}
		})
	}
	if e := commandLeaseError(errors.New("io"), false); e.Code != CodeInternalError {
		t.Fatalf("other error: %s", e.Code)
	}
}

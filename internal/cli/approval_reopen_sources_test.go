package cli

import (
	"errors"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// 完了から戻す前の口は、宣言を読めなければ口を渡さず、読めなかった誤りを渡す（core が口を要するとき、競合でなく
// config_not_found・config_invalid で終える）。
func TestReopenContractSources_PassesTheLoadErrorWhenTheDeclarationsCannotBeRead(t *testing.T) {
	ws := setupWorkspaceWithPosition(t) // agent.json はあり、connectors.json は無い
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cs := reopenContractSources(Args{Store: st})
	if cs.Contract != nil || cs.Connectors != nil {
		t.Fatalf("sources = %+v, want no client", cs)
	}
	if !errors.Is(cs.LoadErr, core.ErrConfigNotFound) {
		t.Fatalf("LoadErr = %v, want ErrConfigNotFound", cs.LoadErr)
	}
	if got := mapCoreErr(cs.LoadErr); got == nil || got.Code != CodeConfigNotFound {
		t.Errorf("mapCoreErr = %v, want config_not_found", got)
	}
}

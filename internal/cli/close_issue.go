package cli

import (
	"context"
	"fmt"
	"github.com/masanami/flywheel/internal/core"
	"strings"
)

func writeIssueLifecycle(b *strings.Builder, st *core.IssueLifecycle) {
	if st == nil {
		return
	}
	fmt.Fprintf(b, "Issue (%s): %s %s\n  作成: %s (%d 回失敗) %s\n  クローズ: %s (%d 回失敗) %s\n", st.Target, st.Repo, st.URL, st.CreateState, st.CreateFailures, st.CreateError, st.CloseState, st.CloseFailures, st.CloseError)
	if st.CloseFailures >= 3 {
		fmt.Fprintf(b, "  再試行: flywheel close-issue %s\n", st.Target)
	}
}
func runCloseIssue(a Args) (any, error) {
	client, err := newIngestClient(a.lookPath())
	if err != nil {
		return nil, err
	}
	st, err := a.Store.RetryIssueClose(context.Background(), client, a.Positional[0])
	if err != nil {
		return nil, mapCoreErr(err)
	}
	var b strings.Builder
	if st == nil {
		b.WriteString("Issue クローズの対象ではありません。\n")
	} else {
		writeIssueLifecycle(&b, st)
	}
	return textOutput{json: struct {
		Issue *core.IssueLifecycle `json:"issue"`
	}{Issue: st}, text: b.String()}, nil
}

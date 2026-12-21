package view

import (
	"reflect"
	"strings"
	"testing"
)

// 依頼の要約と違う点（request_summary・request_differences）は、API の承認の要約（ApprovalSummary.plan）だけに出す。
// CLI の承認の要約と --json の型（ChallengeApprovalResponse・OperationApprovalResponse）の中には、この 2 つの欄が無い。
func TestRequestFieldsAreNotInTheCLIApprovalJSON(t *testing.T) {
	t.Parallel()
	for _, typ := range []reflect.Type{reflect.TypeOf(ChallengeApprovalResponse{}), reflect.TypeOf(OperationApprovalResponse{})} {
		if names := jsonNamesIn(typ, map[reflect.Type]bool{}); containsAny(names, "request_summary", "request_differences") {
			t.Errorf("%s has a request field: %v", typ, names)
		}
	}
	// 対照: API の承認の要約の型には 2 つの欄がある（上の検査が空振りでないことの確認）。
	if names := jsonNamesIn(reflect.TypeOf(ApprovalSummary{}), map[reflect.Type]bool{}); !containsAny(names, "request_summary") {
		t.Errorf("ApprovalSummary lacks request_summary: %v", names)
	}
}

func jsonNamesIn(t reflect.Type, seen map[reflect.Type]bool) []string {
	for t.Kind() == reflect.Ptr || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || seen[t] {
		return nil
	}
	seen[t] = true
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" && name != "-" {
			out = append(out, name)
		}
		out = append(out, jsonNamesIn(f.Type, seen)...)
	}
	return out
}

func containsAny(list []string, want ...string) bool {
	for _, l := range list {
		for _, w := range want {
			if l == w {
				return true
			}
		}
	}
	return false
}

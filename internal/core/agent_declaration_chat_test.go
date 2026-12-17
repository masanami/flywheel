package core

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// docs/features/core-redesign-s4d.md S4d-1「宣言」（AC-63・64・98・103・104・131・140）。

func loadChatDecl(t *testing.T, json string) (*AgentDeclaration, error) {
	t.Helper()
	return LoadAgentDeclaration(writeAgentJSON(t, json))
}

// chat_tools・chat_max_turns・chat_timeout_sec は無くした項目で、書いた宣言は読み込みが誤り（値は問わない。
// 黙って無視しない）。
func TestChatDeclaration_RemovedKeysAreInvalid(t *testing.T) {
	t.Parallel()
	for key, values := range map[string][]string{
		"chat_tools":       {`"restricted"`, `"full"`, `null`},
		"chat_max_turns":   {`30`, `null`},
		"chat_timeout_sec": {`600`, `null`},
	} {
		for _, v := range values {
			_, err := loadChatDecl(t, fmt.Sprintf(`{%q: %s}`, key, v))
			if !errors.Is(err, ErrConfigInvalid) || !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "removed") {
				t.Errorf("%s: %s: error = %v, want ErrConfigInvalid naming the key and \"removed\"", key, v, err)
			}
		}
	}
}

// AC-131: chat_approvable_operations が無いとき、すべての種類（release・delete・external_send・other）。
// 宣言に書いた種類は既定に足さず、書いたとおりに絞る。空の一覧とは別。
func TestChatDeclaration_ApprovableOperations(t *testing.T) {
	t.Parallel()
	allKinds := []OperationKind{OperationKindRelease, OperationKindDelete, OperationKindExternalSend, OperationKindOther}
	decl, err := loadChatDecl(t, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decl.ChatApprovableOperations, allKinds) {
		t.Errorf("default = %v, want %v", decl.ChatApprovableOperations, allKinds)
	}
	for _, k := range allKinds {
		if !decl.ChatCanApprove(k) {
			t.Errorf("ChatCanApprove(%s) on the default = false, want true", k)
		}
	}

	// agent.json が無いワークスペースも同じ既定。
	noFile, err := LoadAgentDeclaration(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(noFile.ChatApprovableOperations, allKinds) {
		t.Errorf("default without agent.json = %v, want %v", noFile.ChatApprovableOperations, allKinds)
	}
	for _, k := range allKinds {
		if !noFile.ChatCanApprove(k) {
			t.Errorf("ChatCanApprove(%s) without agent.json = false, want true", k)
		}
	}

	// release だけに絞った宣言は、ほかの種類を既定から足さない。
	decl, err = loadChatDecl(t, `{"chat_approvable_operations": ["release"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if want := []OperationKind{OperationKindRelease}; !reflect.DeepEqual(decl.ChatApprovableOperations, want) {
		t.Errorf("narrowed list = %v, want %v", decl.ChatApprovableOperations, want)
	}
	if !decl.ChatCanApprove(OperationKindRelease) || decl.ChatCanApprove(OperationKindDelete) || decl.ChatCanApprove(OperationKindExternalSend) || decl.ChatCanApprove(OperationKindOther) {
		t.Errorf("ChatCanApprove on [release]: release=%v delete=%v external_send=%v other=%v",
			decl.ChatCanApprove(OperationKindRelease), decl.ChatCanApprove(OperationKindDelete), decl.ChatCanApprove(OperationKindExternalSend), decl.ChatCanApprove(OperationKindOther))
	}

	decl, err = loadChatDecl(t, `{"chat_approvable_operations": []}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(decl.ChatApprovableOperations) != 0 || decl.ChatApprovableOperations == nil {
		t.Errorf("empty list = %#v, want a non-nil empty list", decl.ChatApprovableOperations)
	}
	for _, k := range allKinds {
		if decl.ChatCanApprove(k) {
			t.Errorf("ChatCanApprove(%s) on the empty list = true, want false", k)
		}
	}

	decl, err = loadChatDecl(t, `{"chat_approvable_operations": ["release", "external_send", "release"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if want := []OperationKind{OperationKindRelease, OperationKindExternalSend}; !reflect.DeepEqual(decl.ChatApprovableOperations, want) {
		t.Errorf("list = %v, want %v (duplicates merged, order kept)", decl.ChatApprovableOperations, want)
	}
	if !decl.ChatCanApprove(OperationKindExternalSend) || decl.ChatCanApprove(OperationKindDelete) {
		t.Errorf("ChatCanApprove: external_send=%v delete=%v", decl.ChatCanApprove(OperationKindExternalSend), decl.ChatCanApprove(OperationKindDelete))
	}
}

// AC-140: 決まった種類でない値は読み込みが誤り。
func TestChatDeclaration_ApprovableOperationsInvalid(t *testing.T) {
	t.Parallel()
	for _, v := range []string{`["deploy"]`, `["release", "x"]`, `[""]`, `[" release"]`, `[1]`, `[null]`, `"release"`, `null`, `{}`} {
		t.Run(v, func(t *testing.T) {
			if _, err := loadChatDecl(t, fmt.Sprintf(`{"chat_approvable_operations": %s}`, v)); !errors.Is(err, ErrConfigInvalid) {
				t.Fatalf("error = %v, want ErrConfigInvalid", err)
			}
		})
	}
}

func TestChatDeclaration_KeysAreListedForTheForbiddenTerms(t *testing.T) {
	t.Parallel()
	have := map[string]bool{}
	for _, k := range AgentDeclarationKeys() {
		have[k] = true
	}
	for _, k := range []string{"chat_approvable_operations"} {
		if !have[k] {
			t.Errorf("AgentDeclarationKeys lacks %q", k)
		}
	}
}

// 既定の一覧は呼び出しごとに別の値で、1 つの宣言の書き換えが他へ及ばない。
func TestChatDeclaration_DefaultListIsNotShared(t *testing.T) {
	t.Parallel()
	a, _ := loadChatDecl(t, `{}`)
	a.ChatApprovableOperations[0] = OperationKindOther
	b, _ := loadChatDecl(t, `{}`)
	want := []OperationKind{OperationKindRelease, OperationKindDelete, OperationKindExternalSend, OperationKindOther}
	if !reflect.DeepEqual(b.ChatApprovableOperations, want) {
		t.Errorf("default list was mutated through another declaration: %v, want %v", b.ChatApprovableOperations, want)
	}
}

package codex

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fakeServer(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+body), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestClientProtocol(t *testing.T) {
	bin := fakeServer(t, `
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r list
printf '%s\n' '{"method":"thread/tokenUsage/updated","params":{"value":3}}'
printf '%s\n' '{"id":2,"result":{"data":[1,2]}}'
printf '%s\n' '{"id":"approval-1","method":"item/commandExecution/requestApproval","params":{}}'
read -r answer
case "$answer" in *'"id":"approval-1"'*'"decision":"decline"'*) ;; *) exit 9;; esac
printf '%s\n' '{"method":"test/answered"}'
read -r finish
`)
	c, err := Start(bin, t.TempDir(), nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Data []int `json:"data"`
	}
	if err := c.Call(ctx, "model/list", map[string]any{}, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 2 {
		t.Fatalf("got %+v", out)
	}
	next := func() Message {
		t.Helper()
		select {
		case m, ok := <-c.Events():
			if !ok {
				t.Fatalf("events ended: %v", c.Err())
			}
			return m
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return Message{}
		}
	}
	if got := next(); got.Method != "thread/tokenUsage/updated" {
		t.Fatalf("got %+v", got)
	}
	request := next()
	if request.Method != "item/commandExecution/requestApproval" || string(request.ID) != `"approval-1"` {
		t.Fatalf("got %+v", request)
	}
	if err := c.Answer(request.ID, map[string]string{"decision": "decline"}); err != nil {
		t.Fatal(err)
	}
	if got := next(); got.Method != "test/answered" {
		t.Fatalf("got %+v", got)
	}
}

func TestClientRPCError(t *testing.T) {
	bin := fakeServer(t, `
read -r init
printf '%s\n' '{"id":1,"error":{"code":-32602,"message":"invalid params"}}'
read -r finish
`)
	c, err := Start(bin, t.TempDir(), nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 115*time.Second)
	defer cancel()
	err = c.Initialize(ctx)
	var rpc *RPCError
	if !errors.As(err, &rpc) || rpc.Code != -32602 {
		t.Fatalf("got %v", err)
	}
}

func TestClientMalformedOutput(t *testing.T) {
	bin := fakeServer(t, `
read -r init
printf '%s\n' 'not json'
sleep 30
`)
	c, err := Start(bin, t.TempDir(), nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Initialize(ctx); err == nil {
		t.Fatal("expected error")
	}
}

func TestMessagePreservesStringRequestID(t *testing.T) {
	var m Message
	if err := json.Unmarshal([]byte(`{"id":"x","method":"a","params":{}}`), &m); err != nil {
		t.Fatal(err)
	}
	if string(m.ID) != `"x"` {
		t.Fatalf("got %s", m.ID)
	}
}

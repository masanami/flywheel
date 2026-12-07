package github

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// AuthIdentity は gh auth token の値のハッシュを返し、トークンそのものは返さない（flywheel#1471）。
func TestAuthIdentity_HashesToken(t *testing.T) {
	dir := newFakeGHDir(t)
	t.Setenv(envScenario, "auth_token_ok")
	c := newTestClient(t, dir)
	id, err := c.AuthIdentity(context.Background())
	if err != nil {
		t.Fatalf("AuthIdentity: %v", err)
	}
	sum := sha256.Sum256([]byte("gho_secret_value"))
	if id != hex.EncodeToString(sum[:]) {
		t.Errorf("identity = %q, want the sha256 of the token", id)
	}
	if strings.Contains(id, "secret") {
		t.Errorf("identity leaks the token: %q", id)
	}
}

func TestAuthIdentity_FailsOnEmptyOrError(t *testing.T) {
	for _, sc := range []string{"auth_token_empty", "current_login_fail_exit"} {
		t.Run(sc, func(t *testing.T) {
			dir := newFakeGHDir(t)
			t.Setenv(envScenario, sc)
			c := newTestClient(t, dir)
			if _, err := c.AuthIdentity(context.Background()); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

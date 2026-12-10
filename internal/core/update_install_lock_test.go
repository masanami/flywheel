package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInstallationLeaseBlocksUpdateWhileCommandsRun(t *testing.T) {
	state := t.TempDir()
	a, err := AcquireInstallationLease(state, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	b, err := AcquireInstallationLease(state, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	if _, err := AcquireInstallationLease(state, true); !errors.Is(err, ErrUpdateInUse) {
		t.Fatalf("update lock: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireInstallationLease(state, true); !errors.Is(err, ErrUpdateInUse) {
		t.Fatalf("second command did not block update: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	update, err := AcquireInstallationLease(state, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = update.Close() }()
	for _, exclusive := range []bool{true, false} {
		if _, err := AcquireInstallationLease(state, exclusive); !errors.Is(err, ErrUpdateInUse) {
			t.Fatalf("operation entered during update: %v", err)
		}
	}
	if err := update.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(state, "installation.lock")); err != nil {
		t.Fatal(err)
	}
	c, err := AcquireInstallationLease(state, false)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
}

func TestUpdateIntentDoesNotInterruptChildrenOfAdmittedCommands(t *testing.T) {
	m := &ManagedInstallation{StateDir: t.TempDir()}
	parent, err := m.AcquireCommandLease()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = parent.Close() }()
	intent, err := m.AcquireUpdateIntent()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = intent.Close() }()
	child, err := m.AcquireCommandLease()
	if err != nil {
		t.Fatalf("update intent disrupted admitted task's child: %v", err)
	}
	defer func() { _ = child.Close() }()
	if _, err := AcquireInstallationLease(m.StateDir, true); !errors.Is(err, ErrUpdateInUse) {
		t.Fatalf("update excluded active child: %v", err)
	}
	if _, err := m.AcquireServeCommandLease(); !errors.Is(err, ErrUpdateInUse) {
		t.Fatalf("new server entered during update handoff: %v", err)
	}
}

func TestRestartCommandLeaseWaitsForCompetingUpdate(t *testing.T) {
	m := &ManagedInstallation{StateDir: t.TempDir()}
	exclusive, err := AcquireInstallationLease(m.StateDir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = exclusive.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		l, err := m.AcquireRestartCommandLease(ctx)
		if l != nil {
			_ = l.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("restart did not wait: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if err := exclusive.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("restart did not take released lock")
	}
}

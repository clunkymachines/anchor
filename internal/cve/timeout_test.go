package cve

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type hangingScanner struct{}

func (hangingScanner) ScanSPDX(ctx context.Context, _ string) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestWorkerFailsAStuckScanAndContinues(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, organisationID, releaseID, storageDir := testWorkerRelease(t)
	defer store.Close()
	run, err := store.EnqueueCVEScan(ctx, organisationID, releaseID, "auto")
	if err != nil {
		t.Fatalf("enqueue scan: %v", err)
	}
	worker := NewWorker(Config{Store: store, Scanner: hangingScanner{}, ReleaseStorageDir: storageDir, ScanTimeout: 20 * time.Millisecond})
	if err := worker.ProcessPending(ctx); err != nil {
		t.Fatalf("process pending: %v", err)
	}
	updated, err := store.CVEScanRun(context.Background(), organisationID, run.ID)
	if err != nil {
		t.Fatalf("load scan run: %v", err)
	}
	if updated.Status != "failed" || !strings.Contains(updated.ErrorMessage, "timed out after 20ms") {
		t.Fatalf("expected a timed out scan, got %#v", updated)
	}
}

func TestExternalScannerStopsWhenAChildKeepsTheOutputOpen(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}

	dir := t.TempDir()
	script := filepath.Join(dir, "grype")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 30 &\nwait\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := (ExternalScanner{Path: script, waitDelay: 50 * time.Millisecond}).ScanSPDX(ctx, filepath.Join(dir, "app.spdx")); err == nil {
		t.Fatal("expected the scan to fail")
	}
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("scan returned after %s", elapsed)
	}
}

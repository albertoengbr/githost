package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"githost.dev/githost/internal/backup"
	"githost.dev/githost/internal/database"
	"githost.dev/githost/internal/store"
	"githost.dev/githost/migrations"
)

func TestRetentionDays(t *testing.T) {
	cases := map[string]int{
		"":      90,
		"30":    30,
		"1":     1,
		"0":     90,
		"-5":    90,
		"junk":  90,
		"99999": 3650,
	}
	for detail, want := range cases {
		if got := retentionDays(detail); got != want {
			t.Errorf("retentionDays(%q) = %d, want %d", detail, got, want)
		}
	}
}

// newTestRunner wires a runner over a real temporary database.
func newTestRunner(t *testing.T) (*Runner, *store.Store) {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Migrate(ctx, db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	st := store.New(db)
	return New(st, slog.New(slog.NewTextHandler(io.Discard, nil))), st
}

// TestScheduleMaintenanceDeduplicates: the server keeps prune_sessions
// queued, but only one copy at a time.
func TestScheduleMaintenanceDeduplicates(t *testing.T) {
	r, st := newTestRunner(t)
	ctx := context.Background()

	r.scheduleMaintenance(ctx)
	// Pretend the interval elapsed: the pending job must still block a
	// duplicate.
	r.lastMaintenance = time.Time{}
	r.scheduleMaintenance(ctx)

	job, err := st.ClaimNextPendingJob(ctx)
	if err != nil || job.Kind != "prune_sessions" {
		t.Fatalf("scheduled job = %+v, %v", job, err)
	}
	if _, err := st.ClaimNextPendingJob(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("duplicate prune_sessions job scheduled: %v", err)
	}
}

// TestRotateBackupsJob: the rotate_backups handler really prunes the
// directory carried in the job detail (it used to be a logged no-op).
func TestRotateBackupsJob(t *testing.T) {
	r, st := newTestRunner(t)
	ctx := context.Background()

	dir := t.TempDir()
	for i := 0; i < 9; i++ {
		name := fmt.Sprintf("githost-backup-2026010%d-000000.tar.gz", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.EnqueueJob(ctx, "rotate_backups", dir, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)

	infos, err := backup.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != backupRetention {
		t.Fatalf("kept %d backups, want %d", len(infos), backupRetention)
	}
}

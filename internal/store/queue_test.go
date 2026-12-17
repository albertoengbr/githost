package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestClaimNextPendingJobHonorsRunAt: the queue must not run jobs before
// their scheduled time and must pick the earliest due one.
func TestClaimNextPendingJobHonorsRunAt(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if err := s.EnqueueJob(ctx, "prune_sessions", "", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimNextPendingJob(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("future job claimed: %v", err)
	}

	if err := s.EnqueueJob(ctx, "prune_audit_events", "30", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	job, err := s.ClaimNextPendingJob(ctx)
	if err != nil || job.Kind != "prune_audit_events" {
		t.Fatalf("due job not claimed: %v %+v", err, job)
	}
	if job.Status != "running" {
		t.Fatalf("claimed job status = %q", job.Status)
	}
	if err := s.FinishJob(ctx, job.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimNextPendingJob(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-due job claimed again: %v", err)
	}
}

package store

import (
	"context"
	"testing"
)

// TestPullRequestStateGuards: a merged pull request is final - neither a
// second merge nor a reopen may succeed (the state='open' CAS).
func TestPullRequestStateGuards(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	alice, err := s.CreateUser(ctx, "alice", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	uuid, err := NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	repo, err := s.CreateRepository(ctx, alice.ID, uuid, "proj", "", VisibilityPrivate, "main")
	if err != nil {
		t.Fatal(err)
	}
	pr, err := s.CreatePullRequest(ctx, repo.ID, alice.ID, "title", "body", "main", "feature")
	if err != nil {
		t.Fatal(err)
	}

	first := "1111111111111111111111111111111111111111"
	if err := s.MarkMerged(ctx, pr.ID, alice.ID, first); err != nil {
		t.Fatalf("first merge: %v", err)
	}
	if err := s.MarkMerged(ctx, pr.ID, alice.ID, "2222222222222222222222222222222222222222"); err == nil {
		t.Fatal("second merge of the same pull request succeeded")
	}
	if err := s.SetPullRequestState(ctx, pr.ID, "open"); err == nil {
		t.Fatal("merged pull request was reopened")
	}

	got, err := s.PullRequestByNumber(ctx, repo.ID, pr.Number)
	if err != nil || got.State != "merged" || got.MergeCommit != first {
		t.Fatalf("pull request after guards: %+v %v", got, err)
	}
}

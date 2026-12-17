package httpx

import (
	"crypto/tls"
	"net/http/httptest"
	"testing"
)

func TestSchemeAndCloneURL(t *testing.T) {
	plain := httptest.NewRequest("GET", "http://git.example.test/alice/proj", nil)
	if got := Scheme(plain); got != "http" {
		t.Fatalf("plain scheme = %q", got)
	}
	if got := CloneURL(plain, "alice", "proj"); got != "http://git.example.test/alice/proj.git" {
		t.Fatalf("plain clone url = %q", got)
	}

	// A TLS-terminating proxy is represented by a non-nil r.TLS.
	secure := httptest.NewRequest("GET", "https://git.example.test/alice/proj", nil)
	secure.TLS = &tls.ConnectionState{}
	if got := Scheme(secure); got != "https" {
		t.Fatalf("secure scheme = %q", got)
	}
	if got := CloneURL(secure, "alice", "proj"); got != "https://git.example.test/alice/proj.git" {
		t.Fatalf("secure clone url = %q", got)
	}
}

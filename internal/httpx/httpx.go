// Package httpx holds small HTTP helpers shared by the web UI and the REST
// API (URLs are user-visible in both, so they must agree).
package httpx

import "net/http"

// Scheme returns the scheme the client used to reach the server: "https"
// when the request rides on TLS directly or through a trusted
// TLS-terminating proxy (the proxy middleware marks that case by setting
// r.TLS from X-Forwarded-Proto), "http" otherwise.
func Scheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

// CloneURL builds the canonical Git clone URL for owner/name as seen by
// the requesting client.
func CloneURL(r *http.Request, owner, name string) string {
	return Scheme(r) + "://" + r.Host + "/" + owner + "/" + name + ".git"
}

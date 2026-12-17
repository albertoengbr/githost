//go:build !windows

package security

// restrictToOwner is a no-op on POSIX: os.WriteFile already applied 0600.
func restrictToOwner(string) error { return nil }

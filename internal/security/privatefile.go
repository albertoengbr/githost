package security

import "os"

// WritePrivateFile writes data to path with owner-only access: mode 0600
// on POSIX systems, plus an explicit owner-only DACL on Windows, where
// os.WriteFile mode bits are ignored and inherited ACEs would otherwise
// leave the file readable by other local users.
func WritePrivateFile(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	return restrictToOwner(path)
}

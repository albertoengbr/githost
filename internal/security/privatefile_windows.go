//go:build windows

package security

import (
	"fmt"
	"os/exec"
	"os/user"
)

// restrictToOwner replaces the inherited DACL of path with one granting
// full control to the current account only. icacls ships with Windows; the
// * prefix marks the argument as a SID, avoiding domain-name resolution.
func restrictToOwner(path string) error {
	u, err := user.Current()
	if err != nil {
		return fmt.Errorf("resolve current user: %w", err)
	}
	out, err := exec.Command("icacls", path, "/inheritance:r", "/grant:r", "*"+u.Uid+":F").CombinedOutput()
	if err != nil {
		return fmt.Errorf("restrict permissions of %s: %w (%s)", path, err, out)
	}
	return nil
}

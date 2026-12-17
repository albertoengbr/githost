package security

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWriteAndLoadSecretFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.key")

	if err := WriteSecretFile(path); err != nil {
		t.Fatalf("WriteSecretFile: %v", err)
	}
	secret, err := LoadSecretFile(path)
	if err != nil {
		t.Fatalf("LoadSecretFile: %v", err)
	}
	if len(secret) != 2*SecretBytes {
		t.Fatalf("secret length = %d, want %d", len(secret), 2*SecretBytes)
	}

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("secret file missing: %v", err)
	}

	// A second write must refuse to replace the existing secret.
	if err := WriteSecretFile(path); err == nil {
		t.Fatal("second WriteSecretFile must fail")
	}

	// Round-trip: the loaded value must not change.
	secret2, err := LoadSecretFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if secret != secret2 {
		t.Fatal("secret changed between reads")
	}
}

func TestLoadSecretFileRejectsShort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")
	if err := os.WriteFile(path, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSecretFile(path); err == nil {
		t.Fatal("want error for short secret")
	}
}

// TestWriteSecretFilePermissions locks owner-only access: POSIX mode 0600,
// and on Windows an explicit DACL without inherited ACEs (os.WriteFile mode
// bits are ignored there).
func TestWriteSecretFilePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")
	if err := WriteSecretFile(path); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		out, err := exec.Command("icacls", path).CombinedOutput()
		if err != nil {
			t.Fatalf("icacls: %v\n%s", err, out)
		}
		if strings.Contains(string(out), "(I)") {
			t.Fatalf("secret file keeps inherited ACEs:\n%s", out)
		}
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("secret file mode = %o, want 600", perm)
	}
}

package web

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"githost.dev/githost/internal/store"
)

// Upload size caps (mirrored by the store validators).
const (
	maxReleaseAssetBytes = store.MaxAssetBytes
	maxPackageBytes      = 100 << 20
	// multipartSlack covers form fields and MIME framing on top of the
	// file itself; the file size is validated exactly after parsing.
	multipartSlack = 1 << 20
)

// capRequestBody bounds the whole upload request before multipart parsing.
func capRequestBody(w http.ResponseWriter, r *http.Request, maxFile int64) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFile+multipartSlack)
}

// artifactUpload streams one multipart file field into dir under a random
// name, hashing it on the way. The caller must have capped the request body.
func artifactUpload(r *http.Request, field, dir string) (filename, storagePath, sha string, size int64, err error) {
	file, header, err := r.FormFile(field)
	if err != nil {
		return "", "", "", 0, err
	}
	defer file.Close()

	filename = sanitizeFilename(header.Filename)
	if filename == "" {
		return "", "", "", 0, errors.New("a file name is required")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", "", 0, err
	}
	id, err := store.NewUUID()
	if err != nil {
		return "", "", "", 0, err
	}
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return "", "", "", 0, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op once renamed into place

	hasher := sha256.New()
	size, err = io.Copy(io.MultiWriter(tmp, hasher), file)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", "", "", 0, err
	}

	storagePath = filepath.Join(dir, id)
	if err := os.Rename(tmpName, storagePath); err != nil {
		return "", "", "", 0, err
	}
	return filename, storagePath, hex.EncodeToString(hasher.Sum(nil)), size, nil
}

// serveArtifact re-hashes a stored file before serving it: a bit rot or a
// tampered file is refused instead of silently downloaded. Range requests
// are supported through ServeContent.
func serveArtifact(w http.ResponseWriter, r *http.Request, storagePath, filename, wantSHA string) {
	f, err := os.Open(storagePath)
	if err != nil {
		http.Error(w, "artifact is missing from storage", http.StatusInternalServerError)
		return
	}
	defer f.Close()

	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		http.Error(w, "artifact read failed", http.StatusInternalServerError)
		return
	}
	if got := hex.EncodeToString(hasher.Sum(nil)); got != wantSHA {
		http.Error(w, "artifact integrity check failed", http.StatusInternalServerError)
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		http.Error(w, "artifact seek failed", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, filename, time.Time{}, f)
}

// sanitizeFilename reduces a client-supplied file name to its base name
// without control characters or path separators.
func sanitizeFilename(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	if name == "." || name == "/" || name == "" {
		return ""
	}
	return name
}

// uploadTooLarge reports whether an error is the request-body cap firing.
func uploadTooLarge(err error) bool {
	var maxErr *http.MaxBytesError
	return errors.As(err, &maxErr)
}

// uploadError writes the right status for an upload failure.
func uploadError(w http.ResponseWriter, err error, what string) {
	if uploadTooLarge(err) {
		http.Error(w, what+" is too large", http.StatusRequestEntityTooLarge)
		return
	}
	http.Error(w, fmt.Sprintf("%s: %v", what, err), http.StatusBadRequest)
}

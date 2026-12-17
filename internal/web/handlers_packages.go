package web

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"githost.dev/githost/internal/permissions"
	"githost.dev/githost/internal/store"
)

// packageKindPattern keeps the free-form kind column sane in URLs and UI.
var packageKindPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// packagesPage lists a repository's packages; uploading is offered to
// users with write access (packages are pushed content, like git objects).
func (h *Handler) packagesPage(w http.ResponseWriter, r *http.Request) {
	pd, _, _ := h.pageData(r)
	rc, ok := h.resolveRepo(w, r)
	if !ok {
		return
	}
	pkgs, err := h.deps.Store.PackagesByRepository(r.Context(), rc.repo.ID)
	if err != nil {
		h.logger.Error("package_list_failed", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	data := struct {
		pageData
		Repo      repoView
		ActiveTab string
		CanManage bool
		CanUpload bool
		Packages  []*store.Package
	}{pageData: pd, Repo: rc.view, ActiveTab: "packages", CanManage: rc.canManage,
		CanUpload: rc.level >= permissions.Write, Packages: pkgs}
	h.render(w, http.StatusOK, "packages.tmpl", data)
}

// packageUpload stores one package file with its metadata.
func (h *Handler) packageUpload(w http.ResponseWriter, r *http.Request) {
	_, su, ok := h.requireSession(w, r)
	if !ok {
		return
	}
	rc, ok := h.resolveRepo(w, r)
	if !ok {
		return
	}
	base := "/" + rc.repo.Owner + "/" + rc.repo.Name + "/packages"
	if rc.level < permissions.Write {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if !h.verifyCSRF(r, su.Session.ID) {
		http.Redirect(w, r, base+"?msg=err-bad-csrf", http.StatusSeeOther)
		return
	}

	capRequestBody(w, r, maxPackageBytes)
	filename, storagePath, sha, size, err := artifactUpload(r, "file",
		filepath.Join(h.deps.ArtifactsDir, "packages"))
	if err != nil {
		uploadError(w, err, "package")
		return
	}
	cleanup := func() { _ = os.Remove(storagePath) }
	if size <= 0 || size > maxPackageBytes {
		cleanup()
		http.Error(w, "package: file must be between 1 byte and 100 MiB", http.StatusBadRequest)
		return
	}

	version := strings.TrimSpace(r.PostFormValue("version"))
	kind := strings.TrimSpace(r.PostFormValue("kind"))
	if kind == "" {
		kind = "generic"
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" {
		name = strings.TrimSuffix(filename, filepath.Ext(filename))
	}
	if !packageKindPattern.MatchString(kind) {
		cleanup()
		http.Error(w, "package: kind must be lowercase letters, digits or '-'", http.StatusBadRequest)
		return
	}
	if _, err := h.deps.Store.CreatePackage(r.Context(), store.Package{
		RepositoryID: rc.repo.ID,
		Name:         name,
		Version:      version,
		Kind:         kind,
		Filename:     filename,
		Size:         size,
		SHA256:       sha,
		StoragePath:  storagePath,
		AuthorID:     su.User.ID,
	}); err != nil {
		cleanup()
		http.Error(w, "package: "+err.Error(), http.StatusBadRequest)
		return
	}
	_ = h.deps.Store.Audit(r.Context(), &su.User.ID, "package.uploaded",
		rc.repo.Owner+"/"+rc.repo.Name, name+"@"+version)
	http.Redirect(w, r, base+"?msg=package-uploaded", http.StatusSeeOther)
}

// packageDownload serves one package file of the repository.
func (h *Handler) packageDownload(w http.ResponseWriter, r *http.Request) {
	rc, ok := h.resolveRepo(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		http.NotFound(w, r)
		return
	}
	pkg, err := h.deps.Store.PackageByID(r.Context(), id)
	if err != nil || pkg.RepositoryID != rc.repo.ID {
		http.NotFound(w, r)
		return
	}
	serveArtifact(w, r, pkg.StoragePath, pkg.Filename, pkg.SHA256)
}

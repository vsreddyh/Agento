package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveExport(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXPORTS_DIR", root)
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveExport("sub"); err != nil {
		t.Fatalf("sub: %v", err)
	}
	if _, err := resolveExport(""); err != nil {
		t.Fatalf("root: %v", err)
	}
	for _, bad := range []string{"..", "../etc", "sub/../../x", "/absolute"} {
		if _, err := resolveExport(bad); err == nil {
			t.Fatalf("expected rejection for %q", bad)
		}
	}
	// A dangling symlink is confined by its parent, so createFolder can
	// see it as a taken name (409) instead of an invalid path (400).
	if err := os.Symlink(filepath.Join(root, "nowhere"), filepath.Join(root, "dangling")); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveExport("dangling"); err != nil {
		t.Fatalf("dangling symlink: %v", err)
	}
}

func TestListAndDownload(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXPORTS_DIR", root)
	t.Setenv("PASSWORD", "test-secret-12345678")
	if err := os.WriteFile(filepath.Join(root, "hello.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	auth := "Bearer test-secret-12345678"

	req := httptest.NewRequest(http.MethodGet, "/api/files?path=", nil)
	req.Header.Set("Authorization", auth)
	w := httptest.NewRecorder()
	listFiles(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	if !contains(w.Body.String(), "hello.txt") {
		t.Fatalf("missing file: %s", w.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/files/download?path=hello.txt", nil)
	req.Header.Set("Authorization", auth)
	w = httptest.NewRecorder()
	downloadFile(w, req)
	if w.Code != http.StatusOK || w.Body.String() != "hi" {
		t.Fatalf("download: %d %q", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/files/download?path=../x", nil)
	req.Header.Set("Authorization", auth)
	w = httptest.NewRecorder()
	downloadFile(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("traversal: %d", w.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/files", nil)
	w = httptest.NewRecorder()
	listFiles(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no-auth: %d", w.Code)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// uploadRequest builds a multipart POST for /api/files/upload.
func uploadRequest(t *testing.T, url, field, name string, content []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile(field, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, url, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	return req
}

func TestUploadRoundTrip(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXPORTS_DIR", root)
	t.Setenv("PASSWORD", "test-secret-12345678")
	if err := os.MkdirAll(filepath.Join(root, "receipts"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Random bytes, not text: the round trip must be byte-identical.
	content := make([]byte, 1<<20)
	if _, err := rand.Read(content); err != nil {
		t.Fatal(err)
	}

	req := uploadRequest(t, "/api/files/upload?path=receipts&name=scan.bin", "file", "scan.bin", content)
	w := httptest.NewRecorder()
	uploadFile(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	if !contains(w.Body.String(), "scan.bin") {
		t.Fatalf("response names nothing: %s", w.Body.String())
	}

	// Downloading it back matches byte-for-byte.
	dl := httptest.NewRequest(http.MethodGet, "/api/files/download?path=receipts/scan.bin", nil)
	dl.Header.Set("Authorization", "Bearer test-secret-12345678")
	dw := httptest.NewRecorder()
	downloadFile(dw, dl)
	if dw.Code != http.StatusOK {
		t.Fatalf("download: %d %s", dw.Code, dw.Body.String())
	}
	if !bytes.Equal(dw.Body.Bytes(), content) {
		t.Fatal("round trip differs")
	}
}

func TestUploadConflictKeepsExisting(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXPORTS_DIR", root)
	t.Setenv("PASSWORD", "test-secret-12345678")

	first := uploadRequest(t, "/api/files/upload?path=&name=dup.txt", "file", "dup.txt", []byte("first"))
	w := httptest.NewRecorder()
	uploadFile(w, first)
	if w.Code != http.StatusOK {
		t.Fatalf("first upload: %d %s", w.Code, w.Body.String())
	}
	second := uploadRequest(t, "/api/files/upload?path=&name=dup.txt", "file", "dup.txt", []byte("second"))
	w = httptest.NewRecorder()
	uploadFile(w, second)
	if w.Code != http.StatusConflict {
		t.Fatalf("second upload: %d %s, want 409", w.Code, w.Body.String())
	}
	if !contains(w.Body.String(), "file_exists") {
		t.Fatalf("conflict is not named: %s", w.Body.String())
	}
	kept, err := os.ReadFile(filepath.Join(root, "dup.txt"))
	if err != nil || string(kept) != "first" {
		t.Fatalf("existing file replaced: %q, %v", kept, err)
	}
}

func TestUploadOversizeRefusesNamed(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXPORTS_DIR", root)
	t.Setenv("PASSWORD", "test-secret-12345678")

	big := bytes.Repeat([]byte("x"), maxUploadBytes+1)
	req := uploadRequest(t, "/api/files/upload?path=&name=big.bin", "file", "big.bin", big)
	w := httptest.NewRecorder()
	uploadFile(w, req)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize: %d %s, want 413", w.Code, w.Body.String())
	}
	if !contains(w.Body.String(), "file_too_large") {
		t.Fatalf("refusal is not named: %s", w.Body.String())
	}
	if _, err := os.Lstat(filepath.Join(root, "big.bin")); !os.IsNotExist(err) {
		t.Fatal("oversized upload left a file behind")
	}
}

func TestUploadRejectsEscapes(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXPORTS_DIR", root)
	t.Setenv("PASSWORD", "test-secret-12345678")

	for _, url := range []string{
		"/api/files/upload?path=../x&name=evil.txt",
		"/api/files/upload?path=/absolute&name=evil.txt",
		"/api/files/upload?path=&name=../evil.txt",
		"/api/files/upload?path=&name=a/b.txt",
		"/api/files/upload?path=&name=",
		// Header injection through the download's Content-Disposition:
		// quotes and controls never become stored names.
		"/api/files/upload?path=&name=evil%22.txt",
		"/api/files/upload?path=&name=evil%0D%0A.txt",
		"/api/files/upload?path=&name=%0Devil.txt",
		"/api/files/upload?path=&name=evil%7F.txt",
		// The staging prefix is reserved: such a file would store but
		// never list — reclaimable only by exact-path DELETE, not from
		// the Files tab.
		"/api/files/upload?path=&name=.upload-note.txt",
	} {
		req := uploadRequest(t, url, "file", "evil.txt", []byte("x"))
		w := httptest.NewRecorder()
		uploadFile(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400", url, w.Code)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, "evil.txt")); !os.IsNotExist(err) {
		t.Error("escape wrote outside the target")
	}
	parent := filepath.Dir(root)
	if _, err := os.Lstat(filepath.Join(parent, "evil.txt")); !os.IsNotExist(err) {
		_ = os.Remove(filepath.Join(parent, "evil.txt"))
		t.Error("escape wrote outside the exports root")
	}
}

func TestUploadAuthAndMethod(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXPORTS_DIR", root)
	t.Setenv("PASSWORD", "test-secret-12345678")

	req := uploadRequest(t, "/api/files/upload?path=&name=a.txt", "file", "a.txt", []byte("x"))
	req.Header.Del("Authorization")
	w := httptest.NewRecorder()
	uploadFile(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no-auth: %d, want 401", w.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/files/upload?path=&name=a.txt", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	uploadFile(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d, want 405", w.Code)
	}

	// Missing file part is a named 400, not a 500.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.Close()
	req = httptest.NewRequest(http.MethodPost, "/api/files/upload?path=&name=a.txt", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	uploadFile(w, req)
	if w.Code != http.StatusBadRequest || !contains(w.Body.String(), "file_missing") {
		t.Fatalf("no part: %d %s", w.Code, w.Body.String())
	}
}

func TestUploadBodyCapRefusesNamed(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXPORTS_DIR", root)
	t.Setenv("PASSWORD", "test-secret-12345678")

	// A small file buried behind megabytes of padding: the whole-request
	// cap fires during multipart parsing, before the file bytes are ever
	// staged — answered 413, not 400, with the named detail.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("pad", string(bytes.Repeat([]byte("p"), maxUploadBytes+(1<<20)))); err != nil {
		t.Fatal(err)
	}
	part, err := mw.CreateFormFile("file", "tiny.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("tiny")); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/files/upload?path=&name=tiny.txt", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w := httptest.NewRecorder()
	uploadFile(w, req)
	if w.Code != http.StatusRequestEntityTooLarge || !contains(w.Body.String(), "file_too_large") {
		t.Fatalf("body cap: %d %s, want named 413", w.Code, w.Body.String())
	}
	if _, err := os.Lstat(filepath.Join(root, "tiny.txt")); !os.IsNotExist(err) {
		t.Fatal("capped upload left a file behind")
	}
}

func TestListHidesUploadStaging(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXPORTS_DIR", root)
	t.Setenv("PASSWORD", "test-secret-12345678")
	if err := os.WriteFile(filepath.Join(root, ".upload-12345"), []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "real.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/files?path=", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w := httptest.NewRecorder()
	listFiles(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	if contains(w.Body.String(), ".upload-12345") {
		t.Fatalf("staging file listed: %s", w.Body.String())
	}
	if !contains(w.Body.String(), "real.txt") {
		t.Fatalf("real file missing: %s", w.Body.String())
	}
}

func TestDownloadSanitizesStoredName(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXPORTS_DIR", root)
	t.Setenv("PASSWORD", "test-secret-12345678")
	// Planted outside the upload path (uploads reject these now): the
	// download must still serve a safe header.
	evils := []string{"evil\".txt", "a\\b.txt"}
	for _, evil := range evils {
		if err := os.WriteFile(filepath.Join(root, evil), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, evil := range evils {
		req := httptest.NewRequest(http.MethodGet, "/api/files/download?path="+url.QueryEscape(evil), nil)
		req.Header.Set("Authorization", "Bearer test-secret-12345678")
		w := httptest.NewRecorder()
		downloadFile(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("download %q: %d %s", evil, w.Code, w.Body.String())
		}
		cd := w.Header().Get("Content-Disposition")
		// The header legitimately wraps the name in quotes; what must
		// not survive is the raw quote/backslash inside it.
		if strings.Contains(cd, "evil\".txt") || strings.Contains(cd, "a\\b") {
			t.Fatalf("header carries the raw name: %q", cd)
		}
		if !strings.Contains(cd, "filename=") {
			t.Fatalf("no filename in header: %q", cd)
		}
	}
}

func TestDeleteFile(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXPORTS_DIR", root)
	t.Setenv("PASSWORD", "test-secret-12345678")
	auth := "Bearer test-secret-12345678"
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "gone.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}

	del := func(method, path string, withAuth bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/files/delete?path="+url.QueryEscape(path), nil)
		if withAuth {
			req.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		deleteFile(w, req)
		return w
	}

	// Wrong method first: the file must survive it.
	if w := del(http.MethodGet, "sub/gone.txt", true); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("method: %d %s", w.Code, w.Body.String())
	}
	if w := del(http.MethodDelete, "sub/gone.txt", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("no-auth: %d %s", w.Code, w.Body.String())
	}
	for _, bad := range []string{"", "../x", "sub/../../x", "/absolute"} {
		if w := del(http.MethodDelete, bad, true); w.Code != http.StatusBadRequest {
			t.Fatalf("escape %q: %d %s", bad, w.Code, w.Body.String())
		}
	}
	if w := del(http.MethodDelete, "sub", true); w.Code != http.StatusBadRequest {
		t.Fatalf("dir: %d %s", w.Code, w.Body.String())
	}
	if w := del(http.MethodDelete, "missing.txt", true); w.Code != http.StatusNotFound {
		t.Fatalf("missing: %d %s", w.Code, w.Body.String())
	}

	if w := del(http.MethodDelete, "sub/gone.txt", true); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	} else if !contains(w.Body.String(), "gone.txt") {
		t.Fatalf("response names nothing: %s", w.Body.String())
	}
	if _, err := os.Lstat(filepath.Join(root, "sub", "gone.txt")); !os.IsNotExist(err) {
		t.Fatalf("file still on disk")
	}
	// The sibling and the now-empty folder survive.
	if _, err := os.Lstat(filepath.Join(root, "keep.txt")); err != nil {
		t.Fatalf("sibling gone: %v", err)
	}
	if info, err := os.Lstat(filepath.Join(root, "sub")); err != nil || !info.IsDir() {
		t.Fatalf("folder gone: %v", err)
	}
	// Deleting twice is 404, not 500.
	if w := del(http.MethodDelete, "sub/gone.txt", true); w.Code != http.StatusNotFound {
		t.Fatalf("repeat: %d %s", w.Code, w.Body.String())
	}
}

// createFolder wires through registerFiles (#682): one level in an existing
// parent, bare validated name, confined to the exports root, no overwrite.
func TestCreateFolder(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXPORTS_DIR", root)
	t.Setenv("PASSWORD", "test-secret-12345678")
	auth := "Bearer test-secret-12345678"
	if err := os.MkdirAll(filepath.Join(root, "receipts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "receipts", "scan.bin"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerFiles(mux)
	call := func(method, target string, withAuth bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, nil)
		if withAuth {
			req.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	folder := func(dir, name string) *httptest.ResponseRecorder {
		return call(http.MethodPost, "/api/files/folder?path="+url.QueryEscape(dir)+"&name="+url.QueryEscape(name), true)
	}

	// Auth and method gates match uploadFile.
	if w := call(http.MethodPost, "/api/files/folder?path=receipts&name=2027", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("no-auth: %d %s", w.Code, w.Body.String())
	}
	if w := call(http.MethodGet, "/api/files/folder?path=receipts&name=2027", true); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET: %d Allow=%q", w.Code, w.Header().Get("Allow"))
	}
	if _, err := os.Lstat(filepath.Join(root, "receipts", "2027")); !os.IsNotExist(err) {
		t.Fatal("gated request created a folder")
	}

	// Create + list round trip: 200 with name and relative parent, empty dir.
	w := folder("receipts", "2027")
	if w.Code != http.StatusOK {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("create body: %v (%s)", err, w.Body.String())
	}
	if out["name"] != "2027" || out["path"] != "receipts" {
		t.Fatalf("create body: %v", out)
	}
	entries, err := os.ReadDir(filepath.Join(root, "receipts", "2027"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("new folder: entries=%d err=%v", len(entries), err)
	}
	w = call(http.MethodGet, "/api/files?path=receipts", true)
	if w.Code != http.StatusOK {
		t.Fatalf("list after create: %d %s", w.Code, w.Body.String())
	}
	var listed struct {
		Dirs  []map[string]any `json:"dirs"`
		Files []map[string]any `json:"files"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatalf("list body: %v (%s)", err, w.Body.String())
	}
	if len(listed.Dirs) != 1 || listed.Dirs[0]["name"] != "2027" || len(listed.Files) != 1 || listed.Files[0]["name"] != "scan.bin" {
		t.Fatalf("list after create: %v", listed)
	}
	// Root parent works too (relative path "." like upload/list).
	if w := folder("", "top"); w.Code != http.StatusOK || !contains(w.Body.String(), `"path":"."`) {
		t.Fatalf("root folder: %d %s", w.Code, w.Body.String())
	}

	// Parent must exist and be a directory.
	for _, dir := range []string{"no-such-dir", "receipts/scan.bin"} {
		w = folder(dir, "child")
		if w.Code != http.StatusNotFound || !contains(w.Body.String(), "folder not found") {
			t.Fatalf("parent %q: %d %s", dir, w.Code, w.Body.String())
		}
	}
	if _, err := os.Lstat(filepath.Join(root, "no-such-dir")); !os.IsNotExist(err) {
		t.Fatal("missing parent was created")
	}

	// Taken names: existing folder, existing file, and dangling symlink.
	if w := folder("receipts", "2027"); w.Code != http.StatusConflict || !contains(w.Body.String(), "folder_exists") {
		t.Fatalf("duplicate folder: %d %s", w.Code, w.Body.String())
	}
	if w := folder("receipts", "scan.bin"); w.Code != http.StatusConflict || !contains(w.Body.String(), "folder_exists") {
		t.Fatalf("file collision: %d %s", w.Code, w.Body.String())
	}
	if kept, err := os.ReadFile(filepath.Join(root, "receipts", "scan.bin")); err != nil || string(kept) != "keep" {
		t.Fatalf("existing file touched: %q %v", kept, err)
	}
	dangling := filepath.Join(root, "receipts", "dangling")
	if err := os.Symlink(filepath.Join(root, "nowhere"), dangling); err != nil {
		t.Fatal(err)
	}
	if w := folder("receipts", "dangling"); w.Code != http.StatusConflict || !contains(w.Body.String(), "folder_exists") {
		t.Fatalf("dangling symlink: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Lstat(dangling); err != nil {
		t.Fatalf("dangling symlink replaced: %v", err)
	}

	// Invalid bare names (including staging prefix and >255 bytes).
	badNames := []string{"", ".", "..", "a/b", `a\b`, `evil"`, "evil\r\n", "evil\x7f", ".upload-x", strings.Repeat("a", maxNameBytes+1)}
	for _, name := range badNames {
		w = folder("receipts", name)
		if w.Code != http.StatusBadRequest || !contains(w.Body.String(), "invalid_name") {
			t.Errorf("name %q: got %d %s, want 400 invalid_name", name, w.Code, w.Body.String())
		}
	}
	entries, err = os.ReadDir(filepath.Join(root, "receipts"))
	if err != nil || len(entries) != 3 { // 2027, scan.bin, dangling + nothing else
		t.Fatalf("invalid names created entries: %v %v", entries, err)
	}

	// Path confinement: absolute, .., and a symlink out of the exports root.
	parent := filepath.Dir(root)
	if err := os.Symlink(parent, filepath.Join(root, "receipts", "out")); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"../x", "/absolute", "receipts/../../x", "receipts/out"} {
		w = folder(dir, "evil")
		if w.Code != http.StatusBadRequest || !contains(w.Body.String(), "invalid path") {
			t.Errorf("path %q: got %d %s, want 400 invalid path", dir, w.Code, w.Body.String())
		}
	}
	if _, err := os.Lstat(filepath.Join(parent, "evil")); !os.IsNotExist(err) {
		_ = os.Remove(filepath.Join(parent, "evil"))
		t.Fatal("escape created outside the exports root")
	}
}

// moveFile wires through registerFiles (#684 plus its rename comment): one
// regular file moves and may be renamed in the same call; both ends stay
// confined to the exports root and no existing entry is ever replaced.
func TestMoveFile(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXPORTS_DIR", root)
	t.Setenv("PASSWORD", "test-secret-12345678")
	auth := "Bearer test-secret-12345678"
	if err := os.MkdirAll(filepath.Join(root, "receipts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "statements", "2026", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "receipts", "scan.pdf"), []byte("pdf-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "statements", "2026", "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerFiles(mux)
	call := func(method, target string, withAuth bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, nil)
		if withAuth {
			req.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	move := func(path, to, name string) *httptest.ResponseRecorder {
		target := "/api/files/move?path=" + url.QueryEscape(path) + "&to=" + url.QueryEscape(to)
		if name != "" {
			target += "&name=" + url.QueryEscape(name)
		}
		return call(http.MethodPost, target, true)
	}

	// Auth and method gates match uploadFile.
	if w := call(http.MethodPost, "/api/files/move?path=receipts/scan.pdf&to=statements/2026", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("no-auth: %d %s", w.Code, w.Body.String())
	}
	if w := call(http.MethodGet, "/api/files/move?path=receipts/scan.pdf&to=statements/2026", true); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET: %d Allow=%q", w.Code, w.Body.String())
	}

	// Both ends confined (absolute, .., symlink out of root) and bad names.
	parent := filepath.Dir(root)
	if err := os.Symlink(parent, filepath.Join(root, "receipts", "out")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "../x", "/absolute", "receipts/../../x", "receipts/out"} {
		if w := move(path, "statements/2026", ""); w.Code != http.StatusBadRequest || !contains(w.Body.String(), "invalid path") {
			t.Errorf("source %q: got %d %s, want 400 invalid path", path, w.Code, w.Body.String())
		}
	}
	for _, to := range []string{"../x", "/absolute", "receipts/../../x", "receipts/out"} {
		if w := move("receipts/scan.pdf", to, ""); w.Code != http.StatusBadRequest || !contains(w.Body.String(), "invalid path") {
			t.Errorf("dest %q: got %d %s, want 400 invalid path", to, w.Code, w.Body.String())
		}
	}
	for _, name := range []string{"a/b", `a\b`, `evil"`, "evil\r\n", strings.Repeat("a", maxNameBytes+1)} {
		if w := move("receipts/scan.pdf", "statements/2026", name); w.Code != http.StatusBadRequest || !contains(w.Body.String(), "invalid_name") {
			t.Errorf("name %q: got %d %s, want 400 invalid_name", name, w.Code, w.Body.String())
		}
	}
	if w := call(http.MethodPost, "/api/files/move?path=receipts/scan.pdf&to=receipts&name=", true); w.Code != http.StatusBadRequest || !contains(w.Body.String(), "invalid_name") {
		t.Fatalf("blank name: got %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Lstat(filepath.Join(parent, "scan.pdf")); !os.IsNotExist(err) {
		_ = os.Remove(filepath.Join(parent, "scan.pdf"))
		t.Fatal("escape moved a file outside the exports root")
	}

	// Only regular files move: folders and symlinks refuse, missing source 404.
	if w := move("receipts", "statements/2026", ""); w.Code != http.StatusBadRequest || !contains(w.Body.String(), "not a file") {
		t.Fatalf("folder source: %d %s", w.Code, w.Body.String())
	}
	if w := move("missing.pdf", "statements/2026", ""); w.Code != http.StatusNotFound || !contains(w.Body.String(), "not found") {
		t.Fatalf("missing source: %d %s", w.Code, w.Body.String())
	}
	if err := os.Symlink(filepath.Join(root, "receipts", "scan.pdf"), filepath.Join(root, "receipts", "link.pdf")); err != nil {
		t.Fatal(err)
	}
	if w := move("receipts/link.pdf", "statements/2026", ""); w.Code != http.StatusBadRequest || !contains(w.Body.String(), "not a file") {
		t.Fatalf("symlink source: %d %s", w.Code, w.Body.String())
	}

	// Destination must exist and be a directory.
	for _, to := range []string{"no-such-dir", "statements/2026/keep.txt"} {
		if w := move("receipts/scan.pdf", to, ""); w.Code != http.StatusNotFound || !contains(w.Body.String(), "folder not found") {
			t.Errorf("dest %q: got %d %s, want 404 folder not found", to, w.Code, w.Body.String())
		}
	}

	// Same-target checks the full path: unchanged name refuses same_file,
	// a different name in the same folder is a valid rename.
	for _, target := range []struct{ to, name string }{
		{"receipts", ""}, {"receipts", "scan.pdf"}, {"receipts/", "scan.pdf"},
	} {
		if w := move("receipts/scan.pdf", target.to, target.name); w.Code != http.StatusBadRequest || !contains(w.Body.String(), "same_file") {
			t.Errorf("same target %v: got %d %s", target, w.Code, w.Body.String())
		}
	}
	w := move("receipts/scan.pdf", "receipts", "scan-2026.pdf")
	if w.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("rename body: %v (%s)", err, w.Body.String())
	}
	if out["name"] != "scan-2026.pdf" || out["from"] != "receipts/scan.pdf" || out["to"] != "receipts" || out["path"] != "receipts/scan-2026.pdf" {
		t.Fatalf("rename body: %v", out)
	}
	if w := move("receipts/scan-2026.pdf", "receipts", "scan.pdf"); w.Code != http.StatusOK {
		t.Fatalf("rename back: %d %s", w.Code, w.Body.String())
	}

	// A taken destination name (file or folder) is 409, never replaced.
	for _, name := range []string{"keep.txt", "sub"} {
		if w := move("receipts/scan.pdf", "statements/2026", name); w.Code != http.StatusConflict || !contains(w.Body.String(), "file_exists") {
			t.Errorf("collision %q: got %d %s", name, w.Code, w.Body.String())
		}
	}
	if kept, err := os.ReadFile(filepath.Join(root, "statements", "2026", "keep.txt")); err != nil || string(kept) != "keep" {
		t.Fatalf("existing file touched: %q %v", kept, err)
	}

	// Move round trip: 200 with from/to/path, listings and bytes follow.
	w = move("receipts/scan.pdf", "statements/2026", "")
	if w.Code != http.StatusOK {
		t.Fatalf("move: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("move body: %v (%s)", err, w.Body.String())
	}
	if out["name"] != "scan.pdf" || out["from"] != "receipts/scan.pdf" || out["to"] != "statements/2026" || out["path"] != "statements/2026/scan.pdf" {
		t.Fatalf("move body: %v", out)
	}
	if moved, err := os.ReadFile(filepath.Join(root, "statements", "2026", "scan.pdf")); err != nil || string(moved) != "pdf-bytes" {
		t.Fatalf("moved bytes: %q %v", moved, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "receipts", "scan.pdf")); !os.IsNotExist(err) {
		t.Fatal("source still exists after move")
	}
	w = call(http.MethodGet, "/api/files?path=receipts", true)
	if w.Code != http.StatusOK || contains(w.Body.String(), "scan.pdf") {
		t.Fatalf("source listing: %d %s", w.Code, w.Body.String())
	}
	w = call(http.MethodGet, "/api/files?path=statements/2026", true)
	if w.Code != http.StatusOK || !contains(w.Body.String(), "scan.pdf") || !contains(w.Body.String(), "keep.txt") {
		t.Fatalf("dest listing: %d %s", w.Code, w.Body.String())
	}

	// Move to root with a new name in the same call.
	w = move("statements/2026/scan.pdf", "", "final.pdf")
	if w.Code != http.StatusOK || !contains(w.Body.String(), `"to":"."`) || !contains(w.Body.String(), `"path":"final.pdf"`) {
		t.Fatalf("move to root: %d %s", w.Code, w.Body.String())
	}
	if data, err := os.ReadFile(filepath.Join(root, "final.pdf")); err != nil || string(data) != "pdf-bytes" {
		t.Fatalf("root target: %q %v", data, err)
	}
}

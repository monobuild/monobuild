package daemon

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monobuild/monobuild/api"
)

func problemCode(t *testing.T, resp *http.Response) (int, string) {
	t.Helper()
	return resp.StatusCode, decode[Problem](t, resp).Code
}

func TestUploadFileTooLarge(t *testing.T) {
	var uploadsDir string
	d := startDaemon(t, func(cfg *Config) { cfg.Uploads.MaxFileBytes = 10; uploadsDir = cfg.Uploads.Directory })
	big := strings.Repeat("x", 11)
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"big.bin": big})
	err := api.NewClient(d.socket).PutFile(hashOf(big), filepath.Join(dir, "big.bin")) // with Content-Length: refused before the body
	if problem, ok := errors.AsType[*Problem](err); !ok || problem.Code != "FILE_TOO_LARGE" {
		t.Fatalf("file over the limit: %v", err)
	}

	// without Content-Length the daemon stops reading at the limit
	req, _ := http.NewRequest(http.MethodPut, "http://daemon/v1/blobs/"+hashOf(big), io.MultiReader(strings.NewReader(big)))
	req.ContentLength = -1
	resp, err := d.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if status, code := problemCode(t, resp); status != http.StatusRequestEntityTooLarge || code != "FILE_TOO_LARGE" {
		t.Fatalf("chunked body over the limit: %d %s", status, code)
	}
	if entries, _ := os.ReadDir(filepath.Join(uploadsDir, "tmp")); len(entries) != 0 {
		t.Fatalf("a refused upload left %d temporary files", len(entries))
	}
}

func TestUploadsFull(t *testing.T) {
	d := startDaemon(t, func(cfg *Config) { cfg.Uploads.MaxBytes = 10 })
	resp := d.do(t, http.MethodPut, "/v1/blobs/"+hashOf("\"12345678\"\n"), "12345678") // d.do sends JSON: 11 bytes
	if status, code := problemCode(t, resp); status != http.StatusInsufficientStorage || code != "UPLOADS_FULL" {
		t.Fatalf("over uploads.maxBytes: %d %s", status, code)
	}
}

func TestUploadsSize(t *testing.T) {
	dir := t.TempDir()
	u, err := newUploads(dir, 30, 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.put(hashOf("12345678"), strings.NewReader("12345678")); err != nil {
		t.Fatal(err)
	}
	if _, err := u.put(hashOf("abc"), strings.NewReader("abc")); !errors.Is(err, errUploadsFull) {
		t.Fatalf("8 + 3 bytes over a limit of 10: %v", err)
	}
	if _, err := u.put(hashOf("other"), strings.NewReader("ab")); !errors.Is(err, errHashMismatch) {
		t.Fatalf("hash mismatch: %v", err)
	}
	if got := u.size.Load(); got != 8 {
		t.Fatalf("size %d after refused uploads, want 8", got)
	}
	reopened, err := newUploads(dir, 30, 10)
	if err != nil || reopened.size.Load() != 8 {
		t.Fatalf("size at start %d, %v; want 8", reopened.size.Load(), err)
	}
	if err := u.prune(time.Now().Add(48 * time.Hour)); err != nil { // no workspace uses the blob
		t.Fatal(err)
	}
	if got := u.size.Load(); got != 0 {
		t.Fatalf("size %d after prune, want 0", got)
	}
	if _, err := u.put(hashOf("abc"), strings.NewReader("abc")); err != nil {
		t.Fatalf("space must be free after prune: %v", err)
	}
}

func TestCreateRequestTooLarge(t *testing.T) {
	d := startDaemon(t, nil)
	defer func(limit int64) { maxRequestBytes = limit }(maxRequestBytes)
	maxRequestBytes = 1 << 10 // 32 MiB takes the decoder 40 s with -race
	body := append([]byte(`{"workspace":{"type":"upload","path":"/x","files":[`), bytes.Repeat([]byte(" "), int(maxRequestBytes))...)
	req, _ := http.NewRequest(http.MethodPost, "http://daemon/v1/builds", bytes.NewReader(body))
	req.Header.Set(ClientVersionHeader, "test")
	resp, err := d.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if status, code := problemCode(t, resp); status != http.StatusRequestEntityTooLarge || code != "REQUEST_TOO_LARGE" {
		t.Fatalf("%d %s", status, code)
	}
}

func TestLoadConfigUploadLimits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.json")
	if err := os.WriteFile(path, []byte(`{"uploads": {"maxFileBytes": -1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("negative maxFileBytes accepted")
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil || cfg.Uploads.MaxFileBytes != 100<<20 || cfg.Uploads.MaxBytes != 10<<30 {
		t.Fatalf("defaults %+v, %v", cfg.Uploads, err)
	}
}

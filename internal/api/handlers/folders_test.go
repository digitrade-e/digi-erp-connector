package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// DIG-1727: /api/folders/list keeps `folderPath` and `files` exactly as before
// and adds `fileDetails` (name, size in bytes, modified as RFC 3339 UTC), so the
// backend can tell a photo replaced under the same name from an unchanged one.
func TestListFolderFiles_FileDetails(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name string, body string, mod time.Time) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	// A non-UTC zone and a sub-second part: the wire shows UTC, whole seconds.
	zone := time.FixedZone("IST", 2*3600)
	write("02185.jpg", "abcde", time.Date(2026, 11, 30, 14, 5, 6, 700_000_000, zone))
	write("02185-1.jpg", "xy", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))

	h := NewListFolderFilesHandler([]string{dir})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/folders/list", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}

	var raw struct {
		Folders []map[string]json.RawMessage `json:"folders"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(raw.Folders) != 1 {
		t.Fatalf("folders = %d, want 1", len(raw.Folders))
	}
	f := raw.Folders[0]
	for _, key := range []string{"folderPath", "files", "fileDetails"} {
		if _, ok := f[key]; !ok {
			t.Errorf("missing key %q", key)
		}
	}
	if len(f) != 3 {
		t.Errorf("keys = %d, want exactly folderPath, files, fileDetails", len(f))
	}

	var files []string
	if err := json.Unmarshal(f["files"], &files); err != nil {
		t.Fatalf("files is no longer a list of names: %v", err)
	}
	if want := []string{"02185-1.jpg", "02185.jpg"}; len(files) != 2 || files[0] != want[0] || files[1] != want[1] {
		t.Errorf("files = %v, want %v (sorted, directories left out)", files, want)
	}

	var details []map[string]any
	if err := json.Unmarshal(f["fileDetails"], &details); err != nil {
		t.Fatalf("fileDetails: %v", err)
	}
	want := []map[string]any{
		{"name": "02185-1.jpg", "size": float64(2), "modified": "2026-01-02T03:04:05Z"},
		{"name": "02185.jpg", "size": float64(5), "modified": "2026-11-30T12:05:06Z"},
	}
	if len(details) != len(want) {
		t.Fatalf("fileDetails = %v, want %v", details, want)
	}
	for i := range want {
		if len(details[i]) != 3 {
			t.Errorf("fileDetails[%d] keys = %v, want name, size, modified", i, details[i])
		}
		for k, v := range want[i] {
			if details[i][k] != v {
				t.Errorf("fileDetails[%d].%s = %v, want %v", i, k, details[i][k], v)
			}
		}
	}
}

// An empty folder answers empty lists, never null: a caller iterates both.
func TestListFolderFiles_EmptyFolder(t *testing.T) {
	h := NewListFolderFilesHandler([]string{t.TempDir()})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/folders/list", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var body struct {
		Folders []map[string]json.RawMessage `json:"folders"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if got := string(body.Folders[0]["files"]); got != "[]" {
		t.Errorf("files = %s, want []", got)
	}
	if got := string(body.Folders[0]["fileDetails"]); got != "[]" {
		t.Errorf("fileDetails = %s, want []", got)
	}
}

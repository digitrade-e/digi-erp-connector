package dto

import "time"

// FolderFiles is one configured image folder in GET /api/folders/list.
//
// FileDetails (DIG-1727) is additive: the same files as Files, in the same
// order, each with its size and last-modified time, so a caller can tell a
// photo replaced under the same name from an unchanged one. A file whose
// details could not be read (removed between the listing and the stat) is in
// Files but not in FileDetails. Older callers read Files only and are
// unaffected; an older connector sends no fileDetails at all.
type FolderFiles struct {
	FolderPath  string       `json:"folderPath"`
	Files       []string     `json:"files"`
	FileDetails []FileDetail `json:"fileDetails"`
}

// FileDetail is one file's name, size in bytes and last-modified time
// (RFC 3339, UTC, whole seconds).
type FileDetail struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

// FormatModified renders a modification time the way FileDetail carries it.
func FormatModified(t time.Time) string {
	return t.UTC().Truncate(time.Second).Format(time.RFC3339)
}

type ListFoldersResponse struct {
	Folders []FolderFiles `json:"folders"`
}

type FileRequest struct {
	FolderPath string `json:"folderPath"`
	FileName   string `json:"fileName"`
}

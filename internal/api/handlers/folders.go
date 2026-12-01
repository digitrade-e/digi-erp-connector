package handlers

import (
	"net/http"

	"github.com/digitrade-e/digi-erp-connector/internal/api/dto"
	"github.com/digitrade-e/digi-erp-connector/internal/api/respond"
	"github.com/digitrade-e/digi-erp-connector/internal/files"
)

func NewListFolderFilesHandler(imageFolders []string) http.HandlerFunc {
	allowed, cfgErr := files.BuildAllowedFolders(imageFolders)
	return func(w http.ResponseWriter, r *http.Request) {
		if cfgErr != nil {
			respond.Error(w, http.StatusInternalServerError, "Folder configuration invalid", "FOLDER_CONFIG_INVALID", nil)
			return
		}

		folders := make([]dto.FolderFiles, 0, len(allowed))
		for _, item := range allowed {
			entries, err := files.ListFileEntries(item.Canonical)
			if err != nil {
				respond.Error(w, http.StatusInternalServerError, "Failed to list folder", "FOLDER_LIST_FAILED", map[string]any{
					"folderPath": item.Original,
				})
				return
			}
			names := make([]string, 0, len(entries))
			details := make([]dto.FileDetail, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name)
				if !e.HasInfo {
					continue
				}
				details = append(details, dto.FileDetail{
					Name:     e.Name,
					Size:     e.Size,
					Modified: dto.FormatModified(e.ModTime),
				})
			}
			folders = append(folders, dto.FolderFiles{
				FolderPath:  item.Original,
				Files:       names,
				FileDetails: details,
			})
		}

		respond.JSON(w, http.StatusOK, dto.ListFoldersResponse{Folders: folders})
	}
}

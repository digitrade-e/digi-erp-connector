//go:build windows

package provision

import (
	"errors"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/digitrade-e/digi-erp-connector/internal/erp/hasavshevet"
)

// hashavshevetKey is where Hashavshevet (32-bit) records its project and SQL
// Server; Masofon2.exe builds a BAT from the two values.
const hashavshevetKey = `SOFTWARE\WizSoft\Hashavsheva`

// HashavshevetProject reads Project and DatabaseInfo from the 32-bit view of
// HKLM\SOFTWARE\WizSoft\Hashavsheva (WOW6432Node). A missing key or value
// wraps registry.ErrNotExist.
func (winSystem) HashavshevetProject() (hasavshevet.MasofonBatProject, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, hashavshevetKey, registry.QUERY_VALUE|registry.WOW64_32KEY)
	if err != nil {
		return hasavshevet.MasofonBatProject{}, err
	}
	defer k.Close()
	project, _, err := k.GetStringValue("Project")
	if err != nil {
		return hasavshevet.MasofonBatProject{}, err
	}
	server, _, err := k.GetStringValue("DatabaseInfo")
	if err != nil {
		return hasavshevet.MasofonBatProject{}, err
	}
	return hasavshevet.MasofonBatProject{Project: project, DatabaseInfo: server}, nil
}

// ProcessRunning reports whether a process whose image file name is image
// (compared case-insensitively, e.g. Masofon2.exe) runs in any session: a
// Toolhelp snapshot, names only.
func (winSystem) ProcessRunning(image string) (bool, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), image) {
			return true, nil
		}
	}
	if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return false, nil
	}
	return false, err
}

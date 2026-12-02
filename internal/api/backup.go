package api

import (
	"errors"

	"github.com/heptau/zygos/internal/backup"
	"github.com/heptau/zygos/internal/platform"
)

// ChooseBackupFolder lets the user pick the folder for the daily backups of
// the database and makes the first copy at once. Without a folder nothing is
// backed up. If the dialog is dismissed nothing changes.
func (a *API) ChooseBackupFolder() (SettingsDTO, error) {
	if a.cfg.Backups == nil {
		return SettingsDTO{}, userError("unsupported", "automatic backups are not available")
	}
	path, bookmark, err := a.host.PickFolder("")
	if errors.Is(err, ErrCancelled) || errors.Is(err, platform.ErrCancelled) {
		return a.Settings()
	}
	if err != nil {
		return SettingsDTO{}, err
	}
	if err := backup.Folder(a.st).Set(ctx(), path, bookmark); err != nil {
		return SettingsDTO{}, fail(err)
	}
	if _, err := a.cfg.Backups.Once(ctx()); err != nil {
		return SettingsDTO{}, userError("folder_access", err.Error())
	}
	return a.Settings()
}

// ClearBackupFolder switches the automatic backup off (the copies stay in the folder).
func (a *API) ClearBackupFolder() (SettingsDTO, error) {
	if err := backup.Folder(a.st).Clear(ctx()); err != nil {
		return SettingsDTO{}, fail(err)
	}
	return a.Settings()
}

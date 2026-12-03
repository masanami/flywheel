package view

// UpdateResponse reports the running commit, available release and (if requested)
// the location of a verified binary staged outside the installed executable.
type UpdateResponse struct {
	Applied         bool   `json:"applied,omitempty"`
	AvailableCommit string `json:"available_commit"`
	AvailableTag    string `json:"available_tag"`
	BackupDir       string `json:"backup_dir,omitempty"`
	CurrentCommit   string `json:"current_commit"`
	// MigratedStores is true when a same-build update migrated old stores.
	MigratedStores  bool   `json:"migrated_stores,omitempty"`
	SameBuild       bool   `json:"same_build"`
	ServerRestarted bool   `json:"server_restarted,omitempty"`
	StagedBinary    string `json:"staged_binary,omitempty"`
	// Warnings are failures after the update that did not undo it (for example
	// a .flywheel/.gitignore the update could not add the missing lines to).
	Warnings []string `json:"warnings,omitempty"`
}

// UpdateForgetResponse reports the retired workspace's removed registration.
type UpdateForgetResponse struct {
	ForgottenWorkspace string `json:"forgotten_workspace"`
}

// MigrateResponse reports an explicit store migration (`flywheel migrate`).
// Backup is the pre-migration image; empty when nothing needed migrating.
type MigrateResponse struct {
	Backup      string `json:"backup"`
	FromVersion int    `json:"from_version"`
	// GitignoreAdded lists the lines added to .flywheel/.gitignore (empty when none).
	GitignoreAdded []string `json:"gitignore_added"`
	ToVersion      int      `json:"to_version"`
	Workspace      string   `json:"workspace"`
}

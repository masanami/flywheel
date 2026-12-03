package view

// UpdateResponse reports the running commit, available release and (if requested)
// the location of a verified binary staged outside the installed executable.
type UpdateResponse struct {
	Applied         bool   `json:"applied,omitempty"`
	AvailableCommit string `json:"available_commit"`
	AvailableTag    string `json:"available_tag"`
	BackupDir       string `json:"backup_dir,omitempty"`
	CurrentCommit   string `json:"current_commit"`
	SameBuild       bool   `json:"same_build"`
	ServerRestarted bool   `json:"server_restarted,omitempty"`
	StagedBinary    string `json:"staged_binary,omitempty"`
}

// UpdateForgetResponse reports the retired workspace's removed registration.
type UpdateForgetResponse struct {
	ForgottenWorkspace string `json:"forgotten_workspace"`
}

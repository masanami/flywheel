package view

// UpdateResponse reports the running commit, available release and (if requested)
// the location of a verified binary staged outside the installed executable.
type UpdateResponse struct {
	AvailableCommit string `json:"available_commit"`
	AvailableTag    string `json:"available_tag"`
	CurrentCommit   string `json:"current_commit"`
	SameBuild       bool   `json:"same_build"`
	StagedBinary    string `json:"staged_binary,omitempty"`
}

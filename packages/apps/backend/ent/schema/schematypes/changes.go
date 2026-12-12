package schematypes

// ChangedFileStatus is how a proposal revision changed a file.
type ChangedFileStatus string

const (
	ChangedFileAdded    ChangedFileStatus = "added"
	ChangedFileModified ChangedFileStatus = "modified"
	ChangedFileRemoved  ChangedFileStatus = "removed"
	ChangedFileRenamed  ChangedFileStatus = "renamed"
	ChangedFileOther    ChangedFileStatus = "other"
)

// ChangedFile is one file a proposal revision changes, by repository-relative path.
type ChangedFile struct {
	Path string `json:"path"`
	// PreviousPath is a renamed file's path before the rename.
	PreviousPath string            `json:"previous_path,omitempty"`
	Status       ChangedFileStatus `json:"status"`
	Additions    int               `json:"additions"`
	Deletions    int               `json:"deletions"`
}

// ChangedFilesSummary is the files a proposal revision changes, as its source listed them, without contents.
type ChangedFilesSummary struct {
	Files []ChangedFile `json:"files"`
	// TotalFiles is how many files the source reports changed, which can exceed Files.
	TotalFiles int `json:"total_files"`
	// Truncated is set when Files does not list every changed file.
	Truncated bool `json:"truncated"`
}

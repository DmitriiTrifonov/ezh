package agent

const (
	FileSaved    = "FILE_SAVED"
	DiffRejected = "DIFF_REJECTED"
)

// DiffRequest is Claude's openDiff proposal.
type DiffRequest struct {
	OldFilePath    string
	NewFilePath    string
	NewFileContent string
	TabName        string
	Owner          string
}

// ReviewHost connects the blocking Claude diff protocol to the editor UI.
type ReviewHost interface {
	OpenReview(DiffRequest) (<-chan string, error)
	CloseReview(tabName string) bool
	CloseAllReviews() int
	CloseReviewsForOwner(owner string) int
}

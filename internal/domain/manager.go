package domain

import "time"

// Batch kinds, states and file operations of the manager.
const (
	BatchRename    = "rename"
	BatchExport    = "export"
	BatchSubtitles = "subtitles"

	BatchPlanned = "planned"
	BatchRunning = "running"
	BatchDone    = "done"
	BatchFailed  = "failed"
	BatchUndoing = "undoing"
	BatchUndone  = "undone"

	OpMkdir = "mkdir"
	OpMove  = "move"
	OpWrite = "write"
	OpTrash = "trash"
	OpRmdir = "rmdir"

	OpPlanned = "planned"
	OpDone    = "done"
	OpSkipped = "skipped"
	OpFailed  = "failed"
	OpUndone  = "undone"
)

// Batch is a planned or applied set of changes to a library's folders.
type Batch struct {
	ID         string
	LibraryID  string
	Kind       string
	State      string
	CreatedBy  string
	Summary    string // JSON
	Error      string
	CreatedAt  time.Time
	FinishedAt *time.Time
}

// FileOp is one journaled step of a batch. Paths are absolute.
type FileOp struct {
	ID      string
	BatchID string
	Seq     int
	Op      string
	Src     string
	Dst     string
	Staged  string // write: file holding the content to write
	Backup  string // write: where a replaced file was put, for undo
	ItemID  string
	State   string
	Error   string
	DoneAt  *time.Time
}

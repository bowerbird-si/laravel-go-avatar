package avatar

import (
	"context"
	"errors"
	"io/fs"
	"os"
)

// hidePath returns err with what a filesystem error says about its path left
// out, so that a file name built from a name is not repeated in it. A local
// error keeps its message, with the path replaced; any other error keeps only
// its cause, which stays reachable with errors.Is and errors.As, and a short
// note when the cause is a common one. A disk can put a file's URL, with its
// name, into any error it returns.
func hidePath(err error) error {
	if err == nil {
		return nil
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		hidden := *pathErr
		hidden.Path = "<file>"
		return &hidden
	}
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		hidden := *linkErr
		hidden.Old, hidden.New = "<file>", "<file>"
		return &hidden
	}
	return &hiddenError{cause: err, note: causeNote(err)}
}

// hiddenError is an error whose text is left out, because it can carry a file
// name. Its cause stays reachable.
type hiddenError struct {
	cause error
	note  string
}

func (e *hiddenError) Error() string {
	if e.note == "" {
		return "avatar: the file operation failed; its cause is kept for errors.Is and errors.As"
	}
	return "avatar: the file operation failed: " + e.note
}

func (e *hiddenError) Unwrap() error { return e.cause }

// causeNote names a cause a caller can act on, without repeating the error's
// own text.
func causeNote(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "the file is not there"
	case errors.Is(err, fs.ErrPermission):
		return "permission was denied"
	case errors.Is(err, context.Canceled):
		return "the request was cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "it timed out"
	}
	return ""
}

package avatar

import (
	"context"
	"errors"
	"io/fs"
)

// hidePath returns err with its text left out and its cause kept. A disk
// error can carry a file's path, in its own message or in a nested one, so
// every error that comes from a file is shown as a fixed sentence with a
// short note for a common cause; the original stays reachable with errors.Is
// and errors.As.
func hidePath(err error) error {
	if err == nil {
		return nil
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
	case errors.Is(err, fs.ErrExist):
		return "the file is already there"
	case errors.Is(err, fs.ErrPermission):
		return "permission was denied"
	case errors.Is(err, context.Canceled):
		return "the request was cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "it timed out"
	}
	return ""
}

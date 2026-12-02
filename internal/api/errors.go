package api

import (
	"errors"
	"strings"

	"github.com/heptau/zygos/internal/store"
)

// Error is a failure the frontend can translate: its Error() text is
// "code: message", so JavaScript gets "scale_in_use: ..." and looks up
// error.<code> in the catalog, falling back to the message.
type Error struct {
	Code string
	Msg  string
}

func (e *Error) Error() string { return e.Code + ": " + e.Msg }

func userError(code, msg string) error { return &Error{Code: code, Msg: msg} }

// fail turns a store error into an *Error with a code the GUI knows.
func fail(err error) error {
	if err == nil {
		return nil
	}
	var ue *Error
	if errors.As(err, &ue) {
		return err
	}
	msg := err.Error()
	for _, p := range []string{"store: invalid value: ", "store: duplicate: ", "importer: ", "store: "} {
		msg = strings.TrimPrefix(msg, p)
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		return userError("not_found", msg)
	case errors.Is(err, store.ErrDuplicate):
		return userError("duplicate", msg)
	case errors.Is(err, store.ErrInvalid):
		return userError("invalid", msg)
	}
	return err
}

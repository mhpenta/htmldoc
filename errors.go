package htmldoc

import (
	"errors"
	"fmt"
)

var (
	ErrInvalidOptions = errors.New("invalid extraction options")
	ErrEmptyHTML      = errors.New("empty HTML")
	ErrInvalidUTF8    = errors.New("invalid UTF-8")
	ErrHTMLTooLarge   = errors.New("HTML exceeds input limit")
	ErrParse          = errors.New("cannot parse HTML")
	ErrScopeNotFound  = errors.New("scope not found")
	ErrTableTooLarge  = errors.New("table exceeds expansion limit")
	ErrOutputTooLarge = errors.New("output exceeds limit")
	ErrInvalidRange   = errors.New("invalid source range")
)

type TableLimitError struct {
	TableID TableID
	Reason  string
	Limit   int64
}

func (e *TableLimitError) Error() string {
	return fmt.Sprintf("%v: %v (%s limit %d)", ErrTableTooLarge, e.TableID, e.Reason, e.Limit)
}
func (*TableLimitError) Unwrap() error { return ErrTableTooLarge }

type OutputLimitError struct {
	Output string
	Limit  int64
}

func (e *OutputLimitError) Error() string {
	return fmt.Sprintf("%v: %s (limit %d)", ErrOutputTooLarge, e.Output, e.Limit)
}
func (*OutputLimitError) Unwrap() error { return ErrOutputTooLarge }

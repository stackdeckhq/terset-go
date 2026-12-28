package terset

// ErrorKind is the category of an Error.
type ErrorKind string

const (
	// ErrInvalidInput marks an input value or option that cannot be encoded.
	ErrInvalidInput ErrorKind = "invalid_input"
	// ErrSyntax marks invalid or noncanonical Terset or JSON text.
	ErrSyntax ErrorKind = "syntax"
	// ErrDepthLimit marks a value or document nested deeper than 500 levels.
	ErrDepthLimit ErrorKind = "depth_limit"
	// ErrInvalidColumn marks an invalid write-profile column or option.
	ErrInvalidColumn ErrorKind = "invalid_column"
	// ErrWriteProfile marks a write-profile answer that failed validation.
	ErrWriteProfile ErrorKind = "write_profile"
)

// Error is returned by the codec and write-profile functions. Use errors.As
// to read its Kind.
type Error struct {
	Kind    ErrorKind
	Message string
}

// Error returns the message.
func (e *Error) Error() string { return e.Message }

func newError(kind ErrorKind, message string) *Error {
	return &Error{Kind: kind, Message: message}
}

func syntaxError(message string) *Error { return newError(ErrSyntax, message) }
func inputError(message string) *Error  { return newError(ErrInvalidInput, message) }
func writeError(message string) *Error  { return newError(ErrWriteProfile, message) }
func columnError(message string) *Error { return newError(ErrInvalidColumn, message) }
func depthError() *Error                { return newError(ErrDepthLimit, "Maximum JSON depth is 500.") }

func isSyntax(err error) bool {
	e, ok := err.(*Error)
	return ok && e.Kind == ErrSyntax
}

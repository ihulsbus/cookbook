// Package invalid holds the error for catalog entries that cannot be saved
// as they are.
package invalid

// Error says what is wrong with an ingredient or unit. Handlers map it to
// 400 Bad Request.
type Error string

// Error implements the error interface.
func (e Error) Error() string { return string(e) }

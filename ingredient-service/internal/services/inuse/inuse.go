// Package inuse holds the error that ingredient and unit deletes return
// when recipes still reference the catalog entry.
package inuse

import "fmt"

// Error reports that a catalog entry (an ingredient or a unit) cannot be
// deleted because RecipeCount recipes still use it. Handlers map it to
// 409 Conflict.
type Error struct {
	// Entity is the kind of catalog entry, e.g. "ingredient" or "unit".
	Entity string
	// RecipeCount is the number of distinct recipes that reference it.
	RecipeCount int64
}

// Error implements the error interface.
func (e *Error) Error() string {
	return fmt.Sprintf("%s is used by %d recipe(s)", e.Entity, e.RecipeCount)
}

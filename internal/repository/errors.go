package repository

import "errors"

// ErrNotFound marks a repository operation that matched no row, so
// handlers can map it to 404 instead of a generic 500.
var ErrNotFound = errors.New("repository: not found")

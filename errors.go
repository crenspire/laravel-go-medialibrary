package medialibrary

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// ErrConversionMissing is returned when a conversion of a file is asked for
// before it has been generated, or for a conversion the file doesn't have.
var ErrConversionMissing = errors.New("medialibrary: the conversion hasn't been generated")

// FileTooLargeError is returned when a file is larger than its collection
// accepts. It answers with 422 Unprocessable Entity.
type FileTooLargeError struct {
	// Size is the file's size in bytes, or MaxFileSize+1 when it was cut
	// off while being read.
	Size int64
	// MaxFileSize is the largest size the collection accepts.
	MaxFileSize int64
}

func (e *FileTooLargeError) Error() string {
	return fmt.Sprintf("The file is larger than the %d bytes that may be uploaded.", e.MaxFileSize)
}

// StatusCode returns 422 Unprocessable Entity.
func (e *FileTooLargeError) StatusCode() int { return http.StatusUnprocessableEntity }

// FileUnacceptableError is returned when a collection doesn't accept a file's
// type. It answers with 422 Unprocessable Entity.
type FileUnacceptableError struct {
	// MimeType is the type detected from the file's bytes.
	MimeType string
	// Collection is the collection that refused the file.
	Collection string
	// Accepts lists the types the collection accepts.
	Accepts []string
}

func (e *FileUnacceptableError) Error() string {
	return fmt.Sprintf("The %s collection doesn't accept %s files, only %s.", e.Collection, e.MimeType, strings.Join(e.Accepts, ", "))
}

// StatusCode returns 422 Unprocessable Entity.
func (e *FileUnacceptableError) StatusCode() int { return http.StatusUnprocessableEntity }

// UnreachableURLError is returned when a file can't be downloaded from the URL
// given to [FromURL]. It answers with 422 Unprocessable Entity.
type UnreachableURLError struct {
	// URL is the address that was given.
	URL string
	// Err is why the download failed.
	Err error
}

func (e *UnreachableURLError) Error() string {
	return fmt.Sprintf("The file at %s can't be downloaded: %v", e.URL, e.Err)
}

// Unwrap returns the reason the download failed.
func (e *UnreachableURLError) Unwrap() error { return e.Err }

// StatusCode returns 422 Unprocessable Entity.
func (e *UnreachableURLError) StatusCode() int { return http.StatusUnprocessableEntity }

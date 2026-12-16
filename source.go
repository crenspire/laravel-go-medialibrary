package medialibrary

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/gabriel-vasile/mimetype"

	"go.laravel.com/httpclient"
	"go.laravel.com/web"
)

// Source is a file to add to a model with [Add]. Build one with [FromUpload],
// [FromReader], [FromPath], or [FromURL].
type Source interface {
	// open returns the file on the local filesystem, refusing one larger
	// than limit bytes.
	open(ctx context.Context, limit int64) (*localFile, error)
}

// localFile is a source's file on the local filesystem, ready to store.
type localFile struct {
	path     string
	name     string
	size     int64
	mimeType string
	// remove deletes a temporary copy, or does nothing.
	remove func()
}

// FromUpload adds a file uploaded in the current request. Add it before the
// handler returns, because Laravel deletes the upload's temporary file once
// the response finishes. The file's type is detected from its bytes, and its
// name defaults to the name the browser sent, made safe for storage.
func FromUpload(upload *web.Upload) Source {
	return uploadSource{upload}
}

type uploadSource struct{ upload *web.Upload }

func (s uploadSource) open(_ context.Context, limit int64) (*localFile, error) {
	if s.upload == nil {
		return nil, errors.New("medialibrary: FromUpload was given nil: check that the form has a file before adding it")
	}
	if s.upload.Size > limit {
		return nil, &FileTooLargeError{Size: s.upload.Size, MaxFileSize: limit}
	}

	return &localFile{
		path:     s.upload.Path(),
		name:     s.upload.Name,
		size:     s.upload.Size,
		mimeType: s.upload.ContentType(),
		remove:   func() {},
	}, nil
}

// FromReader adds the file that r reads, under name, such as report.pdf. The
// file is copied to a temporary file first, so r may be a stream of unknown
// length. If name has no extension, one matching the file's bytes is added.
func FromReader(r io.Reader, name string) Source {
	return readerSource{r: r, name: name}
}

type readerSource struct {
	r    io.Reader
	name string
}

func (s readerSource) open(_ context.Context, limit int64) (*localFile, error) {
	if s.r == nil {
		return nil, errors.New("medialibrary: FromReader was given a nil reader")
	}

	return spool(s.r, s.name, limit)
}

// FromPath adds the file at path on the local filesystem, such as a file a
// command generated. The file is copied to storage and left in place.
func FromPath(path string) Source {
	return pathSource{path}
}

type pathSource struct{ path string }

func (s pathSource) open(_ context.Context, limit int64) (*localFile, error) {
	info, err := os.Stat(s.path)
	if err != nil {
		return nil, fmt.Errorf("medialibrary: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("medialibrary: %s isn't a regular file", s.path)
	}
	if info.Size() > limit {
		return nil, &FileTooLargeError{Size: info.Size(), MaxFileSize: limit}
	}

	return &localFile{
		path:     s.path,
		name:     filepath.Base(s.path),
		size:     info.Size(),
		mimeType: detect(s.path),
		remove:   func() {},
	}, nil
}

// FromURL adds the file downloaded from link with the application's HTTP
// client, so httpclienttest fakes answer it in tests. Only http and https
// links are accepted. The file's name is the last segment of the link's
// path. Downloading a link that a user typed lets them make your server
// request any address it can reach, so check such links first.
func FromURL(link string) Source {
	return urlSource{link}
}

type urlSource struct{ link string }

func (s urlSource) open(ctx context.Context, limit int64) (*localFile, error) {
	parsed, err := url.Parse(s.link)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, &UnreachableURLError{URL: s.link, Err: errors.New("only http and https links can be downloaded")}
	}

	res, err := httpclient.EnsureSuccessful().Stream(ctx, http.MethodGet, s.link)
	if err != nil {
		return nil, &UnreachableURLError{URL: s.link, Err: err}
	}
	defer res.Body.Close()

	name := path.Base(parsed.Path)
	if name == "/" || name == "." {
		name = ""
	}

	return spool(res.Body, name, limit)
}

// spool copies r to a temporary file, refusing more than limit bytes.
func spool(r io.Reader, name string, limit int64) (*localFile, error) {
	file, err := os.CreateTemp("", "medialibrary-*")
	if err != nil {
		return nil, fmt.Errorf("medialibrary: creating a temporary file: %w", err)
	}
	remove := func() { _ = os.Remove(file.Name()) }

	size, err := io.Copy(file, io.LimitReader(r, limit+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		remove()

		return nil, fmt.Errorf("medialibrary: copying the file: %w", err)
	}
	if size > limit {
		remove()

		return nil, &FileTooLargeError{Size: size, MaxFileSize: limit}
	}

	detected, err := mimetype.DetectFile(file.Name())
	if err != nil {
		detected = mimetype.Lookup("application/octet-stream")
	}
	if path.Ext(name) == "" {
		name = strings.TrimSuffix(name, ".") + detected.Extension()
	}

	return &localFile{path: file.Name(), name: name, size: size, mimeType: baseType(detected.String()), remove: remove}, nil
}

// detect returns the type of the file at path, detected from its bytes.
func detect(path string) string {
	detected, err := mimetype.DetectFile(path)
	if err != nil {
		return "application/octet-stream"
	}

	return baseType(detected.String())
}

// baseType returns mimeType without parameters such as charset, in lower case.
func baseType(mimeType string) string {
	base, _, _ := strings.Cut(mimeType, ";")

	return strings.ToLower(strings.TrimSpace(base))
}

// sanitizeFileName makes name safe to store: it drops any directory, replaces
// characters that aren't safe in paths and URLs with dashes, and removes
// leading dots so the file isn't hidden.
func sanitizeFileName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.IsSpace(r) || strings.ContainsRune(`#/:*?"<>|%`, r) {
			return '-'
		}

		return r
	}, name)
	name = strings.TrimLeft(name, ".")
	if name == "" {
		return "file"
	}

	return name
}

// validPath reports whether p is a relative storage path without empty, .,
// or .. segments.
func validPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, `\`) {
		return false
	}
	for segment := range strings.SplitSeq(p, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}

	return true
}

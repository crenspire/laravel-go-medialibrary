package medialibrary

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/storage"
)

// Get returns the files in the collection named collection of the model m, in
// their order:
//
//	images, err := medialibrary.Get(r, &product, "images")
func Get[M any](ctx context.Context, m *M, collection string) ([]Media, error) {
	return query(m).WhereEq("collection_name", collection).Get(ctx)
}

// All returns every file of the model m, in every collection, ordered by
// collection and then by their order in it.
func All[M any](ctx context.Context, m *M) ([]Media, error) {
	return model.Query[Media]().
		WhereEq("model_type", model.MorphName[M]()).
		WhereEq("model_id", model.Keys([]M{*m})[0]).
		OrderBy("collection_name").
		OrderBy("order_column").
		OrderBy("id").
		Get(ctx)
}

// First returns the first file in the collection named collection of the model
// m. If the collection is empty, First returns a *db.NotFoundError, which
// db.IsNotFound recognizes and which answers with 404 Not Found:
//
//	avatar, err := medialibrary.First(r, &user, "avatar")
//	if db.IsNotFound(err) {
//		// Show a placeholder...
//	}
func First[M any](ctx context.Context, m *M, collection string) (Media, error) {
	return query(m).WhereEq("collection_name", collection).First(ctx)
}

// Find returns the media item whose ID is id.
func Find(ctx context.Context, id int64) (Media, error) {
	return model.Find[Media](ctx, id)
}

// query returns a query of m's media in their order.
func query[M any](m *M) *model.Builder[Media] {
	return ofModel(model.MorphName[M](), model.Keys([]M{*m})[0]).OrderBy("order_column").OrderBy("id")
}

// URL returns the public URL of m's file, or of its conversion when a
// conversion name is given:
//
//	link, err := medialibrary.URL(r, media)
//	thumb, err := medialibrary.URL(r, media, "thumb")
//
// The disk must have public URLs, such as the public disk or an S3 bucket;
// otherwise URL returns an error matching errors.ErrUnsupported, and
// [TemporaryURL] or a handler that returns web.DiskFile serves the file. A
// conversion that hasn't been generated yet returns [ErrConversionMissing].
func URL(ctx context.Context, m Media, conversion ...string) (string, error) {
	disk, file, err := From(ctx).locate(m, conversion)
	if err != nil {
		return "", err
	}

	return storage.Use(disk).URL(ctx, file)
}

// TemporaryURL returns a URL to m's file, or to its conversion when a
// conversion name is given, that works until lifetime passes. A local disk
// needs a Mount to have temporary URLs; one without returns an error matching
// errors.ErrUnsupported. S3 and Laravel Cloud disks always have them.
func TemporaryURL(ctx context.Context, m Media, lifetime time.Duration, conversion ...string) (string, error) {
	disk, file, err := From(ctx).locate(m, conversion)
	if err != nil {
		return "", err
	}

	return storage.Use(disk).TemporaryURL(ctx, file, lifetime)
}

// Path returns the path of m's file on its disk, or of its conversion when a
// conversion name is given, such as 12/photo.jpg or
// 12/conversions/photo-thumb.jpg. It's relative to the disk's root, for use
// with the storage package and web.DiskFile:
//
//	file, err := medialibrary.Path(r, media)
//	return web.DiskFile(storage.From(r).Disk(media.Disk), file)
func Path(ctx context.Context, m Media, conversion ...string) (string, error) {
	_, file, err := From(ctx).locate(m, conversion)

	return file, err
}

// Open opens m's file, or its conversion when a conversion name is given, for
// reading. Close the file when you're done.
func Open(ctx context.Context, m Media, conversion ...string) (*storage.File, error) {
	disk, file, err := From(ctx).locate(m, conversion)
	if err != nil {
		return nil, err
	}

	return storage.Use(disk).ReadStream(ctx, file)
}

// locate returns the disk and path of m's file, or of its conversion named in
// conversion.
func (l *Library) locate(m Media, conversion []string) (disk, file string, err error) {
	switch len(conversion) {
	case 0:
		return m.Disk, l.path(m, ""), nil
	case 1:
		if !m.HasConversion(conversion[0]) {
			return "", "", fmt.Errorf("%w: %s has no %s conversion", ErrConversionMissing, m.FileName, conversion[0])
		}

		return m.ConversionsDisk, l.path(m, conversion[0]), nil
	}

	return "", "", errors.New("medialibrary: give at most one conversion name")
}

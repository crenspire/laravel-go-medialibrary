package medialibrary

import (
	"context"
	"errors"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/storage"
)

// Delete deletes m's row from the media table, then its file and its
// conversions from their disks.
func Delete(ctx context.Context, m Media) error {
	return From(ctx).delete(ctx, m)
}

// ClearCollection deletes every file in the collection named collection of the
// model m, and returns how many it deleted.
func ClearCollection[M any](ctx context.Context, m *M, collection string) (int, error) {
	files, err := Get(ctx, m, collection)
	if err != nil {
		return 0, err
	}

	return From(ctx).deleteAll(ctx, files)
}

// Forget deletes every file of the model m, in every collection, and returns
// how many it deleted. Call it when you delete the model, for example from a
// model.Deleted listener:
//
//	_, err := medialibrary.Forget(ctx, &product)
func Forget[M any](ctx context.Context, m *M) (int, error) {
	files, err := All(ctx, m)
	if err != nil {
		return 0, err
	}

	return From(ctx).deleteAll(ctx, files)
}

// deleteAll deletes each of files and returns how many it deleted.
func (l *Library) deleteAll(ctx context.Context, files []Media) (int, error) {
	for i, m := range files {
		if err := l.delete(ctx, m); err != nil {
			return i, err
		}
	}

	return len(files), nil
}

// delete removes m's row, then the directory holding its file and
// conversions on each of its disks. A row that's already gone isn't an error,
// so deleting twice is safe.
func (l *Library) delete(ctx context.Context, m Media) error {
	if err := model.Delete(ctx, &m); err != nil && !db.IsNotFound(err) {
		return err
	}

	directory := l.directory(m)
	err := storage.Use(m.Disk).DeleteDirectory(ctx, directory)
	if m.ConversionsDisk != "" && m.ConversionsDisk != m.Disk {
		err = errors.Join(err, storage.Use(m.ConversionsDisk).DeleteDirectory(ctx, directory))
	}

	return err
}

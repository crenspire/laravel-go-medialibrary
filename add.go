package medialibrary

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/storage"
	"go.laravel.com/str"
)

// PendingMedia is a file on its way to a model's collection. Start one with
// [Add], choose its options, and store it with [PendingMedia.Save].
type PendingMedia struct {
	ctx        context.Context
	modelType  string
	key        any
	source     Source
	collection string
	name       string
	fileName   string
	properties map[string]any
	disk       string
	err        error
}

// Add starts adding the file src to the model m, which must have been saved.
// Choose a collection and other options, then call Save:
//
//	media, err := medialibrary.Add(r, &product, medialibrary.FromUpload(form.Photo)).
//		ToCollection("images").
//		UsingName("Front view").
//		WithCustomProperties(map[string]any{"alt": "The product from the front"}).
//		Save()
//
// The file is stored at <media id>/<file name> on the collection's disk.
func Add[M any](ctx context.Context, m *M, src Source) *PendingMedia {
	pending := &PendingMedia{ctx: ctx, modelType: model.MorphName[M](), source: src, collection: DefaultCollection}
	if m == nil {
		pending.err = errors.New("medialibrary: Add was given a nil model")

		return pending
	}
	pending.key = model.Keys([]M{*m})[0]
	if isZeroKey(pending.key) {
		pending.err = fmt.Errorf("medialibrary: the %s has no ID yet: create it before adding files to it", pending.modelType)
	}

	return pending
}

// ToCollection adds the file to the collection named name rather than
// "default".
func (p *PendingMedia) ToCollection(name string) *PendingMedia {
	p.collection = name

	return p
}

// UsingName sets the file's human-readable name, which is otherwise its file
// name without the extension.
func (p *PendingMedia) UsingName(name string) *PendingMedia {
	p.name = name

	return p
}

// UsingFileName sets the name the file is stored under, which is otherwise
// the source's name made safe for storage. It is made safe too.
func (p *PendingMedia) UsingFileName(fileName string) *PendingMedia {
	p.fileName = fileName

	return p
}

// WithCustomProperties stores properties with the file, such as alt text,
// adding to any that an earlier call gave.
func (p *PendingMedia) WithCustomProperties(properties map[string]any) *PendingMedia {
	if p.properties == nil {
		p.properties = map[string]any{}
	}
	maps.Copy(p.properties, properties)

	return p
}

// OnDisk stores the file on the disk named disk rather than the collection's
// or Config.Disk.
func (p *PendingMedia) OnDisk(disk string) *PendingMedia {
	p.disk = disk

	return p
}

// Save checks the file against its collection's rules, stores it, records it
// in the media table, and generates or queues its conversions. In a
// single-file collection, or one with OnlyKeepLatest, it then deletes the
// files that no longer fit. A file the collection refuses returns a
// [*FileTooLargeError] or [*FileUnacceptableError].
func (p *PendingMedia) Save() (Media, error) {
	if p.err != nil {
		return Media{}, p.err
	}
	if p.source == nil {
		return Media{}, errors.New("medialibrary: Add was given a nil Source")
	}
	if p.collection == "" {
		return Media{}, errors.New("medialibrary: ToCollection was given an empty name")
	}
	ctx := p.ctx
	l := From(ctx)
	collection := l.cfg.collection(p.modelType, p.collection)
	disk, conversionsDisk := l.cfg.disks(collection)
	if p.disk != "" {
		if !l.disks[p.disk] {
			return Media{}, fmt.Errorf("medialibrary: OnDisk names the disk %q, which isn't in config.Filesystems.Disks", p.disk)
		}
		disk = p.disk
		if collection.ConversionsDisk == "" && l.cfg.ConversionsDisk == "" {
			conversionsDisk = p.disk
		}
	}

	limit := l.cfg.maxFileSize(collection)
	file, err := p.source.open(ctx, limit)
	if err != nil {
		return Media{}, err
	}
	defer file.remove()
	if file.size > limit {
		return Media{}, &FileTooLargeError{Size: file.size, MaxFileSize: limit}
	}
	if !collection.accepts(file.mimeType) {
		return Media{}, &FileUnacceptableError{MimeType: file.mimeType, Collection: collection.Name, Accepts: collection.AcceptsMimeTypes}
	}

	fileName := sanitizeFileName(p.fileName)
	if p.fileName == "" {
		fileName = sanitizeFileName(file.name)
	}
	name := p.name
	if name == "" {
		name = strings.TrimSuffix(fileName, path.Ext(fileName))
	}
	properties := p.properties
	if properties == nil {
		properties = map[string]any{}
	}

	order, err := nextOrder(ctx, p.modelType, p.key, p.collection)
	if err != nil {
		return Media{}, err
	}
	m := Media{
		UUID:                 str.UUID7(),
		ModelType:            p.modelType,
		ModelID:              KeyOf(p.key),
		CollectionName:       p.collection,
		Name:                 name,
		FileName:             fileName,
		MimeType:             file.mimeType,
		Disk:                 disk,
		ConversionsDisk:      conversionsDisk,
		Size:                 file.size,
		Manipulations:        db.NewJSON(map[string]any{}),
		CustomProperties:     db.NewJSON(properties),
		GeneratedConversions: db.NewJSON(map[string]bool{}),
		OrderColumn:          &order,
	}
	if err := model.Create(ctx, &m); err != nil {
		return Media{}, err
	}
	if err := l.store(ctx, m, file.path); err != nil {
		_ = model.Delete(ctx, &m)

		return Media{}, err
	}

	if limit := collection.limit(); limit > 0 {
		if err := l.keepLatest(ctx, p.modelType, p.key, p.collection, limit); err != nil {
			return m, err
		}
	}
	if err := l.convert(ctx, &m); err != nil {
		return m, err
	}

	return m, nil
}

// store writes the file at local to m's path on m's disk.
func (l *Library) store(ctx context.Context, m Media, local string) error {
	file, err := os.Open(local)
	if err != nil {
		return fmt.Errorf("medialibrary: %w", err)
	}
	defer file.Close()

	return storage.Use(m.Disk).WriteStream(ctx, l.path(m, ""), file)
}

// nextOrder returns the order_column of a new file in a model's collection,
// one more than the highest the collection holds.
func nextOrder(ctx context.Context, modelType string, key any, collection string) (int64, error) {
	highest, err := ofModel(modelType, key).
		WhereEq("collection_name", collection).
		Max[*int64](ctx, "order_column")
	if err != nil || highest == nil {
		return 1, err
	}

	return *highest + 1, nil
}

// keepLatest deletes the oldest files of a model's collection beyond limit.
func (l *Library) keepLatest(ctx context.Context, modelType string, key any, collection string, limit int) error {
	files, err := ofModel(modelType, key).
		WhereEq("collection_name", collection).
		OrderByDesc("order_column").
		OrderByDesc("id").
		Get(ctx)
	if err != nil || len(files) <= limit {
		return err
	}
	for _, m := range files[limit:] {
		if err := l.delete(ctx, m); err != nil {
			return err
		}
	}

	return nil
}

// ofModel returns a query of the media of the model with type modelType and
// primary key key.
func ofModel(modelType string, key any) *model.Builder[Media] {
	return model.Query[Media]().WhereEq("model_type", modelType).WhereEq("model_id", key)
}

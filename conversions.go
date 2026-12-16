package medialibrary

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"maps"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/storage"
)

// PerformConversions is the queued job that generates the conversions of a
// media item. Save queues it when Config.QueueConversions is on, and
// medialibrary:regenerate runs it in place.
type PerformConversions struct {
	// MediaID is the ID of the media item.
	MediaID int64
	// Conversions names the conversions to generate, or every conversion that
	// applies to the item when empty.
	Conversions []string `json:",omitempty"`
}

// JobName keeps the job's name stable in queued payloads.
func (PerformConversions) JobName() string { return "medialibrary.perform_conversions" }

// Handle generates the conversions. A media item that has been deleted since
// the job was queued is skipped.
func (j PerformConversions) Handle(ctx context.Context) error {
	m, err := model.Find[Media](ctx, j.MediaID)
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}

	return From(ctx).perform(ctx, &m, j.Conversions)
}

// convert generates the conversions of a newly added m: the non-queued ones
// now, and the rest now or on the queue, as Config.QueueConversions says.
func (l *Library) convert(ctx context.Context, m *Media) error {
	if !m.IsImage() {
		return nil
	}
	var now, later []string
	for _, c := range l.cfg.conversions(m.ModelType, m.CollectionName) {
		if c.NonQueued || !l.cfg.QueueConversions {
			now = append(now, c.Name)
		} else {
			later = append(later, c.Name)
		}
	}

	if len(now) > 0 {
		if err := l.perform(ctx, m, now); err != nil {
			return err
		}
	}
	if len(later) == 0 {
		return nil
	}
	job := PerformConversions{MediaID: m.ID, Conversions: later}
	if l.cfg.Queue != "" {
		_, err := queue.OnQueue(l.cfg.Queue).Dispatch(ctx, job)

		return err
	}
	_, err := queue.Dispatch(ctx, job)

	return err
}

// perform generates m's conversions named in names, or every conversion that
// applies to m when names is empty, stores them on m's conversions disk, and
// records them in generated_conversions. Files that aren't JPEG, PNG, or GIF
// images have no conversions.
func (l *Library) perform(ctx context.Context, m *Media, names []string) error {
	var conversions []Conversion
	for _, c := range l.cfg.conversions(m.ModelType, m.CollectionName) {
		if len(names) == 0 || slices.Contains(names, c.Name) {
			conversions = append(conversions, c)
		}
	}
	if len(conversions) == 0 || !m.IsImage() {
		return nil
	}

	src, err := l.decode(ctx, *m)
	if err != nil {
		return err
	}

	generated := maps.Clone(m.GeneratedConversions.V)
	if generated == nil {
		generated = map[string]bool{}
	}
	disk := storage.Use(m.ConversionsDisk)
	for _, c := range conversions {
		format := outputFormat(c, m.MimeType)
		var encoded bytes.Buffer
		if err := encode(&encoded, resize(src, c), format, c.Quality); err != nil {
			return fmt.Errorf("medialibrary: generating the %s conversion of media %d: %w", c.Name, m.ID, err)
		}
		if err := disk.Put(ctx, l.path(*m, c.Name), encoded.Bytes()); err != nil {
			return err
		}
		generated[c.Name] = true
	}

	return model.Update(ctx, m, db.Values{"generated_conversions": db.NewJSON(generated)})
}

// maxPixels is the largest image, in pixels, that conversions decode, so a
// small file that claims enormous dimensions can't exhaust memory.
const maxPixels = 50_000_000

// decode reads and decodes m's image.
func (l *Library) decode(ctx context.Context, m Media) (image.Image, error) {
	file, err := storage.Use(m.Disk).ReadStream(ctx, l.path(m, ""))
	if err != nil {
		return nil, err
	}
	defer file.Close()

	cfg, _, err := image.DecodeConfig(file)
	if err != nil {
		return nil, fmt.Errorf("medialibrary: media %d isn't a readable image: %w", m.ID, err)
	}
	if cfg.Width*cfg.Height > maxPixels {
		return nil, fmt.Errorf("medialibrary: media %d is %dx%d pixels, more than conversions decode", m.ID, cfg.Width, cfg.Height)
	}
	if _, err := file.Seek(0, 0); err != nil {
		return nil, err
	}
	src, _, err := image.Decode(file)
	if err != nil {
		return nil, fmt.Errorf("medialibrary: media %d isn't a readable image: %w", m.ID, err)
	}
	if src.Bounds().Empty() {
		return nil, errors.New("medialibrary: the image is empty")
	}

	return src, nil
}

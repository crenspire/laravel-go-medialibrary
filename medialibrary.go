// Package medialibrary attaches files to the models of a Laravel Go
// application, in the manner of spatie/laravel-medialibrary.
//
// Files are stored on the application's storage disks and recorded in a media
// table that points at the model they belong to, so any model can have files
// without a column of its own:
//
//	media, err := medialibrary.Add(r, &product, medialibrary.FromUpload(form.Photo)).
//		ToCollection("images").
//		Save()
//
//	images, err := medialibrary.Get(r, &product, "images")
//	link, err := medialibrary.URL(r, images[0], "thumb")
//
// Install it by listing it in laravel.Options.Packages:
//
//	Packages: []laravel.Package{medialibrary.New()},
package medialibrary

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"github.com/crenspire/laravel-go-medialibrary/migrations"
)

// Key types for the media table's model_id column. Pick the one that matches
// the primary keys of the models you attach files to.
const (
	// KeyInt stores model keys in a big integer column, for int64 IDs.
	KeyInt = "int"
	// KeyUUID stores model keys in a UUID column, for uuid.UUID IDs.
	KeyUUID = "uuid"
	// KeyString stores model keys in a string column, for ULIDs and other
	// string IDs.
	KeyString = "string"
)

// DefaultCollection is the collection that files go to when
// [PendingMedia.ToCollection] isn't called.
const DefaultCollection = "default"

// Config is the package's settings.
type Config struct {
	// Disk names the storage disk that holds files. MEDIA_DISK sets it, and
	// it is the application's default disk (FILESYSTEM_DISK) unless set.
	Disk string
	// ConversionsDisk names the storage disk that holds generated
	// conversions. MEDIA_CONVERSIONS_DISK sets it, and it is the disk that
	// holds each original file unless set.
	ConversionsDisk string
	// Prefix is a directory on the disks that holds every media directory,
	// such as media. MEDIA_PREFIX sets it, and files are stored at the
	// disk's root unless set. medialibrary:clean looks only inside it.
	Prefix string
	// MaxFileSize is the largest file, in bytes, that may be added.
	// MEDIA_MAX_FILE_SIZE sets it, and it is 10 MiB unless set. A
	// collection's MaxFileSize overrides it.
	MaxFileSize int64
	// QueueConversions generates conversions in a queued job rather than
	// while the file is added. MEDIA_QUEUE_CONVERSIONS sets it, and it is on
	// unless set. A conversion with NonQueued set is always generated while
	// the file is added.
	QueueConversions bool
	// Queue names the queue that conversion jobs are pushed to. MEDIA_QUEUE
	// sets it, and jobs go to the connection's default queue unless set.
	Queue string
	// KeyType is the column type of the media table's model_id: KeyInt,
	// KeyUUID, or KeyString. MEDIA_KEY_TYPE sets it, and it is KeyInt
	// unless set. Changing it after the migrations have run needs a migration
	// of your own.
	KeyType string
	// Models holds the collections and conversions of each model type, by
	// the model's morph name. Fill it with [Define].
	Models map[string]ModelMedia
}

// Library is the package. Install it with laravel.Options.Packages.
type Library struct {
	configure []func(cfg *Config)
	cfg       Config
	// disks are the names of the application's disks.
	disks map[string]bool
}

// New returns the package. Each configure function changes the settings that
// the package read from the environment:
//
//	medialibrary.New(func(cfg *medialibrary.Config) {
//		medialibrary.Define[models.Product](cfg, medialibrary.ModelMedia{
//			Collections: []medialibrary.Collection{
//				{Name: "images", AcceptsMimeTypes: []string{"image/*"}},
//			},
//			Conversions: []medialibrary.Conversion{
//				{Name: "thumb", Width: 300, Height: 300, Fit: medialibrary.FitCrop},
//			},
//		})
//	})
func New(configure ...func(cfg *Config)) *Library {
	return &Library{configure: configure}
}

// Register installs the package in an application.
func (l *Library) Register(app *laravel.Registrar) error {
	env := app.Env()
	filesystems := app.Config().Filesystems
	cfg := Config{
		Disk:             env.String("MEDIA_DISK", filesystems.Default),
		ConversionsDisk:  env.String("MEDIA_CONVERSIONS_DISK", ""),
		Prefix:           env.String("MEDIA_PREFIX", ""),
		MaxFileSize:      int64(env.Int("MEDIA_MAX_FILE_SIZE", 10<<20)),
		QueueConversions: env.Bool("MEDIA_QUEUE_CONVERSIONS", true),
		Queue:            env.String("MEDIA_QUEUE", ""),
		KeyType:          env.String("MEDIA_KEY_TYPE", KeyInt),
		Models:           map[string]ModelMedia{},
	}
	for _, change := range l.configure {
		change(&cfg)
	}
	cfg.Prefix = strings.Trim(cfg.Prefix, "/")

	if err := check(cfg, filesystems); err != nil {
		return err
	}
	l.cfg = cfg
	l.disks = map[string]bool{}
	for name := range filesystems.Disks {
		l.disks[name] = true
	}

	app.Services(l)
	app.Migrations(migrations.For(cfg.KeyType)...)
	app.Jobs(PerformConversions{})
	app.Commands(&RegenerateCommand{}, &CleanCommand{})

	return nil
}

// Config returns the settings the package registered with.
func (l *Library) Config() Config {
	return l.cfg
}

// From returns the Library that ctx's application installed. It panics if the
// application didn't list the package in laravel.Options.Packages.
func From(ctx context.Context) *Library {
	return laravel.ServicesOf[*Library](ctx)
}

// check returns the problems with cfg, so a mistake stops the application
// at startup rather than on the first upload.
func check(cfg Config, filesystems config.Filesystems) error {
	var problems []error
	disk := func(setting, name string) {
		if _, ok := filesystems.Disks[name]; !ok {
			problems = append(problems, fmt.Errorf("medialibrary: %s names the disk %q, which isn't in config.Filesystems.Disks", setting, name))
		}
	}

	if !slices.Contains([]string{KeyInt, KeyUUID, KeyString}, cfg.KeyType) {
		problems = append(problems, fmt.Errorf("medialibrary: the key type %q isn't one of int, uuid, or string: set MEDIA_KEY_TYPE to the type of your models' IDs", cfg.KeyType))
	}
	disk("MEDIA_DISK", cfg.Disk)
	if cfg.ConversionsDisk != "" {
		disk("MEDIA_CONVERSIONS_DISK", cfg.ConversionsDisk)
	}
	if cfg.MaxFileSize <= 0 {
		problems = append(problems, fmt.Errorf("medialibrary: MEDIA_MAX_FILE_SIZE is %d, but it's a number of bytes above zero", cfg.MaxFileSize))
	}
	if cfg.Prefix != "" && !validPath(cfg.Prefix) {
		problems = append(problems, fmt.Errorf("medialibrary: MEDIA_PREFIX is %q, which isn't a relative storage path", cfg.Prefix))
	}

	for _, typ := range sortedKeys(cfg.Models) {
		problems = append(problems, cfg.Models[typ].check(typ, disk)...)
	}

	return errors.Join(problems...)
}

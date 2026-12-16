package medialibrary

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/model"
)

// ModelMedia describes the collections and conversions of one model type.
// Register it with [Define].
type ModelMedia struct {
	// Collections are the model's named groups of files. A file may be added
	// to a collection that isn't listed, which then has no rules of its own.
	Collections []Collection
	// Conversions are the resized images generated from the model's image
	// files.
	Conversions []Conversion
}

// Collection is a named group of a model's files, such as images or avatar.
type Collection struct {
	// Name identifies the collection, such as images.
	Name string
	// SingleFile keeps only the newest file: adding a file deletes the
	// collection's other files.
	SingleFile bool
	// OnlyKeepLatest keeps only the newest n files when n is above zero:
	// adding a file deletes the oldest beyond n.
	OnlyKeepLatest int
	// AcceptsMimeTypes lists the MIME types the collection accepts, such as
	// image/png, or image/* for every image type. Every type is accepted when
	// it is empty. The type is detected from the file's bytes.
	AcceptsMimeTypes []string
	// MaxFileSize is the largest file, in bytes, that the collection accepts,
	// overriding Config.MaxFileSize when above zero.
	MaxFileSize int64
	// Disk names the storage disk for the collection's files, overriding
	// Config.Disk when set.
	Disk string
	// ConversionsDisk names the storage disk for the conversions of the
	// collection's files, overriding Config.ConversionsDisk when set.
	ConversionsDisk string
}

// Fit chooses how a [Conversion] fits an image into its width and height.
type Fit string

const (
	// FitContain scales the image down to fit inside the width and height,
	// keeping its aspect ratio. It never enlarges the image.
	FitContain Fit = "contain"
	// FitCrop scales the image to cover the width and height, then crops it
	// around its center to exactly that size.
	FitCrop Fit = "crop"
)

// Conversion generates a resized copy of each image file, such as a
// thumbnail. Conversions are generated for JPEG, PNG, and GIF files; other
// files are stored without them.
type Conversion struct {
	// Name identifies the conversion, such as thumb. It may hold letters,
	// digits, dashes, and underscores.
	Name string
	// Width and Height are the size in pixels to fit the image into. With
	// FitContain, either may be zero to scale by the other alone.
	Width, Height int
	// Fit chooses how the image fits the size: FitContain (the default) or
	// FitCrop.
	Fit Fit
	// Format is the generated file's format: jpg or png. When empty, a PNG
	// or GIF becomes a png and a JPEG stays a jpg.
	Format string
	// Quality is the JPEG quality from 1 to 100, and 85 when zero.
	Quality int
	// Collections lists the collections whose files the conversion applies
	// to. It applies to every collection when empty.
	Collections []string
	// NonQueued generates the conversion while the file is added, even when
	// Config.QueueConversions is on.
	NonQueued bool
}

// Define sets the collections and conversions of model type M, replacing any
// that an earlier call set. Call it in the configure function passed to
// [New]:
//
//	medialibrary.New(func(cfg *medialibrary.Config) {
//		medialibrary.Define[models.User](cfg, medialibrary.ModelMedia{
//			Collections: []medialibrary.Collection{{Name: "avatar", SingleFile: true}},
//		})
//	})
func Define[M any](cfg *Config, media ModelMedia) {
	if cfg.Models == nil {
		cfg.Models = map[string]ModelMedia{}
	}
	cfg.Models[model.MorphName[M]()] = media
}

// collection returns the collection named name of model type typ, or a
// collection without rules when the model doesn't define it.
func (cfg Config) collection(typ, name string) Collection {
	collections := cfg.Models[typ].Collections
	if i := slices.IndexFunc(collections, func(c Collection) bool { return c.Name == name }); i >= 0 {
		return collections[i]
	}

	return Collection{Name: name}
}

// conversions returns the conversions of model type typ that apply to the
// collection named name.
func (cfg Config) conversions(typ, collection string) []Conversion {
	var applying []Conversion
	for _, conversion := range cfg.Models[typ].Conversions {
		if len(conversion.Collections) == 0 || slices.Contains(conversion.Collections, collection) {
			applying = append(applying, conversion)
		}
	}

	return applying
}

// disks returns the disks of a file added to the collection c.
func (cfg Config) disks(c Collection) (disk, conversions string) {
	disk = cmp.Or(c.Disk, cfg.Disk)

	return disk, cmp.Or(c.ConversionsDisk, cfg.ConversionsDisk, disk)
}

// maxFileSize returns the largest file the collection c accepts.
func (cfg Config) maxFileSize(c Collection) int64 {
	if c.MaxFileSize > 0 {
		return c.MaxFileSize
	}

	return cfg.MaxFileSize
}

// accepts reports whether the collection accepts files of mimeType.
func (c Collection) accepts(mimeType string) bool {
	if len(c.AcceptsMimeTypes) == 0 {
		return true
	}
	for _, accepted := range c.AcceptsMimeTypes {
		accepted = strings.ToLower(accepted)
		if accepted == mimeType {
			return true
		}
		if prefix, ok := strings.CutSuffix(accepted, "/*"); ok && strings.HasPrefix(mimeType, prefix+"/") {
			return true
		}
	}

	return false
}

// limit returns how many files the collection keeps, or zero for all of them.
func (c Collection) limit() int {
	if c.SingleFile {
		return 1
	}

	return max(c.OnlyKeepLatest, 0)
}

var conversionName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// check returns the problems with the collections and conversions of the
// model type typ. disk records a problem when a disk name isn't configured.
func (m ModelMedia) check(typ string, disk func(setting, name string)) []error {
	var problems []error
	fail := func(format string, args ...any) {
		problems = append(problems, fmt.Errorf("medialibrary: the %s model's %s", typ, fmt.Sprintf(format, args...)))
	}

	collections := map[string]bool{}
	for _, c := range m.Collections {
		switch {
		case c.Name == "":
			fail("collections need a Name")
			continue
		case collections[c.Name]:
			fail("collection %s is defined twice", c.Name)
		case c.OnlyKeepLatest < 0:
			fail("collection %s keeps %d files, but OnlyKeepLatest can't be negative", c.Name, c.OnlyKeepLatest)
		case c.MaxFileSize < 0:
			fail("collection %s has a negative MaxFileSize", c.Name)
		}
		collections[c.Name] = true
		for _, accepted := range c.AcceptsMimeTypes {
			if kind, sub, ok := strings.Cut(accepted, "/"); !ok || kind == "" || sub == "" {
				fail("collection %s accepts %q, which isn't a MIME type such as image/png or image/*", c.Name, accepted)
			}
		}
		if c.Disk != "" {
			disk("the "+typ+" model's "+c.Name+" collection", c.Disk)
		}
		if c.ConversionsDisk != "" {
			disk("the "+typ+" model's "+c.Name+" collection's ConversionsDisk", c.ConversionsDisk)
		}
	}

	conversions := map[string]bool{}
	for _, c := range m.Conversions {
		if !conversionName.MatchString(c.Name) {
			fail("conversion %q needs a Name of letters, digits, dashes, and underscores", c.Name)
			continue
		}
		if conversions[c.Name] {
			fail("conversion %s is defined twice", c.Name)
		}
		conversions[c.Name] = true

		switch {
		case c.Width < 0 || c.Height < 0:
			fail("conversion %s has a negative size", c.Name)
		case c.Width == 0 && c.Height == 0:
			fail("conversion %s needs a Width, a Height, or both", c.Name)
		case c.Fit != "" && c.Fit != FitContain && c.Fit != FitCrop:
			fail("conversion %s has the fit %q, which isn't FitContain or FitCrop", c.Name, c.Fit)
		case c.Fit == FitCrop && (c.Width == 0 || c.Height == 0):
			fail("conversion %s crops, so it needs both a Width and a Height", c.Name)
		case !slices.Contains([]string{"", "jpg", "jpeg", "png"}, strings.ToLower(c.Format)):
			fail("conversion %s has the format %q, which isn't jpg or png", c.Name, c.Format)
		case c.Quality < 0 || c.Quality > 100:
			fail("conversion %s has the quality %d, which isn't between 1 and 100", c.Name, c.Quality)
		}
		if len(collections) > 0 {
			for _, name := range c.Collections {
				if !collections[name] {
					fail("conversion %s applies to the collection %s, which the model doesn't define", c.Name, name)
				}
			}
		}
	}

	return problems
}

// sortedKeys returns m's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

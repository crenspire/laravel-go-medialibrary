# Media Library for Laravel Go

<!-- crenspire:header -->
[![Go Reference](https://pkg.go.dev/badge/github.com/crenspire/laravel-go-medialibrary.svg)](https://pkg.go.dev/github.com/crenspire/laravel-go-medialibrary) ![Laravel Go 0.3](https://img.shields.io/badge/Laravel%20Go-0.3-ff2d20) ![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00add8) [![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Also available for Laravel Rust: [crenspire/laravel-rust-medialibrary](https://github.com/crenspire/laravel-rust-medialibrary).

<!-- crenspire:docs -->
**Documentation:** [crenspire.github.io/laravel-go-medialibrary](https://crenspire.github.io/laravel-go-medialibrary/)

- [Introduction](#introduction)
- [Installation](#installation)
- [Configuration](#configuration)
    - [Collections](#collections)
    - [Conversions](#conversions)
- [Adding files](#adding-files)
- [Retrieving files](#retrieving-files)
- [Deleting files](#deleting-files)
- [Commands](#commands)
- [Testing](#testing)
- [Roadmap](#roadmap)

<a name="introduction"></a>
## Introduction

`medialibrary` attaches files to any model of a [Laravel Go](https://laravel.com) application, in the manner of [spatie/laravel-medialibrary](https://github.com/spatie/laravel-medialibrary). Files live on your application's storage disks, and a `media` table records which model, and which collection of that model, each file belongs to. Image files may have conversions, such as thumbnails, generated on your queue.

> [!WARNING]
> This package targets Laravel Go 0.x, which is in beta. A framework release may break it until both reach 1.0.

<a name="installation"></a>
## Installation

Add the module to your application:

```shell
go get github.com/crenspire/laravel-go-medialibrary
```

Then list the package in `bootstrap/app.go`:

```go
import "github.com/crenspire/laravel-go-medialibrary"

func Options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{medialibrary.New()},
		// ...
	}
}
```

The package adds a migration that creates the `media` table, so run your migrations:

```shell
laravel migrate
```

The package depends only on Laravel and the MIME detection library Laravel itself uses; `go mod tidy` resolves both.

<a name="configuration"></a>
## Configuration

The package reads these environment variables:

| Variable | Sets | Default |
| --- | --- | --- |
| `MEDIA_DISK` | The disk that holds files | Your default disk (`FILESYSTEM_DISK`) |
| `MEDIA_CONVERSIONS_DISK` | The disk that holds conversions | The disk of each file |
| `MEDIA_PREFIX` | A directory on the disks that holds every media directory, such as `media` | The disk's root |
| `MEDIA_MAX_FILE_SIZE` | The largest file that may be added, in bytes | `10485760` (10 MiB) |
| `MEDIA_QUEUE_CONVERSIONS` | Whether conversions are generated on the queue | `true` |
| `MEDIA_QUEUE` | The queue that conversion jobs are pushed to | The connection's default queue |
| `MEDIA_KEY_TYPE` | The type of the `model_id` column: `int`, `uuid`, or `string` | `int` |

Files that visitors should see, such as product photos, belong on the `public` disk, so set `MEDIA_DISK=public`. Files on the default `local` disk are private and download only through [temporary URLs](#retrieving-files) or your own handlers.

`MEDIA_KEY_TYPE` must match the primary keys of the models you attach files to, because PostgreSQL won't compare a big integer column with text. Set it before you first run the migrations.

Every setting may also be changed in code by passing a function to `New`. The application refuses to start when a setting is invalid, such as a disk that isn't configured.

<a name="collections"></a>
### Collections

A model's files are grouped into named collections, such as `images` or `avatar`. Files go to the `default` collection unless you name another, and a collection needs no definition before you use it. To give a collection rules, define the model's collections with `medialibrary.Define`:

```go
medialibrary.New(func(cfg *medialibrary.Config) {
	medialibrary.Define[models.Product](cfg, medialibrary.ModelMedia{
		Collections: []medialibrary.Collection{
			{Name: "images", AcceptsMimeTypes: []string{"image/jpeg", "image/png"}},
			{Name: "manual", SingleFile: true, AcceptsMimeTypes: []string{"application/pdf"}, MaxFileSize: 20 << 20},
			{Name: "gallery", OnlyKeepLatest: 10, Disk: "s3"},
		},
	})
}),
```

| Field | Meaning |
| --- | --- |
| `SingleFile` | Adding a file deletes the collection's other files |
| `OnlyKeepLatest` | Adding a file deletes the oldest files beyond this many |
| `AcceptsMimeTypes` | The types the collection accepts, such as `image/png` or `image/*`, detected from the file's bytes |
| `MaxFileSize` | The largest file in bytes, overriding `MEDIA_MAX_FILE_SIZE` |
| `Disk`, `ConversionsDisk` | Disks for the collection, overriding the package's |

<a name="conversions"></a>
### Conversions

Conversions are resized copies of a model's JPEG, PNG, and GIF files, such as thumbnails. Define them beside the collections:

```go
medialibrary.Define[models.Product](cfg, medialibrary.ModelMedia{
	Collections: []medialibrary.Collection{{Name: "images", AcceptsMimeTypes: []string{"image/*"}}},
	Conversions: []medialibrary.Conversion{
		{Name: "thumb", Width: 300, Height: 300, Fit: medialibrary.FitCrop, NonQueued: true},
		{Name: "large", Width: 1600, Format: "jpg", Quality: 80, Collections: []string{"images"}},
	},
})
```

`FitContain`, the default, shrinks the image to fit inside the width and height (either may be zero) and never enlarges it. `FitCrop` covers the width and height and crops around the center. A conversion is a `png` for PNG and GIF files and a `jpg` for JPEGs unless you set `Format`. Conversions are resampled with the Go standard library alone, using an area-averaging filter.

By default, the package queues a `medialibrary.PerformConversions` job for each new image, so run a [queue worker](https://laravel.com/docs/queues). Conversions with `NonQueued` set, or every conversion when `MEDIA_QUEUE_CONVERSIONS=false`, are generated while the file is added. Each generated conversion is recorded in the file's `generated_conversions` column.

<a name="adding-files"></a>
## Adding files

Pass the model and a source to `medialibrary.Add`, choose options, and call `Save`. The model must have been created first:

```go
type StorePhoto struct {
	Photo *web.Upload `json:"photo"`
}

func Store(r *web.Request) *web.Response {
	form, err := r.Validate[StorePhoto]()
	if err != nil {
		return web.Fail(err)
	}
	product, err := model.FromRoute[models.Product](r, "product")
	if err != nil {
		return web.Fail(err)
	}

	_, err = medialibrary.Add(r, &product, medialibrary.FromUpload(form.Photo)).
		ToCollection("images").
		UsingName("Front view").
		WithCustomProperties(map[string]any{"alt": "The lamp from the front"}).
		Save()
	if err != nil {
		return web.Fail(err)
	}

	return web.Back()
}
```

A file a collection refuses returns a `*medialibrary.FileTooLargeError` or `*medialibrary.FileUnacceptableError`, which `web.Fail` answers with `422`.

Files come from one of four sources:

| Source | Adds |
| --- | --- |
| `medialibrary.FromUpload(upload)` | A `*web.Upload` from the current request |
| `medialibrary.FromReader(r, "report.pdf")` | What an `io.Reader` reads, under a name |
| `medialibrary.FromPath("/tmp/export.csv")` | A file on the local filesystem, which stays in place |
| `medialibrary.FromURL("https://example.com/logo.png")` | A download through Laravel's HTTP client |

`FromURL` downloads whatever address it's given, so check addresses that users type before you pass them.

Besides `ToCollection`, `UsingName`, and `WithCustomProperties`, you may call `UsingFileName` to choose the stored file's name and `OnDisk` to choose its disk. Each file is stored at `<media id>/<file name>`, and its conversions at `<media id>/conversions/<name>-<conversion>.<extension>`. File names are made safe for storage: spaces and characters such as `#` become dashes.

<a name="retrieving-files"></a>
## Retrieving files

```go
images, err := medialibrary.Get(r, &product, "images")      // In their order
all, err := medialibrary.All(r, &product)                   // Every collection
avatar, err := medialibrary.First(r, &user, "avatar")       // A *db.NotFoundError when empty
media, err := medialibrary.Find(r, id)
```

Each `medialibrary.Media` has its `Name`, `FileName`, `MimeType`, `Size`, `CollectionName`, and `Disk`, along with `CustomProperty(name)` and `HasConversion(name)`. To link to a file or one of its conversions:

```go
link, err := medialibrary.URL(r, media)
thumb, err := medialibrary.URL(r, media, "thumb")
private, err := medialibrary.TemporaryURL(r, media, 5*time.Minute)
```

`URL` needs a disk with public URLs, such as `public` or S3, and otherwise returns an error matching `errors.ErrUnsupported`. `TemporaryURL` works on S3, Laravel Cloud, and local disks with a mount (such as `local`). A conversion that hasn't been generated yet returns `medialibrary.ErrConversionMissing`.

To serve a file through your own handler, which can authorize the request first, use `Path` with `web.DiskFile`, or `Open` to read it:

```go
file, err := medialibrary.Path(r, media)
if err != nil {
	return web.Fail(err)
}

return web.DiskFile(storage.From(r).Disk(media.Disk), file)
```

<a name="deleting-files"></a>
## Deleting files

```go
err := medialibrary.Delete(r, media)                                  // One file
count, err := medialibrary.ClearCollection(r, &product, "images")    // A collection
count, err := medialibrary.Forget(r, &product)                       // Every file of the model
```

Each removes the rows and the files with their conversions. The package doesn't delete files when you delete a model, so call `Forget` when you do, for example in a listener of `model.Deleted[models.Product]`.

<a name="commands"></a>
## Commands

```shell
laravel medialibrary:regenerate                     # Every conversion of every file
laravel medialibrary:regenerate product             # Only products' files
laravel medialibrary:regenerate --only=thumb --ids=4,5
laravel medialibrary:regenerate --only-missing

laravel medialibrary:clean --dry-run                # List orphaned files
laravel medialibrary:clean                          # Delete them
```

`medialibrary:regenerate` generates conversions in the command rather than on the queue. `medialibrary:clean` deletes media directories whose row is gone, and conversion files that are no longer defined or recorded. It only looks at directories named with a number inside `MEDIA_PREFIX`, so set a prefix if your disk holds other numbered directories.

<a name="testing"></a>
## Testing

Fake the disks your files go to with `laraveltest.FakeDisk`, then assert on them:

```go
func TestProductsHavePhotos(t *testing.T) {
	client := tests.New(t, laraveltest.FakeDisk("public"))
	product := client.Create(factories.Product)

	client.Upload(fmt.Sprintf("/products/%d/photos", product.ID), nil,
		webtest.FakeImage("photo", "lamp.png", 640, 480),
	).AssertRedirect("/")

	images, err := medialibrary.Get(client.Context(), &product, "images")
	if err != nil || len(images) != 1 {
		t.Fatalf("got %v, %v", images, err)
	}
	client.Disk("public").AssertExists(fmt.Sprintf("%d/lamp.png", images[0].ID))
}
```

Tests run jobs on the `sync` connection, so queued conversions are generated before `Save` returns. To check that they were queued instead, use `queuetest.New(client)` and `AssertPushed[medialibrary.PerformConversions]()`, and run the job with `client.Attempt`.

Run the package's own tests with `go test ./...`.

<a name="roadmap"></a>
## Roadmap

- Responsive image sets (`srcset`) and WebP conversions.
- EXIF orientation for JPEGs from cameras.
- Reordering files (`setNewOrder`) and moving or copying files between models.
- Deleting files only after the surrounding database transaction commits.
- A `HasMedia`-style model relationship for eager loading.

## More packages

This package is one of crenspire's community packages for Laravel Go. See them all at [github.com/crenspire](https://github.com/crenspire).

## License

MIT. See [LICENSE](LICENSE).

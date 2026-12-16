package medialibrary_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queuetest"
	"go.laravel.com/storage"
	"go.laravel.com/webtest"

	"github.com/crenspire/laravel-go-medialibrary"
)

func TestUploadingAPhotoStoresItAndItsConversions(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	product := createProduct(t, ctx)

	client.Upload(fmt.Sprintf("/products/%d/photos", product.ID), nil, webtest.File{
		Field: "photo", Name: "My photo.png", Content: photo(640, 480),
	}).AssertOK()

	client.AssertDatabaseHas("media", db.Values{
		"model_type":      "product",
		"model_id":        product.ID,
		"collection_name": "images",
		"name":            "My-photo",
		"file_name":       "My-photo.png",
		"mime_type":       "image/png",
		"disk":            "public",
	})

	images, err := medialibrary.Get(ctx, &product, "images")
	must(t, err)
	if len(images) != 1 {
		t.Fatalf("got %d images, want 1", len(images))
	}
	media := images[0]
	if !media.HasConversion("thumb") || !media.HasConversion("preview") {
		t.Fatalf("got conversions %v, want thumb and preview", media.GeneratedConversions.V)
	}

	disk := client.Disk("public")
	disk.AssertExists(fmt.Sprintf("%d/My-photo.png", media.ID))
	disk.AssertExists(fmt.Sprintf("%d/conversions/My-photo-thumb.png", media.ID))
	disk.AssertExists(fmt.Sprintf("%d/conversions/My-photo-preview.png", media.ID))

	assertSize(t, disk.Disk, fmt.Sprintf("%d/conversions/My-photo-thumb.png", media.ID), 40, 40)
	assertSize(t, disk.Disk, fmt.Sprintf("%d/conversions/My-photo-preview.png", media.ID), 100, 75)
}

func TestACollectionRefusesTypesItDoesNotAccept(t *testing.T) {
	client := newApp(t)
	product := createProduct(t, client.Context())

	client.Upload(fmt.Sprintf("/products/%d/photos", product.ID), nil,
		webtest.FakeFile("photo", "photo.png", 1),
	).AssertStatus(http.StatusUnprocessableEntity)

	client.AssertDatabaseEmpty("media")
}

func TestAddingFromAReaderWithOptions(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	product := createProduct(t, ctx)

	media, err := medialibrary.Add(ctx, &product, medialibrary.FromReader(strings.NewReader("hello"), "notes.txt")).
		ToCollection("documents").
		UsingName("Notes").
		UsingFileName("my notes.txt").
		WithCustomProperties(map[string]any{"author": "Taylor"}).
		Save()
	must(t, err)

	if media.Name != "Notes" || media.FileName != "my-notes.txt" || media.MimeType != "text/plain" || media.Size != 5 {
		t.Fatalf("got %+v", media)
	}
	if author, _ := media.CustomProperty("author"); author != "Taylor" {
		t.Fatalf("got author %v, want Taylor", author)
	}
	if media.HasConversion("thumb") {
		t.Fatal("a text file has no conversions")
	}

	path, err := medialibrary.Path(ctx, media)
	must(t, err)
	client.Disk("public").AssertContents(path, "hello")
}

func TestAFileLargerThanTheCollectionAllowsIsRefused(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	product := createProduct(t, ctx)

	_, err := medialibrary.Add(ctx, &product, medialibrary.FromReader(strings.NewReader("hello world"), "notes.txt")).
		ToCollection("documents").
		Save()

	tooLarge, ok := errors.AsType[*medialibrary.FileTooLargeError](err)
	if !ok || tooLarge.MaxFileSize != 10 {
		t.Fatalf("got %v, want a FileTooLargeError", err)
	}
	if tooLarge.StatusCode() != http.StatusUnprocessableEntity {
		t.Fatalf("got status %d, want 422", tooLarge.StatusCode())
	}
	client.AssertDatabaseEmpty("media")
}

func TestTheDefaultMaxFileSizeComesFromTheEnvironment(t *testing.T) {
	client := newApp(t, laraveltest.Env(map[string]string{"MEDIA_MAX_FILE_SIZE": "4"}))
	ctx := client.Context()
	product := createProduct(t, ctx)

	_, err := medialibrary.Add(ctx, &product, medialibrary.FromReader(strings.NewReader("hello"), "notes.txt")).Save()
	if _, ok := errors.AsType[*medialibrary.FileTooLargeError](err); !ok {
		t.Fatalf("got %v, want a FileTooLargeError", err)
	}
}

func TestASingleFileCollectionKeepsOnlyTheNewestFile(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	product := createProduct(t, ctx)

	first, err := medialibrary.Add(ctx, &product, medialibrary.FromReader(bytes.NewReader(photo(10, 10)), "first.png")).
		ToCollection("avatar").
		Save()
	must(t, err)
	second, err := medialibrary.Add(ctx, &product, medialibrary.FromReader(bytes.NewReader(photo(10, 10)), "second.png")).
		ToCollection("avatar").
		Save()
	must(t, err)

	avatar, err := medialibrary.First(ctx, &product, "avatar")
	must(t, err)
	if avatar.ID != second.ID {
		t.Fatalf("got media %d, want %d", avatar.ID, second.ID)
	}
	client.AssertDatabaseCount("media", 1)
	client.Disk("public").
		AssertMissing(fmt.Sprintf("%d/first.png", first.ID)).
		AssertMissing(fmt.Sprintf("%d/conversions/first-thumb.png", first.ID)).
		AssertExists(fmt.Sprintf("%d/second.png", second.ID))
}

func TestFilesKeepTheOrderTheyWereAddedIn(t *testing.T) {
	client := newApp(t, laraveltest.Env(map[string]string{"MEDIA_QUEUE_CONVERSIONS": "false"}))
	ctx := client.Context()
	product := createProduct(t, ctx)
	other := createProduct(t, ctx)

	for _, name := range []string{"a.png", "b.png", "c.png"} {
		_, err := medialibrary.Add(ctx, &product, medialibrary.FromReader(bytes.NewReader(photo(8, 8)), name)).
			ToCollection("images").
			Save()
		must(t, err)
	}

	images, err := medialibrary.Get(ctx, &product, "images")
	must(t, err)
	var names []string
	for _, m := range images {
		names = append(names, m.FileName)
	}
	if strings.Join(names, ",") != "a.png,b.png,c.png" {
		t.Fatalf("got %v, want a.png, b.png, c.png", names)
	}

	if _, err := medialibrary.First(ctx, &other, "images"); !db.IsNotFound(err) {
		t.Fatalf("got %v, want a not found error for a product without images", err)
	}
}

func TestURLs(t *testing.T) {
	client := newApp(t, laraveltest.Env(map[string]string{"APP_URL": "https://shop.test"}))
	ctx := client.Context()
	product := createProduct(t, ctx)

	media, err := medialibrary.Add(ctx, &product, medialibrary.FromReader(bytes.NewReader(photo(8, 8)), "lamp.png")).
		ToCollection("images").
		Save()
	must(t, err)

	link, err := medialibrary.URL(ctx, media)
	must(t, err)
	if !strings.HasSuffix(link, fmt.Sprintf("/storage/%d/lamp.png", media.ID)) {
		t.Fatalf("got %s", link)
	}
	thumb, err := medialibrary.URL(ctx, media, "thumb")
	must(t, err)
	if !strings.HasSuffix(thumb, fmt.Sprintf("/storage/%d/conversions/lamp-thumb.png", media.ID)) {
		t.Fatalf("got %s", thumb)
	}
	if _, err := medialibrary.URL(ctx, media, "missing"); !errors.Is(err, medialibrary.ErrConversionMissing) {
		t.Fatalf("got %v, want ErrConversionMissing", err)
	}

	private, err := medialibrary.Add(ctx, &product, medialibrary.FromReader(strings.NewReader("secret"), "notes.txt")).
		ToCollection("documents").
		OnDisk("local").
		Save()
	must(t, err)
	if _, err := medialibrary.URL(ctx, private); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("got %v, want an unsupported error for a private disk", err)
	}
	temporary, err := medialibrary.TemporaryURL(ctx, private, 5*time.Minute)
	must(t, err)
	if !strings.Contains(temporary, fmt.Sprintf("/%d/notes.txt", private.ID)) || !strings.Contains(temporary, "expires=") {
		t.Fatalf("got %s", temporary)
	}
}

func TestAddingFromAURL(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	product := createProduct(t, ctx)
	httpclienttest.New(client).
		Respond("example.com/missing.png", httpclienttest.Status(http.StatusNotFound)).
		Respond("example.com/*", httpclienttest.Status(http.StatusOK).WithBody(photo(20, 10))).
		PreventStrayRequests()

	media, err := medialibrary.Add(ctx, &product, medialibrary.FromURL("https://example.com/images/logo")).
		ToCollection("images").
		Save()
	must(t, err)
	if media.FileName != "logo.png" || media.MimeType != "image/png" {
		t.Fatalf("got %+v", media)
	}
	client.Disk("public").AssertExists(fmt.Sprintf("%d/logo.png", media.ID))

	_, err = medialibrary.Add(ctx, &product, medialibrary.FromURL("https://example.com/missing.png")).Save()
	if _, ok := errors.AsType[*medialibrary.UnreachableURLError](err); !ok {
		t.Fatalf("got %v, want an UnreachableURLError", err)
	}
	_, err = medialibrary.Add(ctx, &product, medialibrary.FromURL("file:///etc/passwd")).Save()
	if _, ok := errors.AsType[*medialibrary.UnreachableURLError](err); !ok {
		t.Fatalf("got %v, want an UnreachableURLError", err)
	}
}

func TestAddingToAModelThatIsNotSavedFails(t *testing.T) {
	client := newApp(t)

	_, err := medialibrary.Add(client.Context(), &Product{}, medialibrary.FromReader(strings.NewReader("x"), "x.txt")).Save()
	if err == nil || !strings.Contains(err.Error(), "no ID") {
		t.Fatalf("got %v, want an error about the missing ID", err)
	}
}

func TestDeletingMediaRemovesItsFiles(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	product := createProduct(t, ctx)
	add := func(name, collection string) medialibrary.Media {
		media, err := medialibrary.Add(ctx, &product, medialibrary.FromReader(bytes.NewReader(photo(8, 8)), name)).
			ToCollection(collection).
			Save()
		must(t, err)

		return media
	}
	first, second, third, avatar := add("1.png", "images"), add("2.png", "images"), add("3.png", "images"), add("a.png", "avatar")

	must(t, medialibrary.Delete(ctx, first))
	client.AssertDatabaseMissing("media", db.Values{"id": first.ID})
	client.Disk("public").
		AssertMissing(fmt.Sprintf("%d/1.png", first.ID)).
		AssertMissing(fmt.Sprintf("%d/conversions/1-thumb.png", first.ID))

	cleared, err := medialibrary.ClearCollection(ctx, &product, "images")
	must(t, err)
	if cleared != 2 {
		t.Fatalf("cleared %d files, want 2", cleared)
	}
	client.Disk("public").
		AssertMissing(fmt.Sprintf("%d/2.png", second.ID)).
		AssertMissing(fmt.Sprintf("%d/3.png", third.ID)).
		AssertExists(fmt.Sprintf("%d/a.png", avatar.ID))

	forgotten, err := medialibrary.Forget(ctx, &product)
	must(t, err)
	if forgotten != 1 {
		t.Fatalf("forgot %d files, want 1", forgotten)
	}
	client.AssertDatabaseEmpty("media")
	client.Disk("public").AssertMissing(fmt.Sprintf("%d/a.png", avatar.ID))
}

func TestQueuedConversionsRunOnTheQueue(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	product := createProduct(t, ctx)
	queued := queuetest.New(client)

	media, err := medialibrary.Add(ctx, &product, medialibrary.FromReader(bytes.NewReader(photo(640, 480)), "lamp.png")).
		ToCollection("images").
		Save()
	must(t, err)

	if !media.HasConversion("thumb") || media.HasConversion("preview") {
		t.Fatalf("got conversions %v, want only the non-queued thumb", media.GeneratedConversions.V)
	}
	queued.AssertPushed(func(job queuetest.Job[medialibrary.PerformConversions]) bool {
		return job.Job.MediaID == media.ID && len(job.Job.Conversions) == 1 && job.Job.Conversions[0] == "preview"
	})

	client.Attempt(medialibrary.PerformConversions{MediaID: media.ID, Conversions: []string{"preview"}}).AssertSucceeded()

	media, err = medialibrary.Find(ctx, media.ID)
	must(t, err)
	if !media.HasConversion("preview") {
		t.Fatalf("got conversions %v, want preview", media.GeneratedConversions.V)
	}
	client.Disk("public").AssertExists(fmt.Sprintf("%d/conversions/lamp-preview.png", media.ID))
}

func TestConversionsCanRunWithoutTheQueue(t *testing.T) {
	client := newApp(t, laraveltest.Env(map[string]string{"MEDIA_QUEUE_CONVERSIONS": "false"}))
	ctx := client.Context()
	product := createProduct(t, ctx)
	queued := queuetest.New(client)

	media, err := medialibrary.Add(ctx, &product, medialibrary.FromReader(bytes.NewReader(photo(64, 64)), "lamp.png")).
		ToCollection("images").
		Save()
	must(t, err)

	queued.AssertNothingPushed()
	if !media.HasConversion("thumb") || !media.HasConversion("preview") {
		t.Fatalf("got conversions %v, want thumb and preview", media.GeneratedConversions.V)
	}
}

func TestInvalidSettingsStopTheApplication(t *testing.T) {
	tests := map[string]struct {
		env       map[string]string
		configure func(cfg *medialibrary.Config)
		want      string
	}{
		"key type": {
			env:  map[string]string{"MEDIA_KEY_TYPE": "bigint"},
			want: "key type",
		},
		"disk": {
			env:  map[string]string{"MEDIA_DISK": "nowhere"},
			want: "nowhere",
		},
		"conversion": {
			configure: func(cfg *medialibrary.Config) {
				medialibrary.Define[Product](cfg, medialibrary.ModelMedia{
					Conversions: []medialibrary.Conversion{{Name: "thumb", Width: 100, Fit: medialibrary.FitCrop}},
				})
			},
			want: "needs both a Width and a Height",
		},
		"collection": {
			configure: func(cfg *medialibrary.Config) {
				medialibrary.Define[Product](cfg, medialibrary.ModelMedia{
					Collections: []medialibrary.Collection{{Name: "images"}},
					Conversions: []medialibrary.Conversion{{Name: "thumb", Width: 100, Collections: []string{"photos"}}},
				})
			},
			want: "doesn't define",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var configure []func(cfg *medialibrary.Config)
			if test.configure != nil {
				configure = append(configure, test.configure)
			}
			_, err := laravel.New(laravel.Options{
				Config:   laraveltest.Config(),
				Env:      config.NewEnv(test.env),
				Packages: []laravel.Package{medialibrary.New(configure...)},
			})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v, want an error containing %q", err, test.want)
			}
		})
	}
}

// assertSize fails the test unless the image at path on disk is width by
// height pixels.
func assertSize(t *testing.T, disk *storage.Disk, path string, width, height int) {
	t.Helper()

	contents, err := disk.Get(t.Context(), path)
	must(t, err)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(contents))
	must(t, err)
	if cfg.Width != width || cfg.Height != height {
		t.Fatalf("%s is %dx%d, want %dx%d", path, cfg.Width, cfg.Height, width, height)
	}
}

package medialibrary_test

import (
	"context"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/schema"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	"github.com/crenspire/laravel-go-medialibrary"
)

// Product is the test application's model that files are attached to.
type Product struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func createProductsTable(ctx context.Context) error {
	return schema.Create(ctx, "products", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.Timestamps()
	})
}

// configure defines the collections and conversions of Product.
func configure(cfg *medialibrary.Config) {
	medialibrary.Define[Product](cfg, medialibrary.ModelMedia{
		Collections: []medialibrary.Collection{
			{Name: "images", AcceptsMimeTypes: []string{"image/*"}},
			{Name: "avatar", SingleFile: true},
			{Name: "documents", AcceptsMimeTypes: []string{"text/plain", "application/pdf"}, MaxFileSize: 10},
		},
		Conversions: []medialibrary.Conversion{
			{Name: "thumb", Width: 40, Height: 40, Fit: medialibrary.FitCrop, Collections: []string{"images", "avatar"}, NonQueued: true},
			{Name: "preview", Width: 100, Collections: []string{"images"}},
		},
	})
}

// photoForm is the form that storePhoto binds.
type photoForm struct {
	Photo *web.Upload `json:"photo"`
}

// storePhoto answers POST /products/{product}/photos by adding the uploaded
// photo to the product's images.
func storePhoto(r *web.Request) *web.Response {
	form, err := r.Bind[photoForm]()
	if err != nil {
		return web.Fail(err)
	}
	product, err := model.Find[Product](r, r.PathValue("product"))
	if err != nil {
		return web.Fail(err)
	}

	media, err := medialibrary.Add(r, &product, medialibrary.FromUpload(form.Photo)).
		ToCollection("images").
		Save()
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(media)
}

func newApp(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	with = append([]laraveltest.Option{
		laraveltest.Env(map[string]string{
			"DATABASE_URL": "sqlite::memory:",
			"MEDIA_DISK":   "public",
		}),
		laraveltest.RefreshDatabase,
		laraveltest.FakeDisk("local", "public"),
	}, with...)

	return laraveltest.New(t, laravel.Options{
		Drivers:  []db.Driver{sqlite.Driver},
		Packages: []laravel.Package{medialibrary.New(configure)},
		Migrations: []db.Migration{
			{Name: "0001_01_01_000000_create_products_table", Run: createProductsTable},
		},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Post("/products/{product}/photos", storePhoto)
			},
		},
	}, with...)
}

func createProduct(t testing.TB, ctx context.Context) Product {
	t.Helper()

	product := Product{Name: "Lamp"}
	must(t, model.Create(ctx, &product))

	return product
}

// photo returns the bytes of a PNG of width by height pixels.
func photo(width, height int) []byte {
	return webtest.FakeImage("photo", "photo.png", width, height).Content
}

func must(t testing.TB, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

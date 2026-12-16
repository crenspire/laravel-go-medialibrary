package medialibrary_test

import (
	"bytes"
	"fmt"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/crenspire/laravel-go-medialibrary"
)

func TestRegenerateGeneratesConversionsAgain(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	product := createProduct(t, ctx)
	media, err := medialibrary.Add(ctx, &product, medialibrary.FromReader(bytes.NewReader(photo(64, 64)), "lamp.png")).
		ToCollection("images").
		Save()
	must(t, err)

	thumb := fmt.Sprintf("%d/conversions/lamp-thumb.png", media.ID)
	disk := client.Disk("public")
	must(t, disk.Delete(ctx, thumb))
	must(t, model.Update(ctx, &media, db.Values{"generated_conversions": db.NewJSON(map[string]bool{"preview": true})}))

	client.Command("medialibrary:regenerate --only-missing product").
		AssertSuccessful().
		AssertErrorOutputContains("Regenerated the conversions of 1 media items.")

	disk.AssertExists(thumb)
	media, err = medialibrary.Find(ctx, media.ID)
	must(t, err)
	if !media.HasConversion("thumb") {
		t.Fatalf("got conversions %v, want thumb", media.GeneratedConversions.V)
	}

	client.Command("medialibrary:regenerate --ids=abc").AssertFailed()
}

func TestCleanDeletesOrphanedFiles(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	product := createProduct(t, ctx)
	media, err := medialibrary.Add(ctx, &product, medialibrary.FromReader(bytes.NewReader(photo(64, 64)), "lamp.png")).
		ToCollection("images").
		Save()
	must(t, err)

	disk := client.Disk("public")
	orphan := fmt.Sprintf("%d/old.png", media.ID+100)
	stale := fmt.Sprintf("%d/conversions/lamp-removed.png", media.ID)
	unrelated := "avatars/1.png"
	for _, path := range []string{orphan, stale, unrelated} {
		must(t, disk.Put(ctx, path, []byte("x")))
	}

	client.Command("medialibrary:clean --dry-run").AssertSuccessful().AssertOutputContains("Would delete")
	disk.AssertExists(orphan).AssertExists(stale)

	client.Command("medialibrary:clean").AssertSuccessful().AssertErrorOutputContains("Deleted 2 orphaned")
	disk.AssertMissing(orphan).
		AssertMissing(stale).
		AssertExists(unrelated).
		AssertExists(fmt.Sprintf("%d/lamp.png", media.ID)).
		AssertExists(fmt.Sprintf("%d/conversions/lamp-thumb.png", media.ID)).
		AssertExists(fmt.Sprintf("%d/conversions/lamp-preview.png", media.ID))
}

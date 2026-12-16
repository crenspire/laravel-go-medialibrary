// Package migrations creates the media table that stores the files attached
// to models.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// All are the package's migrations with an integer model_id column. Use
// [For] to create the column for UUID or string keys.
var All = For("int")

// For returns the package's migrations, with the media table's model_id
// column created as keyType ("int", "uuid", or "string").
func For(keyType string) []db.Migration {
	return []db.Migration{
		{Name: "2026_12_03_000001_create_media_table", Run: createMediaTable(keyType)},
	}
}

func createMediaTable(keyType string) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		return schema.Create(ctx, "media", func(table *schema.Blueprint) {
			table.ID()
			table.UUID("uuid").Unique()
			table.String("model_type")
			modelKey(table, keyType)
			table.String("collection_name")
			table.String("name")
			table.String("file_name")
			table.String("mime_type")
			table.String("disk")
			table.String("conversions_disk")
			table.BigInteger("size").Unsigned()
			table.JSON("manipulations")
			table.JSON("custom_properties")
			table.JSON("generated_conversions")
			table.Integer("order_column").Unsigned().Nullable().Index()
			table.Timestamps()
			table.Index("model_type", "model_id")
		})
	}
}

func modelKey(table *schema.Blueprint, keyType string) {
	switch keyType {
	case "uuid":
		table.UUID("model_id")
	case "string":
		table.String("model_id")
	default:
		table.BigInteger("model_id").Unsigned()
	}
}

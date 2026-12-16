package medialibrary

import (
	"database/sql/driver"
	"encoding"
	"encoding/json"
	"fmt"
	"path"
	"reflect"
	"strings"
	"time"

	"go.laravel.com/db"
)

// Media is a file attached to a model, stored as a row of the media table.
// Its file lives on Disk at <id>/<FileName> (under Config.Prefix), and its
// conversions on ConversionsDisk under <id>/conversions/.
type Media struct {
	ID int64 `json:"id"`
	// UUID identifies the media item without revealing its sequential ID.
	UUID string `json:"uuid" db:"uuid"`
	// ModelType is the morph name of the model the file belongs to, as
	// model.MorphName returns it.
	ModelType string `json:"model_type"`
	// ModelID is the primary key of the model the file belongs to.
	ModelID Key `json:"model_id"`
	// CollectionName is the collection the file belongs to, such as images.
	CollectionName string `json:"collection_name"`
	// Name is a human-readable name for the file, such as its original name
	// without the extension.
	Name string `json:"name"`
	// FileName is the stored file's name, including its extension.
	FileName string `json:"file_name"`
	// MimeType is the type detected from the file's bytes, such as image/png.
	MimeType string `json:"mime_type"`
	// Disk names the storage disk that holds the file.
	Disk string `json:"disk"`
	// ConversionsDisk names the storage disk that holds the conversions.
	ConversionsDisk string `json:"conversions_disk"`
	// Size is the file's size in bytes.
	Size int64 `json:"size"`
	// Manipulations is reserved for per-item conversion settings, as in
	// spatie/laravel-medialibrary.
	Manipulations db.JSON[map[string]any] `json:"manipulations"`
	// CustomProperties holds the values given to WithCustomProperties.
	CustomProperties db.JSON[map[string]any] `json:"custom_properties"`
	// GeneratedConversions records which conversions have been generated.
	GeneratedConversions db.JSON[map[string]bool] `json:"generated_conversions"`
	// OrderColumn orders the files of a model's collection.
	OrderColumn *int64    `json:"order_column"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TableName returns media, the table that stores media items.
func (Media) TableName() string { return "media" }

// Extension returns the file's extension without the dot, in lower case, such
// as png.
func (m Media) Extension() string {
	return strings.ToLower(strings.TrimPrefix(path.Ext(m.FileName), "."))
}

// HasConversion reports whether the conversion named name has been generated
// for the file.
func (m Media) HasConversion(name string) bool {
	return m.GeneratedConversions.V[name]
}

// CustomProperty returns the custom property named name, and whether it is
// set.
func (m Media) CustomProperty(name string) (any, bool) {
	value, ok := m.CustomProperties.V[name]

	return value, ok
}

// IsImage reports whether the file is an image that conversions can be
// generated from (JPEG, PNG, or GIF).
func (m Media) IsImage() bool {
	return convertible(m.MimeType)
}

// Key is a model's primary key as the media table stores it in model_id: an
// int64 for integer keys, or a string for UUID and string keys.
type Key struct {
	v any
}

// KeyOf wraps a primary key, such as one that model.Keys returns, in a [Key].
func KeyOf(key any) Key {
	return Key{v: normalizeKey(key)}
}

// Any returns the key as an int64 or a string, or nil when it is empty.
func (k Key) Any() any { return k.v }

// String returns the key's text.
func (k Key) String() string {
	if k.v == nil {
		return ""
	}

	return fmt.Sprint(k.v)
}

// Value binds the key in queries.
func (k Key) Value() (driver.Value, error) {
	return k.v, nil
}

// Scan reads the key from a model_id column.
func (k *Key) Scan(src any) error {
	switch src := src.(type) {
	case nil:
		k.v = nil
	case []byte:
		k.v = string(src)
	case [16]byte:
		k.v = formatUUID(src)
	default:
		k.v = normalizeKey(src)
	}

	return nil
}

// MarshalJSON encodes the key as a JSON number or string.
func (k Key) MarshalJSON() ([]byte, error) {
	return json.Marshal(k.v)
}

// UnmarshalJSON decodes a JSON number or string into the key.
func (k *Key) UnmarshalJSON(data []byte) error {
	var number int64
	if err := json.Unmarshal(data, &number); err == nil {
		k.v = number

		return nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return fmt.Errorf("medialibrary: a model key is a number or a string, not %s", data)
	}
	k.v = text

	return nil
}

// normalizeKey turns a primary key into the int64 or string that model_id
// holds.
func normalizeKey(key any) any {
	switch key := key.(type) {
	case nil:
		return nil
	case Key:
		return key.v
	case string:
		return key
	case []byte:
		return string(key)
	case encoding.TextMarshaler:
		if text, err := key.MarshalText(); err == nil {
			return string(text)
		}
	case fmt.Stringer:
		return key.String()
	}

	v := reflect.ValueOf(key)
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(v.Uint())
	case reflect.String:
		return v.String()
	}

	return fmt.Sprint(key)
}

func formatUUID(b [16]byte) string {
	const hex = "0123456789abcdef"
	var out strings.Builder
	for i, c := range b {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out.WriteByte('-')
		}
		out.WriteByte(hex[c>>4])
		out.WriteByte(hex[c&0x0f])
	}

	return out.String()
}

// isZeroKey reports whether key is the zero value of its type, as the key of a
// model that hasn't been saved is.
func isZeroKey(key any) bool {
	return key == nil || reflect.ValueOf(key).IsZero()
}

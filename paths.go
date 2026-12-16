package medialibrary

import (
	"path"
	"strconv"
	"strings"
)

// directory returns the directory that holds m's file and conversions:
// <prefix>/<id>.
func (l *Library) directory(m Media) string {
	return path.Join(l.cfg.Prefix, strconv.FormatInt(m.ID, 10))
}

// path returns where m's file, or its conversion named conversion, is stored
// on its disk: <prefix>/<id>/<file name>, or
// <prefix>/<id>/conversions/<name>-<conversion>.<extension>.
func (l *Library) path(m Media, conversion string) string {
	if conversion == "" {
		return path.Join(l.directory(m), m.FileName)
	}

	return path.Join(l.conversionsDirectory(m), conversionFileName(m, conversion, l.format(m, conversion)))
}

// conversionsDirectory returns the directory that holds m's conversions.
func (l *Library) conversionsDirectory(m Media) string {
	return path.Join(l.directory(m), "conversions")
}

// conversionFileName returns the name of m's conversion in format, such as
// photo-thumb.jpg.
func conversionFileName(m Media, conversion, format string) string {
	base := strings.TrimSuffix(m.FileName, path.Ext(m.FileName))

	return base + "-" + conversion + "." + format
}

// format returns the extension of m's conversion named conversion: its
// Format, or the one that suits m's type.
func (l *Library) format(m Media, conversion string) string {
	for _, c := range l.cfg.Models[m.ModelType].Conversions {
		if c.Name == conversion {
			return outputFormat(c, m.MimeType)
		}
	}

	return outputFormat(Conversion{}, m.MimeType)
}

// outputFormat returns the extension a conversion of a file of mimeType gets.
func outputFormat(c Conversion, mimeType string) string {
	switch strings.ToLower(c.Format) {
	case "jpg", "jpeg":
		return "jpg"
	case "png":
		return "png"
	}
	if mimeType == "image/jpeg" {
		return "jpg"
	}

	return "png"
}

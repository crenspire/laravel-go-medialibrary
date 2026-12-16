package medialibrary

import (
	"image"
	"image/draw"
	_ "image/gif" // Register the GIF decoder for conversions.
	"image/jpeg"
	"image/png"
	"io"
	"math"
)

// convertible reports whether conversions can be generated from files of
// mimeType.
func convertible(mimeType string) bool {
	switch mimeType {
	case "image/jpeg", "image/png", "image/gif":
		return true
	}

	return false
}

// resize fits src into the conversion's size.
func resize(src image.Image, c Conversion) *image.RGBA {
	bounds := src.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(rgba, rgba.Bounds(), src, bounds.Min, draw.Src)
	sw, sh := bounds.Dx(), bounds.Dy()

	if c.Fit == FitCrop {
		// Take the largest centered region with the target's aspect ratio,
		// then scale it to the target size.
		region := image.Rect(0, 0, sw, sh)
		if sw*c.Height > sh*c.Width {
			w := max(1, int(math.Round(float64(sh)*float64(c.Width)/float64(c.Height))))
			region.Min.X = (sw - w) / 2
			region.Max.X = region.Min.X + w
		} else {
			h := max(1, int(math.Round(float64(sw)*float64(c.Height)/float64(c.Width))))
			region.Min.Y = (sh - h) / 2
			region.Max.Y = region.Min.Y + h
		}

		return scale(rgba, region, c.Width, c.Height)
	}

	// Contain: the largest size within the target that keeps the aspect
	// ratio, never larger than the source.
	ratio := 1.0
	if c.Width > 0 {
		ratio = min(ratio, float64(c.Width)/float64(sw))
	}
	if c.Height > 0 {
		ratio = min(ratio, float64(c.Height)/float64(sh))
	}
	w := max(1, int(math.Round(float64(sw)*ratio)))
	h := max(1, int(math.Round(float64(sh)*ratio)))

	return scale(rgba, rgba.Bounds(), w, h)
}

// span is the source pixels that make up one destination pixel, and how
// much each one counts.
type span struct {
	start   int
	weights []float64
}

// spans returns, for each of n destination pixels, the source pixels between
// from and to that it covers, weighted by how much of each it covers. It's a
// box filter: an average when shrinking, and close to linear interpolation
// when enlarging.
func spans(from, to, n int) []span {
	out := make([]span, n)
	step := float64(to-from) / float64(n)
	for i := range out {
		lo, hi := float64(i)*step, float64(i+1)*step
		if step < 1 {
			// Enlarging: cover one source pixel around the center.
			center := (lo + hi) / 2
			lo, hi = center-0.5, center+0.5
		}
		first := max(0, int(math.Floor(lo)))
		last := min(to-from-1, int(math.Ceil(hi))-1)
		weights := make([]float64, 0, last-first+1)
		var total float64
		for j := first; j <= last; j++ {
			weight := math.Min(hi, float64(j+1)) - math.Max(lo, float64(j))
			if weight < 0 {
				weight = 0
			}
			weights = append(weights, weight)
			total += weight
		}
		if total == 0 {
			weights, total = []float64{1}, 1
			last = first
		}
		for k := range weights {
			weights[k] /= total
		}
		out[i] = span{start: from + first, weights: weights}
	}

	return out
}

// scale resamples region of src to w by h pixels in two passes, first across
// then down. src is premultiplied, so averaging keeps transparent edges clean.
func scale(src *image.RGBA, region image.Rectangle, w, h int) *image.RGBA {
	columns := spans(region.Min.X, region.Max.X, w)
	rows := spans(region.Min.Y, region.Max.Y, h)

	// Across: each source row in the region becomes w pixels.
	across := make([]float64, region.Dy()*w*4)
	for y := 0; y < region.Dy(); y++ {
		line := src.Pix[(region.Min.Y+y-src.Rect.Min.Y)*src.Stride:]
		for x, s := range columns {
			var px [4]float64
			for k, weight := range s.weights {
				offset := (s.start + k - src.Rect.Min.X) * 4
				for c := range 4 {
					px[c] += float64(line[offset+c]) * weight
				}
			}
			copy(across[(y*w+x)*4:], px[:])
		}
	}

	// Down: each column of the intermediate image becomes h pixels.
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y, s := range rows {
		for x := 0; x < w; x++ {
			var px [4]float64
			for k, weight := range s.weights {
				offset := ((s.start+k-region.Min.Y)*w + x) * 4
				for c := range 4 {
					px[c] += across[offset+c] * weight
				}
			}
			i := dst.PixOffset(x, y)
			for c := range 4 {
				dst.Pix[i+c] = uint8(math.Max(0, math.Min(255, math.Round(px[c]))))
			}
		}
	}

	return dst
}

// encode writes img to w as format (jpg or png). A JPEG has no transparency,
// so transparent pixels become white.
func encode(w io.Writer, img *image.RGBA, format string, quality int) error {
	if format == "png" {
		return png.Encode(w, img)
	}

	opaque := image.NewRGBA(img.Bounds())
	for i := 0; i < len(img.Pix); i += 4 {
		// Premultiplied colour over white: c + 255 - alpha.
		alpha := img.Pix[i+3]
		for c := range 3 {
			opaque.Pix[i+c] = img.Pix[i+c] + (255 - alpha)
		}
		opaque.Pix[i+3] = 255
	}
	if quality == 0 {
		quality = 85
	}

	return jpeg.Encode(w, opaque, &jpeg.Options{Quality: quality})
}

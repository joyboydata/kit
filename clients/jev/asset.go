package jev

import (
	"encoding/base64"
	"fmt"
	"strings"
)

// Image is one image asset in a System One request. The Reference is the
// placeholder string written wherever the image belongs — as a whole value
// or inside a longer string in state, instructions, or criteria — and the
// bytes travel once in the top-level assets map.
//
// Keep references short but unguessable (a UUID per image per request is the
// API's recommendation) so they can't match ordinary text by accident.
// References match plain text anywhere in the request's strings; object keys
// (question IDs, Choice option names) are never replaced.
//
// v1 sends images as base64 JSON. Multipart upload follows when an
// image-heavy caller needs it.
type Image struct {
	// Reference is the placeholder written in state/instructions/criteria.
	// At most 1024 bytes of UTF-8, not empty or only whitespace.
	Reference string
	// Format is the image format: png, jpg, or jpeg (lowercase).
	Format string
	// Data is the raw image bytes.
	Data []byte
}

// ImageFromBytes builds an image asset from raw bytes.
func ImageFromBytes(reference, format string, data []byte) Image {
	return Image{Reference: reference, Format: strings.ToLower(format), Data: data}
}

// Ref returns the placeholder to embed in state, instructions, or criteria.
func (im Image) Ref() string { return im.Reference }

// asset is the API's wire shape for one image.
type asset struct {
	Type       string `json:"type,omitempty"`
	Format     string `json:"format,omitempty"`
	DataBase64 string `json:"data_base64,omitempty"`
}

// toAsset encodes the image for the request's assets map.
func (im Image) toAsset() asset {
	return asset{
		Type:       "image",
		Format:     im.Format,
		DataBase64: base64.StdEncoding.EncodeToString(im.Data),
	}
}

// validateImage enforces the API's reference and format rules client-side.
func validateImage(im Image) error {
	if strings.TrimSpace(im.Reference) == "" {
		return fmt.Errorf("jev: image reference must not be empty or whitespace-only")
	}
	if len(im.Reference) > 1024 {
		return fmt.Errorf("jev: image reference must be at most 1024 bytes, got %d", len(im.Reference))
	}
	switch im.Format {
	case "png", "jpg", "jpeg":
	default:
		return fmt.Errorf("jev: image %q: format must be png, jpg, or jpeg, got %q", im.Reference, im.Format)
	}
	if len(im.Data) == 0 {
		return fmt.Errorf("jev: image %q: data must not be empty", im.Reference)
	}
	return nil
}

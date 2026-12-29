package utils

import (
	"strings"

	"github.com/gosimple/slug"
)

// Slug returns a slugified version of the input string using the gosimple/slug package.
func Slug(in string) string {
	return slug.Make(in)
}

// SlugWithDots returns a slugified version of the input string, replacing dashes with dots.
func SlugWithDots(in string) string {
	return strings.ReplaceAll(slug.Make(in), "-", ".")
}

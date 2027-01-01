package utils

import "testing"

func TestSlug(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input string
		want  string
	}{
		{"this.is.a.test", "this-is-a-test"},
		{"Hello World", "hello-world"},
		{"this_is_a_test", "this_is_a_test"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			t.Parallel()
			if got := Slug(tt.input); got != tt.want {
				t.Errorf("Slug(%q) = %q; want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestSlugWithDots(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input string
		want  string
	}{
		{"this.is.a.test", "this.is.a.test"},
		{"Hello World", "hello.world"},
		{"this-is-a-test", "this.is.a.test"},
		{"this_is_a_test", "this_is_a_test"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			t.Parallel()

			if got := SlugWithDots(tt.input); got != tt.want {
				t.Errorf("SlugWithDots(%q) = %q; want %q", tt.input, got, tt.want)
			}
		})
	}
}

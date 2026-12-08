package htmlsanitizer

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSVGSanitize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "Valid SVG with allowed attributes",
			input:    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><path d="M10 10 H 90 V 90 H 10 Z" stroke-width="2" stroke="black" fill="none"/></svg>`,
			expected: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><path d="M10 10 H 90 V 90 H 10 Z" stroke-width="2" stroke="black" fill="none"/></svg>`,
		},
		{
			name:     "SVG with disallowed attributes",
			input:    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100" onclick="alert('test')"><path d="M10 10 H 90 V 90 H 10 Z" stroke-width="2" stroke="black" fill="none"/></svg>`,
			expected: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><path d="M10 10 H 90 V 90 H 10 Z" stroke-width="2" stroke="black" fill="none"/></svg>`,
		},
		{
			name:     "SVG with unsupported elements",
			input:    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><script>alert('test')</script></svg>`,
			expected: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"></svg>`,
		},
		{
			name:     "Empty SVG",
			input:    `<svg xmlns="http://www.w3.org/2000/svg"></svg>`,
			expected: `<svg xmlns="http://www.w3.org/2000/svg"></svg>`,
		},
		{
			name:     "SVG with extra whitespace",
			input:    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">   <path d="M10 10 H 90 V 90 H 10 Z" stroke-width="2" stroke="black" fill="none"/>   </svg>`,
			expected: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">   <path d="M10 10 H 90 V 90 H 10 Z" stroke-width="2" stroke="black" fill="none"/>   </svg>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			result := SanitizeSVG(tt.input)
			assert.Equal(t, tt.expected, result, tt.name)
		})
	}
}

func TestSVGSanitizeFabricOutput(t *testing.T) {
	t.Parallel()

	result := SanitizeSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 900 350">
  <g transform="matrix(1 0 0 1 100 100)">
    <rect x="-50" y="-20" width="100" height="40" style="stroke: rgb(59, 130, 246); stroke-width: 1; fill: rgb(147, 197, 253); opacity: 1;"/>
    <circle cx="0" cy="0" r="20" fill="#fca5a5"/>
    <text font-family="Arial" font-size="24" style="fill: #000000; white-space: pre;">Approved</text>
  </g>
  <script>alert('unsafe')</script>
  <foreignObject><iframe src="https://example.com"></iframe></foreignObject>
</svg>`)

	assert.Contains(t, result, `<rect x="-50" y="-20" width="100" height="40"`)
	assert.Contains(t, result, `<circle cx="0" cy="0" r="20" fill="#fca5a5"/>`)
	assert.Contains(t, result, `<text font-family="Arial" font-size="24"`)
	assert.Contains(t, result, `Approved</text>`)
	assert.NotContains(t, result, "script")
	assert.NotContains(t, result, "foreignObject")
	assert.NotContains(t, result, "iframe")
}

func TestSVGSanitizeRemovesUnsafeStylesAndURLs(t *testing.T) {
	t.Parallel()

	result := SanitizeSVG(
		`<svg xmlns="http://www.w3.org/2000/svg"><rect width="10" height="10" style="fill: url(https://example.com/track); stroke: red; opacity: expression(alert(1))"/><image href="https://example.com/image.png" width="10" height="10"/></svg>`,
	)

	assert.Contains(t, result, `stroke: red`)
	assert.NotContains(t, result, "url(")
	assert.NotContains(t, result, "expression")
	assert.NotContains(t, result, "example.com")
}

func TestSVGSanitizeAllowsInternalStampImages(t *testing.T) {
	t.Parallel()

	result := SanitizeSVG(
		`<svg xmlns="http://www.w3.org/2000/svg"><image x="0" y="0" width="100" height="40" xlink:href="/api/filestore/jobs/logo.png"/></svg>`,
	)

	assert.Contains(t, result, `xlink:href="/api/filestore/jobs/logo.png"`)
}

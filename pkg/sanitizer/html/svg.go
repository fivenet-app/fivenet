package htmlsanitizer

import (
	"regexp"
	"strings"
	"sync"

	"github.com/microcosm-cc/bluemonday"
)

var (
	svgColorPattern          = regexp.MustCompile(`(?i)^(?:none|transparent|currentcolor|#[0-9a-f]{3,8}|[a-z]+|rgba?\([0-9., %]+\))$`)
	svgPaintPattern          = regexp.MustCompile(`(?i)^(?:none|transparent|currentcolor|#[0-9a-f]{3,8}|[a-z]+|rgba?\([0-9., %]+\)|url\(#[a-z][a-z0-9_-]*\))$`)
	svgNumberPattern         = regexp.MustCompile(`^[+-]?(?:\d*\.\d+|\d+\.?)(?:[eE][+-]?\d+)?(?:px|%)?$`)
	svgNumberListPattern     = regexp.MustCompile(`^[+-]?(?:\d*\.\d+|\d+\.?)(?:[eE][+-]?\d+)?(?:[ ,]+[+-]?(?:\d*\.\d+|\d+\.?)(?:[eE][+-]?\d+)?)*$`)
	svgDashArrayPattern      = regexp.MustCompile(`^(?:none|[+-]?(?:\d*\.\d+|\d+\.?)(?:[eE][+-]?\d+)?(?:[ ,]+[+-]?(?:\d*\.\d+|\d+\.?)(?:[eE][+-]?\d+)?)*$)`)
	svgViewBoxPattern        = regexp.MustCompile(`^[+-]?(?:\d*\.\d+|\d+\.?)(?:[eE][+-]?\d+)?(?:[ ,]+[+-]?(?:\d*\.\d+|\d+\.?)(?:[eE][+-]?\d+)?){3}$`)
	svgTransformPattern      = regexp.MustCompile(`^(?:(?:matrix|translate|scale|rotate|skewX|skewY)\([0-9eE+., -]+\)\s*)+$`)
	svgIdentifierPattern     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
	svgFontFamilyPattern     = regexp.MustCompile(`^[A-Za-z0-9 .,'"-]+$`)
	svgImagePathPattern      = regexp.MustCompile(`^/api/filestore/[A-Za-z0-9._/-]+$`)
	svgPatternUnitsPattern   = regexp.MustCompile(`^(?:userSpaceOnUse|objectBoundingBox)$`)
	svgFontStylePattern      = regexp.MustCompile(`^(?:normal|italic|oblique)$`)
	svgFontWeightPattern     = regexp.MustCompile(`^(?:normal|bold|[1-9]00)$`)
	svgTextAnchorPattern     = regexp.MustCompile(`^(?:start|middle|end)$`)
	svgStrokeLinecapPattern  = regexp.MustCompile(`^(?:butt|round|square)$`)
	svgStrokeLinejoinPattern = regexp.MustCompile(`^(?:miter|round|bevel)$`)
	svgFillRulePattern       = regexp.MustCompile(`^(?:nonzero|evenodd)$`)
)

var (
	sanitizerSVG *bluemonday.Policy

	// sanitizerOnce ensures the sanitizer policy is initialized only once.
	sanitizerSVGOnce sync.Once
)

func setupSanitizerSVG() {
	sanitizerSVG = bluemonday.UGCPolicy()

	// This is intentionally an allowlist for the SVG Fabric exports. In
	// particular, do not allow foreignObject, script, links, external URLs, or
	// unrestricted CSS: stamp SVG is inserted into the application with v-html.
	sanitizerSVG.AllowElements(
		"svg", "g", "defs", "pattern",
		"path", "rect", "circle", "ellipse", "polygon", "polyline", "line",
		"text", "tspan", "image",
	)

	sanitizerSVG.AllowAttrs("xmlns", "xmlns:xlink").
		OnElements("svg")
	sanitizerSVG.AllowAttrs("viewBox").Matching(svgViewBoxPattern).OnElements("svg")
	sanitizerSVG.AllowAttrs("width", "height").Matching(svgNumberPattern).OnElements("svg", "rect", "image", "pattern")
	sanitizerSVG.AllowAttrs("transform").Matching(svgTransformPattern).OnElements("g", "path", "rect", "circle", "ellipse", "polygon", "polyline", "line", "text", "tspan", "image", "pattern")
	sanitizerSVG.AllowAttrs("id").Matching(svgIdentifierPattern).OnElements("g", "defs", "pattern")
	sanitizerSVG.AllowAttrs("x", "y", "x1", "x2", "y1", "y2", "cx", "cy", "r", "rx", "ry", "dx", "dy").Matching(svgNumberPattern).OnElements("rect", "circle", "ellipse", "line", "text", "tspan", "image")
	sanitizerSVG.AllowAttrs("points").Matching(svgNumberListPattern).OnElements("polygon", "polyline")
	sanitizerSVG.AllowAttrs("d").OnElements("path")
	sanitizerSVG.AllowAttrs("patternUnits").Matching(svgPatternUnitsPattern).OnElements("pattern")
	sanitizerSVG.AllowAttrs("preserveAspectRatio").OnElements("image")
	sanitizerSVG.AllowAttrs("href", "xlink:href").Matching(svgImagePathPattern).OnElements("image")
	sanitizerSVG.AllowAttrs("font-family").Matching(svgFontFamilyPattern).OnElements("text", "tspan")
	sanitizerSVG.AllowAttrs("font-size").Matching(svgNumberPattern).OnElements("text", "tspan")
	sanitizerSVG.AllowAttrs("font-style").Matching(svgFontStylePattern).OnElements("text", "tspan")
	sanitizerSVG.AllowAttrs("font-weight").Matching(svgFontWeightPattern).OnElements("text", "tspan")
	sanitizerSVG.AllowAttrs("text-anchor").Matching(svgTextAnchorPattern).OnElements("text", "tspan")
	sanitizerSVG.AllowAttrs("fill", "stroke").Matching(svgPaintPattern).OnElements("path", "rect", "circle", "ellipse", "polygon", "polyline", "line", "text", "tspan")
	sanitizerSVG.AllowAttrs("stroke-width", "stroke-dashoffset", "stroke-miterlimit", "opacity", "fill-opacity", "stroke-opacity").Matching(svgNumberPattern).OnElements("path", "rect", "circle", "ellipse", "polygon", "polyline", "line", "text", "tspan")
	sanitizerSVG.AllowAttrs("stroke-dasharray").Matching(svgDashArrayPattern).OnElements("path", "rect", "circle", "ellipse", "polygon", "polyline", "line")
	sanitizerSVG.AllowAttrs("stroke-linecap").Matching(svgStrokeLinecapPattern).OnElements("path", "rect", "circle", "ellipse", "polygon", "polyline", "line")
	sanitizerSVG.AllowAttrs("stroke-linejoin").Matching(svgStrokeLinejoinPattern).OnElements("path", "rect", "circle", "ellipse", "polygon", "polyline", "line")
	sanitizerSVG.AllowAttrs("fill-rule").Matching(svgFillRulePattern).OnElements("path", "rect", "circle", "ellipse", "polygon", "polyline", "line", "text", "tspan")

	// Fabric serializes paints and strokes as inline styles. Each property is
	// constrained independently so unsafe CSS (notably url() and expressions)
	// cannot survive sanitization.
	sanitizerSVG.AllowStyles("fill", "stroke").Matching(svgPaintPattern).Globally()
	sanitizerSVG.AllowStyles("stroke-width", "stroke-dashoffset", "stroke-miterlimit", "opacity", "fill-opacity", "stroke-opacity").Matching(svgNumberPattern).Globally()
	sanitizerSVG.AllowStyles("stroke-dasharray").Matching(svgDashArrayPattern).Globally()
	sanitizerSVG.AllowStyles("stroke-linecap").Matching(svgStrokeLinecapPattern).Globally()
	sanitizerSVG.AllowStyles("stroke-linejoin").Matching(svgStrokeLinejoinPattern).Globally()
	sanitizerSVG.AllowStyles("fill-rule").Matching(svgFillRulePattern).Globally()
	sanitizerSVG.AllowStyles("visibility").Matching(regexp.MustCompile(`^(?:visible|hidden)$`)).Globally()
	sanitizerSVG.AllowStyles("font-family").Matching(svgFontFamilyPattern).OnElements("text", "tspan")
	sanitizerSVG.AllowStyles("font-size").Matching(svgNumberPattern).OnElements("text", "tspan")
	sanitizerSVG.AllowStyles("font-style").Matching(svgFontStylePattern).OnElements("text", "tspan")
	sanitizerSVG.AllowStyles("font-weight").Matching(svgFontWeightPattern).OnElements("text", "tspan")
	sanitizerSVG.AllowStyles("white-space").Matching(regexp.MustCompile(`^(?:pre|normal)$`)).OnElements("text", "tspan")
}

func SanitizeSVG(in string) string {
	sanitizerSVGOnce.Do(setupSanitizerSVG)

	out := sanitizerSVG.Sanitize(in)

	return strings.Replace(out, "viewbox=\"", "viewBox=\"", 1)
}

package handlers

import (
	"strings"
	"testing"
)

func TestRenderTrustBadgeSVG(t *testing.T) {
	svg := RenderTrustBadgeSVG("GeoHost", "LIVE <script>", "#16a34a")
	if !strings.HasPrefix(svg, "<svg ") || !strings.HasSuffix(svg, "</svg>") {
		t.Fatalf("expected valid svg wrapper: %s", svg)
	}
	if strings.Contains(svg, "<script>") {
		t.Fatalf("SVG must escape HTML characters to prevent XSS: %s", svg)
	}
	if !strings.Contains(svg, "LIVE &lt;script&gt;") {
		t.Fatalf("expected escaped label text: %s", svg)
	}
}

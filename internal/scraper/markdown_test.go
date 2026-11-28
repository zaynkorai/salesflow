package scraper

import (
	"strings"
	"testing"
)

func TestHTMLToMarkdown(t *testing.T) {
	input := `<html><head><style>body{color:red}</style><script>alert(1)</script></head><body><h1>Hello World</h1><p>Visit <a href="https://example.com">Example</a>.</p><ul><li>Item 1</li><li>Item 2</li></ul></body></html>`
	got := HTMLToMarkdown(input)

	for _, want := range []string{"# Hello World", "[Example](https://example.com)", "- Item 1", "- Item 2"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in output:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"alert(1)", "color:red"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("did not expect %q in output:\n%s", unwanted, got)
		}
	}
}

package email

import (
	"bytes"
	_ "embed"
	"html/template"
	"time"
)

//go:embed templates/layout.html
var layoutSource string

var layoutTmpl = template.Must(template.New("layout").Parse(layoutSource))

// TemplateData fills the shared branded email layout (templates/layout.html).
// CTAURL and InfoNote are optional — leaving them empty hides those sections.
type TemplateData struct {
	Title        string
	Subtitle     string
	Body         template.HTML
	InfoNote     template.HTML
	CTALabel     string
	CTAURL       string
	AssetBaseURL string
	Year         int
}

// Render fills the shared layout with the given data and returns the final HTML.
func Render(data TemplateData) (string, error) {
	if data.Year == 0 {
		data.Year = time.Now().Year()
	}
	var buf bytes.Buffer
	if err := layoutTmpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

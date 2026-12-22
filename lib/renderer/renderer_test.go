package renderer

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Zomato/espresso/lib/browser_manager"
	"github.com/Zomato/espresso/lib/templatestore"
	"github.com/Zomato/espresso/lib/workerpool"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetHtmlPdf(t *testing.T) {
	ctx := context.Background()
	if os.Getenv("ROD_BROWSER_BIN") == "" {
		browserPath, found := launcher.LookPath()
		require.True(t, found, "no Chrome or Chromium found; install one or set ROD_BROWSER_BIN")
		t.Setenv("ROD_BROWSER_BIN", browserPath)
	}
	err := browser_manager.Init(ctx, 1)
	require.NoError(t, err, "browser failed to start")
	concurrency := 2

	workerpool.Initialize(concurrency,
		time.Duration(
			200,
		)*time.Millisecond,
	)

	browser_manager.SetAllowedDomains([]string{"cdn-icons-png.flaticon.com"})
	t.Cleanup(func() { browser_manager.SetAllowedDomains(nil) })

	tests := []struct {
		name        string
		input       *GetHtmlPdfInput
		wantErr     bool
		description string
	}{
		{
			name: "basic_template",
			input: &GetHtmlPdfInput{
				TemplateRequest: templatestore.GetTemplateRequest{
					TemplateBytes: []byte(`<html><body><h1>{{.title}}</h1><img src="{{.logo}}"/></body></html>`),
				},
				Data: []byte(`{"title":"Test Document","logo":"https://cdn-icons-png.flaticon.com/512/3135/3135715.png"}`),
				ViewPort: &browser_manager.ViewportConfig{
					Width:             794,
					Height:            1124,
					DeviceScaleFactor: 1.0,
				},
				PdfParams: &proto.PagePrintToPDF{
					PrintBackground: true,
					MarginTop:       float64Ptr(0.4),
					MarginBottom:    float64Ptr(0.4),
				},
			},
			wantErr:     false,
			description: "Should generate PDF from basic template",
		},
		{
			name: "disallowed_domain_blocked_by_browser",
			input: &GetHtmlPdfInput{
				TemplateRequest: templatestore.GetTemplateRequest{
					// URL embedded directly in HTML (not in data), so prefetch
					// skips it and the browser is what actually attempts the
					// fetch — the hijack router should block it and the PDF
					// should still render successfully without the image.
					TemplateBytes: []byte(`<html><body><h1>{{.title}}</h1><img src="https://evil.example.com/pixel.png"/></body></html>`),
				},
				Data: []byte(`{"title":"Blocked Image Test"}`),
				ViewPort: &browser_manager.ViewportConfig{
					Width:             794,
					Height:            1124,
					DeviceScaleFactor: 1.0,
				},
				PdfParams: &proto.PagePrintToPDF{
					PrintBackground: true,
					MarginTop:       float64Ptr(0.4),
					MarginBottom:    float64Ptr(0.4),
				},
			},
			wantErr:     false,
			description: "Browser should block non-allowlisted domain but still render the PDF",
		},
		{
			name: "invalid_template",
			input: &GetHtmlPdfInput{
				TemplateRequest: templatestore.GetTemplateRequest{
					TemplateBytes: []byte(`<html><body><h1>{{.title}</h1></body></html>`), // Invalid template syntax - missing closing brace
				},
				Data: []byte(`{"title":"Test Document"}`),
				ViewPort: &browser_manager.ViewportConfig{
					Width:             794,
					Height:            1124,
					DeviceScaleFactor: 1.0,
				},
				PdfParams: &proto.PagePrintToPDF{
					PrintBackground: true,
					MarginTop:       float64Ptr(0.4),
					MarginBottom:    float64Ptr(0.4),
				},
			},
			wantErr:     true,
			description: "Should fail with invalid template syntax",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pdfBytes, err := GetHtmlPdf(ctx, tt.input, nil)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
			assert.NotNil(t, pdfBytes)
			assert.True(t, len(pdfBytes) > 0, "PDF should not be empty")

			// Verify first few bytes to confirm it's a PDF
			assert.True(t, len(pdfBytes) >= 4, "PDF should be at least 4 bytes")
			assert.Equal(t, []byte("%PDF"), pdfBytes[:4])
		})
	}
}

func float64Ptr(v float64) *float64 {
	return &v
}

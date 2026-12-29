package renderer

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func imageMetadata(images map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"metadata": map[string]interface{}{"images": images}}
}

func TestAddImagesFromMetaData(t *testing.T) {
	const a = "https://cdn.example.com/a.png"
	const b = "https://cdn.example.com/b.png"
	const bigger = a + "?size=large"
	const smallData = "data:image/png;base64,U01BTEw="
	const bigData = "data:image/png;base64,TEFSR0U="
	tests := []struct {
		name string
		html string
		data map[string]interface{}
		want string
	}{
		{"nil metadata", a, nil, a},
		{"malformed metadata", a, map[string]interface{}{"metadata": "invalid"}, a},
		{"malformed image map", a, map[string]interface{}{"metadata": map[string]interface{}{"images": []string{a}}}, a},
		{"empty image map", a, imageMetadata(nil), a},
		{"non-string value", a, imageMetadata(map[string]interface{}{a: 1}), a},
		{"single repeated URL", a + " " + a, imageMetadata(map[string]interface{}{a: smallData}), smallData + " " + smallData},
		{"multiple URLs", a + " " + b + " " + a, imageMetadata(map[string]interface{}{a: smallData, b: bigData}), smallData + " " + bigData + " " + smallData},
		{"empty URL ignored", a, imageMetadata(map[string]interface{}{"": bigData, a: smallData}), smallData},
		{"overlapping URL", bigger + " " + a, imageMetadata(map[string]interface{}{a: smallData, bigger: bigData}), bigData + " " + smallData},
		{"unfetched longer URL", bigger + " " + a, imageMetadata(map[string]interface{}{a: smallData, bigger: bigger}), bigger + " " + smallData},
		{"no cascading replacements", a + " " + b, imageMetadata(map[string]interface{}{a: b, b: bigData}), b + " " + bigData},
		{"unmatched URL", b, imageMetadata(map[string]interface{}{a: smallData}), b},
		{"empty HTML", "", imageMetadata(map[string]interface{}{a: smallData, b: bigData}), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Repeat overlapping-key cases to catch dependence on randomized map order.
			for i := 0; i < 100; i++ {
				if got := AddImagesFromMetaData(context.Background(), tt.html, tt.data); got != tt.want {
					t.Fatalf("got %q, want %q", got, tt.want)
				}
			}
		})
	}
}

var renderedImages string

func BenchmarkAddImagesFromMetaData(b *testing.B) {
	for _, count := range []int{0, 1, 8, 32, 64} {
		b.Run(fmt.Sprintf("images_%d", count), func(b *testing.B) {
			images := make(map[string]interface{}, count)
			var html, want strings.Builder
			// 16 KiB surrounding markup, and 128 KiB encoded image payload per URL.
			markup := strings.Repeat("<p>Invoice line item</p>", 744)
			html.WriteString(markup)
			want.WriteString(markup)
			for i := 0; i < count; i++ {
				url := fmt.Sprintf("https://cdn.example.com/assets/%03d.png", i)
				uri := "data:image/png;base64," + strings.Repeat("YWJj", 32768)
				images[url] = uri
				html.WriteString("<img src=\"" + url + "\">")
				want.WriteString("<img src=\"" + uri + "\">")
			}
			input := html.String()
			data := imageMetadata(images)
			if got := AddImagesFromMetaData(context.Background(), input, data); got != want.String() {
				b.Fatal("incorrect output")
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				renderedImages = AddImagesFromMetaData(context.Background(), input, data)
			}
		})
	}
}

func BenchmarkAddImagesFromMetaDataNoMatch(b *testing.B) {
	images := make(map[string]interface{}, 32)
	for i := 0; i < 32; i++ {
		url := fmt.Sprintf("https://cdn.example.com/assets/%03d.png", i)
		images[url] = "data:image/png;base64," + strings.Repeat("YWJj", 32768)
	}
	input := strings.Repeat("<p>Invoice line item</p>", 744)
	data := imageMetadata(images)
	if got := AddImagesFromMetaData(context.Background(), input, data); got != input {
		b.Fatal("incorrect output")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		renderedImages = AddImagesFromMetaData(context.Background(), input, data)
	}
}

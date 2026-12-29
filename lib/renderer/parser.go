package renderer

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"text/template"
)

var bufferPool = sync.Pool{
	New: func() interface{} {
		return new(bytes.Buffer)
	},
}

func ExecuteTemplate(ctx context.Context, templateFile *template.Template, data map[string]interface{}) (string, error) {

	// Validate template and data
	if templateFile == nil {
		return "", fmt.Errorf("template file is nil")
	}

	// Get buffer from pool
	buf := bufferPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer bufferPool.Put(buf)

	// Execute template with buffered writer
	if err := templateFile.Execute(buf, data); err != nil {
		return "", fmt.Errorf("failed to execute template: %w", err)
	}

	return buf.String(), nil
}

func AddImagesFromMetaData(ctx context.Context, htmlContent string, unmarshaledData map[string]interface{}) string {
	metadata, ok := unmarshaledData["metadata"].(map[string]interface{})
	if !ok {
		return htmlContent
	}
	images, ok := metadata["images"].(map[string]interface{})
	if !ok {
		return htmlContent
	}

	if len(images) <= 1 {
		for url, dataURI := range images {
			if replacement, ok := dataURI.(string); ok && url != "" {
				return strings.ReplaceAll(htmlContent, url, replacement)
			}
		}
		return htmlContent
	}

	// Match longer URLs first so a URL with a query string is not partially
	// replaced by its shorter prefix. Ignore empty keys, which are not URLs,
	// and mappings absent from the original HTML.
	var urls []string
	for url, dataURI := range images {
		if _, ok := dataURI.(string); ok && url != "" && strings.Contains(htmlContent, url) {
			urls = append(urls, url)
		}
	}
	switch len(urls) {
	case 0:
		return htmlContent
	case 1:
		return strings.ReplaceAll(htmlContent, urls[0], images[urls[0]].(string))
	}
	sort.Slice(urls, func(i, j int) bool {
		if len(urls[i]) != len(urls[j]) {
			return len(urls[i]) > len(urls[j])
		}
		return urls[i] < urls[j]
	})
	replacements := make([]string, 0, 2*len(urls))
	for _, url := range urls {
		replacements = append(replacements, url, images[url].(string))
	}

	// Replace against the original HTML rather than copying the increasingly large
	// document for each embedded image. Do not scan replacement values again.
	var result strings.Builder
	result.Grow(len(htmlContent))
	// strings.Builder's Write and WriteString never return an error.
	_, _ = strings.NewReplacer(replacements...).WriteString(&result, htmlContent)
	return result.String()
}

package generateDoc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zomato/espresso/lib/templatestore"
)

// Retain real disk readers until the assertions, so a GC finalizer cannot mask
// an input that SignPDF failed to close.
type trackedDiskStore struct {
	templatestore.DiskTemplateStorage
	readers []*os.File
}

func (s *trackedDiskStore) GetDocument(ctx context.Context, req *templatestore.GetDocumentRequest) (io.Reader, error) {
	reader, err := s.DiskTemplateStorage.GetDocument(ctx, req)
	if err == nil {
		s.readers = append(s.readers, reader.(*os.File))
	}
	return reader, err
}

func TestSignPDFClosesDiskInputs(t *testing.T) {
	const requests = 128
	for _, tc := range []struct {
		name string
		fail bool
	}{
		{"success", false},
		{"output_error", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			inputPath := filepath.Join(dir, "input.pdf")
			input := []byte("%PDF-1.4\nunsigned pass-through fixture\n")
			if err := os.WriteFile(inputPath, input, 0600); err != nil {
				t.Fatal(err)
			}
			store := &trackedDiskStore{}
			var adapter templatestore.StorageAdapter = store
			t.Cleanup(func() {
				for _, f := range store.readers {
					_ = f.Close()
				}
			})
			before, beforeErr := os.ReadDir("/proc/self/fd")
			for i := 0; i < requests; i++ {
				outputPath := filepath.Join(dir, "output.pdf")
				if tc.fail {
					outputPath = "" // DiskTemplateStorage.PutDocument returns an error.
				}
				err := SignPDF(context.Background(), &SignPDFDto{
					InputFilePath:  inputPath,
					OutputFilePath: outputPath,
					SignParams:     &SignParams{SignPdf: false},
				}, &adapter)
				if (err != nil) != tc.fail {
					t.Fatalf("request %d: unexpected error: %v", i, err)
				}
				if !tc.fail {
					got, err := os.ReadFile(outputPath)
					if err != nil || !bytes.Equal(got, input) {
						t.Fatalf("request %d: output mismatch: %v", i, err)
					}
				}
			}
			if len(store.readers) != requests {
				t.Fatalf("got %d input readers, want %d", len(store.readers), requests)
			}
			open := 0
			for _, f := range store.readers {
				_, err := f.Stat()
				if err == nil {
					open++
				} else if !errors.Is(err, os.ErrClosed) {
					t.Fatalf("unexpected Stat error: %v", err)
				}
			}
			// On Linux, also report the actual process descriptor count; the
			// portable assertion uses the individual file handles above.
			if after, err := os.ReadDir("/proc/self/fd"); beforeErr == nil && err == nil {
				t.Logf("process descriptors: before=%d after=%d delta=%d", len(before), len(after), len(after)-len(before))
			}
			t.Logf("open input handles after %d requests: %d", requests, open)
			if open != 0 {
				t.Fatalf("%d input handles were not closed", open)
			}
		})
	}
}

func TestSignPDFSupportsNonClosingStreamInput(t *testing.T) {
	input := []byte("%PDF-1.4\nunsigned pass-through fixture\n")
	var adapter templatestore.StorageAdapter = &templatestore.StreamStorage{}
	req := &SignPDFDto{
		InputFileBytes: input,
		SignParams:     &SignParams{SignPdf: false},
	}
	if err := SignPDF(context.Background(), req, &adapter); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(req.OutputFileBytes, input) {
		t.Fatal("stream output did not match input")
	}
}

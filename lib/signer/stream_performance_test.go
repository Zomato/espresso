package signer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/digitorus/pdf"
	"github.com/digitorus/pkcs7"
)

// Build a PDF with real xref offsets and a valid page content stream. The
// repeated comments make the document large without affecting rendering.
func signingFixture(payload int) []byte {
	var b bytes.Buffer
	fmt.Fprintln(&b, "%PDF-1.4")
	offsets := []int{0}
	object := func(s string) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offsets)-1, s)
	}
	object("<< /Type /Catalog /Pages 2 0 R >>")
	object("<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	object("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> /Contents 4 0 R >>")
	line := []byte("% padded content for signing performance measurement\n")
	content := bytes.Repeat(line, payload/len(line))
	offsets = append(offsets, b.Len())
	fmt.Fprintf(&b, "4 0 obj\n<< /Length %d >>\nstream\n", len(content))
	b.Write(content)
	fmt.Fprint(&b, "\nendstream\nendobj\n")
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f\r\n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n\r\n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return b.Bytes()
}

func signingTestCredentials(tb testing.TB) (*x509.Certificate, *rsa.PrivateKey) {
	tb.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		tb.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Signing test"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		tb.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		tb.Fatal(err)
	}
	return cert, key
}

var signatureRange = regexp.MustCompile(`/ByteRange\s*\[([0-9]+)\s+([0-9]+)\s+([0-9]+)\s+([0-9]+)\]`)

// Verify the detached CMS signature against both PDF ByteRange segments.
func verifySignedFixture(t *testing.T, original, signed []byte, cert *x509.Certificate) {
	t.Helper()
	if !bytes.HasPrefix(signed, original) || len(signed) <= len(original) {
		t.Fatal("signed PDF does not preserve its source bytes")
	}
	if _, err := pdf.NewReader(bytes.NewReader(signed), int64(len(signed))); err != nil {
		t.Fatalf("signed PDF cannot be parsed: %v", err)
	}
	m := signatureRange.FindSubmatch(signed[len(original):])
	if len(m) != 5 {
		t.Fatal("missing signature ByteRange")
	}
	var r [4]int
	for i := range r {
		v, err := strconv.Atoi(string(m[i+1]))
		if err != nil {
			t.Fatal(err)
		}
		r[i] = v
	}
	if r[0] != 0 || r[1] <= len(original) || r[2] <= r[1]+2 || r[2] > len(signed) || r[3] != len(signed)-r[2] || signed[r[1]] != '<' || signed[r[2]-1] != '>' {
		t.Fatalf("invalid ByteRange: %v", r)
	}
	der, err := hex.DecodeString(string(signed[r[1]+1 : r[2]-1]))
	if err != nil {
		t.Fatal(err)
	}
	// Trim the PDF's zero-padding by decoding the first DER value rather
	// than trimming bytes from the actual signature.
	var value asn1.RawValue
	if _, err := asn1.Unmarshal(der, &value); err != nil {
		t.Fatal(err)
	}
	p7, err := pkcs7.Parse(value.FullBytes)
	if err != nil {
		t.Fatal(err)
	}
	if len(p7.Certificates) != 1 || !p7.Certificates[0].Equal(cert) {
		t.Fatal("unexpected signing certificate")
	}
	p7.Content = append(append([]byte(nil), signed[:r[1]]...), signed[r[2]:]...)
	if err := p7.Verify(); err != nil {
		t.Fatalf("detached signature verification failed: %v", err)
	}
}

// Do not expose BytesReader's WriterTo or seeking methods.
type signingStream struct{ io.Reader }

type failingSigningStream struct{}

func (failingSigningStream) Read([]byte) (int, error) { return 0, errors.New("read failed") }

func TestSignPdfStreamReaderCompatibility(t *testing.T) {
	cert, key := signingTestCredentials(t)
	original := signingFixture(128 << 10)
	for _, mode := range []string{"memory", "offset", "stream", "buffer"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			var input io.Reader
			var r *bytes.Reader
			switch mode {
			case "memory":
				r = bytes.NewReader(original)
				input = r
			case "offset":
				r = bytes.NewReader(append([]byte("discarded prefix"), original...))
				if _, err := r.Seek(int64(len("discarded prefix")), io.SeekStart); err != nil {
					t.Fatal(err)
				}
				input = r
			case "stream":
				input = signingStream{bytes.NewReader(original)}
			case "buffer":
				input = bytes.NewBuffer(append([]byte(nil), original...))
			}
			before := append([]byte(nil), original...)
			signed, err := SignPdfStream(context.Background(), input, cert, key)
			if err != nil {
				t.Fatal(err)
			}
			verifySignedFixture(t, original, signed, cert)
			if !bytes.Equal(original, before) {
				t.Fatal("source PDF changed during signing")
			}
			if r != nil && r.Len() != 0 {
				t.Fatalf("input reader not consumed: %d bytes remain", r.Len())
			}
			var one [1]byte
			if n, err := input.Read(one[:]); n != 0 || err != io.EOF {
				t.Fatalf("expected EOF after signing, got %d, %v", n, err)
			}
		})
	}
}

func TestSignPdfStreamReaderErrors(t *testing.T) {
	cert, key := signingTestCredentials(t)
	for _, mode := range []string{"empty", "invalid", "past_end", "read_error"} {
		t.Run(mode, func(t *testing.T) {
			var input io.Reader
			var r *bytes.Reader
			switch mode {
			case "empty":
				r = bytes.NewReader(nil)
				input = r
			case "invalid":
				r = bytes.NewReader([]byte("not a PDF"))
				input = r
			case "past_end":
				r = bytes.NewReader([]byte("not a PDF"))
				if _, err := r.Seek(100, io.SeekStart); err != nil {
					t.Fatal(err)
				}
				input = r
			case "read_error":
				input = failingSigningStream{}
			}
			if output, err := SignPdfStream(context.Background(), input, cert, key); err == nil || output != nil {
				t.Fatalf("expected an error with no output; got %d bytes, %v", len(output), err)
			}
			if r != nil && r.Len() != 0 {
				t.Fatal("input reader not consumed on invalid PDF")
			}
			if mode == "past_end" {
				if pos, err := r.Seek(0, io.SeekCurrent); pos != 100 || err != nil {
					t.Fatalf("past-end reader moved: %d, %v", pos, err)
				}
			}
		})
	}
}

func TestSignPdfStreamLargeInput(t *testing.T) {
	cert, key := signingTestCredentials(t)
	original := signingFixture(16 << 20)
	input := bytes.NewReader(original)
	signed, err := SignPdfStream(context.Background(), input, cert, key)
	if err != nil {
		t.Fatal(err)
	}
	verifySignedFixture(t, original, signed, cert)
	if input.Len() != 0 {
		t.Fatal("large input reader not consumed")
	}
}

var signingBenchmarkOutput []byte

func BenchmarkSignPdfStreamMemory(b *testing.B) {
	cert, key := signingTestCredentials(b)
	for _, size := range []int{4 << 10, 1 << 20, 8 << 20, 16 << 20} {
		original := signingFixture(size)
		b.Run(fmt.Sprintf("bytes_%d", size), func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(original)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				out, err := SignPdfStream(context.Background(), bytes.NewReader(original), cert, key)
				if err != nil {
					b.Fatal(err)
				}
				signingBenchmarkOutput = out
			}
		})
	}
}

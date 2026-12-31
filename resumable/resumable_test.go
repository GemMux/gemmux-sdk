package resumable

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidateMagicAndMIME(t *testing.T) {
	// Valid PNG
	pngBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13}
	if mime, err := ValidateMagicAndMIME("image/png", pngBytes); err != nil || mime != "image/png" {
		t.Fatalf("expected valid image/png, got %q err=%v", mime, err)
	}

	// Valid MP3 ID3 with audio/mp3 alias
	mp3Bytes := []byte("ID3\x04\x00\x00\x00\x00\x00\x00testaudio")
	if mime, err := ValidateMagicAndMIME("audio/mp3", mp3Bytes); err != nil || mime != "audio/mp3" {
		t.Fatalf("expected valid audio/mp3, got %q err=%v", mime, err)
	}

	// Blocked Windows PE executable masquerading as image/png!
	exeBytes := []byte("MZ\x90\x00\x03\x00\x00\x00evilbinary")
	if _, err := ValidateMagicAndMIME("image/png", exeBytes); !errors.Is(err, ErrMIMESpoofing) {
		t.Fatalf("expected ErrMIMESpoofing for MZ exe, got %v", err)
	}

	// Blocked ZIP archive masquerading as application/pdf!
	zipBytes := []byte("PK\x03\x04\x14\x00\x00\x00zipbomb")
	if _, err := ValidateMagicAndMIME("application/pdf", zipBytes); !errors.Is(err, ErrMIMESpoofing) {
		t.Fatalf("expected ErrMIMESpoofing for ZIP, got %v", err)
	}

	// Cross-category mismatch: PDF bytes claiming image/jpeg!
	pdfBytes := []byte("%PDF-1.7\n1 0 obj\n")
	if _, err := ValidateMagicAndMIME("image/jpeg", pdfBytes); !errors.Is(err, ErrMIMESpoofing) {
		t.Fatalf("expected ErrMIMESpoofing for PDF-as-JPEG, got %v", err)
	}

	// Valid PDF
	if mime, err := ValidateMagicAndMIME("application/pdf", pdfBytes); err != nil || mime != "application/pdf" {
		t.Fatalf("expected valid pdf, got %q err=%v", mime, err)
	}

	// Blocked HTML XSS upload
	htmlBytes := []byte("<!DOCTYPE html><html><script>alert(1)</script></html>")
	if _, err := ValidateMagicAndMIME("text/plain", htmlBytes); !errors.Is(err, ErrMIMESpoofing) {
		t.Fatalf("expected ErrMIMESpoofing for HTML smuggling, got %v", err)
	}
}

func TestValidateMagicAndMIME_EmptyChunksRejected(t *testing.T) {
	mimes := []string{
		"",
		"application/octet-stream",
		"text/plain",
		"text/markdown",
		"text/csv",
		"application/json",
		"application/xml",
		"application/pdf",
		"image/png",
		"image/jpeg",
		"audio/mpeg",
		"audio/pcm",
		"audio/l16",
		"video/mp4",
		"application/x-msdownload",
	}

	for _, decl := range mimes {
		for _, payload := range []struct {
			name string
			data []byte
		}{
			{name: "nil", data: nil},
			{name: "empty", data: []byte{}},
		} {
			t.Run(decl+"/"+payload.name, func(t *testing.T) {
				if _, err := ValidateMagicAndMIME(decl, payload.data); !errors.Is(err, ErrMIMESpoofing) {
					t.Fatalf("ValidateMagicAndMIME(%q, %s) err = %v, want ErrMIMESpoofing", decl, payload.name, err)
				}
			})
		}
	}
}

func TestIsSafePlainText_UTF8Boundary(t *testing.T) {
	t.Run("empty slice rejected", func(t *testing.T) {
		if isSafePlainText(nil) || isSafePlainText([]byte{}) {
			t.Fatal("expected empty slice to be rejected by isSafePlainText")
		}
	})

	shortInvalid := []struct {
		name string
		data []byte
	}{
		{name: "1 invalid byte", data: []byte{0x80}},
		{name: "2 invalid bytes", data: []byte{0x80, 0x81}},
		{name: "3 invalid bytes", data: []byte{0x80, 0x81, 0x82}},
		{name: "4 invalid bytes", data: []byte{0x80, 0x81, 0x82, 0x83}},
		{name: "short incomplete 2-byte rune", data: []byte{0xC3}},
		{name: "short incomplete 3-byte rune", data: []byte{'a', 'b', 0xE4, 0xB8}},
		{name: "short incomplete 4-byte rune", data: []byte{'h', 'i', 0xF0, 0x9F, 0x98}},
		{name: "4095 bytes with trailing incomplete rune", data: append(bytes.Repeat([]byte{'a'}, 4094), 0xC3)},
	}
	for _, tc := range shortInvalid {
		t.Run(tc.name, func(t *testing.T) {
			if isSafePlainText(tc.data) {
				t.Fatalf("isSafePlainText(%x) = true, want false", tc.data)
			}
			if _, err := ValidateMagicAndMIME("text/plain", tc.data); !errors.Is(err, ErrMIMESpoofing) {
				t.Fatalf("ValidateMagicAndMIME(text/plain) err = %v, want ErrMIMESpoofing", err)
			}
			if _, err := ValidateMagicAndMIME("", tc.data); !errors.Is(err, ErrUnsupportedMIME) {
				t.Fatalf("ValidateMagicAndMIME(\"\") err = %v, want ErrUnsupportedMIME", err)
			}
		})
	}

	splitValid := []struct {
		name   string
		suffix []byte
	}{
		{name: "2-byte rune split after 1 byte", suffix: []byte{0xC3}},
		{name: "3-byte rune split after 1 byte", suffix: []byte{0xE4}},
		{name: "3-byte rune split after 2 bytes", suffix: []byte{0xE4, 0xB8}},
		{name: "4-byte rune split after 1 byte", suffix: []byte{0xF0}},
		{name: "4-byte rune split after 2 bytes", suffix: []byte{0xF0, 0x9F}},
		{name: "4-byte rune split after 3 bytes", suffix: []byte{0xF0, 0x9F, 0x98}},
	}
	for _, tc := range splitValid {
		t.Run("4096-byte "+tc.name, func(t *testing.T) {
			buf := append(bytes.Repeat([]byte{'a'}, 4096-len(tc.suffix)), tc.suffix...)
			if len(buf) != 4096 {
				t.Fatalf("test setup error: len=%d", len(buf))
			}
			if !isSafePlainText(buf) {
				t.Fatalf("expected valid 4096-byte split UTF-8 (%s) to pass", tc.name)
			}
			if mime, err := ValidateMagicAndMIME("text/plain", buf); err != nil || mime != "text/plain" {
				t.Fatalf("ValidateMagicAndMIME(text/plain) = (%q, %v), want (text/plain, nil)", mime, err)
			}
		})
	}

	t.Run("chunk longer than 4096 split on multi-byte rune passes", func(t *testing.T) {
		// Place 4-byte emoji starting at byte 4094 so slicing to 4096 leaves 2 bytes of the rune.
		buf := append(bytes.Repeat([]byte{'a'}, 4094), []byte("😀tail")...)
		if mime, err := ValidateMagicAndMIME("text/markdown", buf); err != nil || mime != "text/markdown" {
			t.Fatalf("ValidateMagicAndMIME(text/markdown) = (%q, %v), want (text/markdown, nil)", mime, err)
		}
	})

	splitInvalid := []struct {
		name string
		buf  []byte
	}{
		{
			name: "4096-byte trailing 0xFF",
			buf:  append(bytes.Repeat([]byte{'a'}, 4095), 0xFF),
		},
		{
			name: "4096-byte trailing lone continuation byte",
			buf:  append(bytes.Repeat([]byte{'a'}, 4095), 0x80),
		},
		{
			name: "4096-byte trailing overlong lead 0xC0",
			buf:  append(bytes.Repeat([]byte{'a'}, 4095), 0xC0),
		},
		{
			name: "4096-byte trailing 2-byte lead with 2 continuation bytes",
			buf:  append(bytes.Repeat([]byte{'a'}, 4093), 0xC3, 0x80, 0x80),
		},
		{
			name: "4096-byte trailing overlong 3-byte prefix",
			buf:  append(bytes.Repeat([]byte{'a'}, 4094), 0xE0, 0x80),
		},
		{
			name: "4096-byte trailing UTF-16 surrogate prefix",
			buf:  append(bytes.Repeat([]byte{'a'}, 4094), 0xED, 0xA0),
		},
		{
			name: "4096-byte trailing >U+10FFFF prefix",
			buf:  append(bytes.Repeat([]byte{'a'}, 4094), 0xF4, 0x90),
		},
		{
			name: "4096-byte invalid byte earlier in buffer",
			buf:  append(append([]byte{'a', 0xFF}, bytes.Repeat([]byte{'a'}, 4093)...), 0xC3),
		},
	}
	for _, tc := range splitInvalid {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.buf) != 4096 {
				t.Fatalf("test setup error: len=%d", len(tc.buf))
			}
			if isSafePlainText(tc.buf) {
				t.Fatalf("isSafePlainText(%s) = true, want false", tc.name)
			}
			if _, err := ValidateMagicAndMIME("text/plain", tc.buf); !errors.Is(err, ErrMIMESpoofing) {
				t.Fatalf("ValidateMagicAndMIME(text/plain, %s) err = %v, want ErrMIMESpoofing", tc.name, err)
			}
		})
	}
}

func TestValidateMagicAndMIME_BlockedSignaturesAndXML(t *testing.T) {
	bom := []byte{0xEF, 0xBB, 0xBF}

	blocked := []struct {
		name    string
		decl    string
		payload []byte
	}{
		{
			name:    "UTF-8 BOM HTML doctype",
			decl:    "text/plain",
			payload: append(append([]byte(nil), bom...), []byte("<!DOCTYPE html><html><body>hi</body></html>")...),
		},
		{
			name:    "UTF-8 BOM whitespace script",
			decl:    "text/plain",
			payload: append(append([]byte(nil), bom...), []byte("  \n\t<SCRIPT>alert(1)</SCRIPT>")...),
		},
		{
			name:    "raw SVG",
			decl:    "text/plain",
			payload: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		},
		{
			name:    "UTF-8 BOM SVG",
			decl:    "application/xml",
			payload: append(append([]byte(nil), bom...), []byte("  <SVG onload=alert(1)/>")...),
		},
		{
			name:    "DOCTYPE svg",
			decl:    "application/xml",
			payload: []byte(`<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd">`),
		},
		{
			name:    "XML-wrapped SVG",
			decl:    "application/xml",
			payload: []byte(`<?xml version="1.0" encoding="UTF-8"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`),
		},
		{
			name:    "UTF-8 BOM XML-wrapped SVG",
			decl:    "",
			payload: append(append([]byte(nil), bom...), []byte("<?xml version=\"1.0\"?>\n<svg/>")...),
		},
		{
			name:    "BZIP2 level 1 as pdf",
			decl:    "application/pdf",
			payload: []byte("BZh11AY&SYcompresseddata"),
		},
		{
			name:    "BZIP2 level 9 as text",
			decl:    "text/plain",
			payload: []byte("BZh91AY&SYcompresseddata"),
		},
		{
			name:    "BZIP2 level 5 as empty MIME",
			decl:    "",
			payload: []byte("BZh51AY&SYcompresseddata"),
		},
	}

	for _, tc := range blocked {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ValidateMagicAndMIME(tc.decl, tc.payload); !errors.Is(err, ErrMIMESpoofing) {
				t.Fatalf("ValidateMagicAndMIME(%q) err = %v, want ErrMIMESpoofing", tc.decl, err)
			}
		})
	}

	allowed := []struct {
		name    string
		decl    string
		payload []byte
		want    string
	}{
		{
			name:    "legitimate application/xml without svg",
			decl:    "application/xml",
			payload: []byte(`<?xml version="1.0" encoding="UTF-8"?><root><item>hello</item></root>`),
			want:    "application/xml",
		},
		{
			name:    "plain text starting with BZh0 is not BZIP2",
			decl:    "text/plain",
			payload: []byte("BZh0 not a bzip2 archive"),
			want:    "text/plain",
		},
		{
			name:    "valid csv",
			decl:    "text/csv",
			payload: []byte("a,b,c\n1,2,3\n"),
			want:    "text/csv",
		},
		{
			name:    "valid raw PCM audio/pcm",
			decl:    "audio/pcm",
			payload: []byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05},
			want:    "audio/pcm",
		},
		{
			name:    "valid raw PCM audio/l16",
			decl:    "audio/L16",
			payload: []byte{0x00, 0x01, 0x02, 0x03},
			want:    "audio/l16",
		},
	}

	for _, tc := range allowed {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateMagicAndMIME(tc.decl, tc.payload)
			if err != nil || got != tc.want {
				t.Fatalf("ValidateMagicAndMIME(%q) = (%q, %v), want (%q, nil)", tc.decl, got, err, tc.want)
			}
		})
	}
}

func TestIsAllowedGeminiMIME_TextScriptBlocking(t *testing.T) {
	blocked := []string{
		"text/html",
		"TEXT/HTML; charset=utf-8",
		"text/svg+xml",
		"text/svg+xml; charset=utf-8",
		"text/javascript",
		"text/ecmascript",
		"text/xhtml+xml",
		"image/svg+xml",
	}
	for _, m := range blocked {
		if IsAllowedGeminiMIME(m) {
			t.Fatalf("IsAllowedGeminiMIME(%q) = true, want false", m)
		}
		if _, err := ValidateMagicAndMIME(m, []byte("hello world")); !errors.Is(err, ErrUnsupportedMIME) {
			t.Fatalf("ValidateMagicAndMIME(%q) err = %v, want ErrUnsupportedMIME", m, err)
		}
	}

	allowed := []string{
		"text/plain",
		"text/markdown",
		"text/csv",
		"text/x-python",
		"application/json",
		"application/xml",
		"application/pdf",
		"audio/pcm",
		"audio/l16",
	}
	for _, m := range allowed {
		if !IsAllowedGeminiMIME(m) {
			t.Fatalf("IsAllowedGeminiMIME(%q) = false, want true", m)
		}
	}
}

func TestParseCommand(t *testing.T) {
	tests := []struct {
		name  string
		build func() *http.Request
		want  Command
	}{
		{
			name: "happy path upload finalize",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "upload, finalize")
				req.Header.Set("X-Goog-Upload-Offset", "1048576")
				req.Header.Set("X-Goog-Upload-Header-Content-Type", "audio/mpeg; charset=utf-8")
				return req
			},
			want: Command{
				Protocol:    "resumable",
				Upload:      true,
				Finalize:    true,
				Offset:      1048576,
				ContentType: "audio/mpeg",
			},
		},
		{
			name: "repeated X-Goog-Upload-Command headers preserve all actions",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPut, "/upload/v1beta/files?uploadType=resumable", nil)
				req.Header.Add("X-Goog-Upload-Command", "start")
				req.Header.Add("X-Goog-Upload-Command", "upload")
				req.Header.Add("X-Goog-Upload-Command", "finalize")
				req.Header.Set("X-Goog-Upload-Offset", "0")
				req.Header.Set("X-Goog-Upload-Header-Content-Length", "4096")
				return req
			},
			want: Command{
				Protocol:      "resumable",
				Start:         true,
				Upload:        true,
				Finalize:      true,
				Offset:        0,
				ContentLength: 4096,
			},
		},
		{
			name: "nil request returns raw default safely",
			build: func() *http.Request {
				return nil
			},
			want: Command{
				Protocol: "raw",
			},
		},
		{
			name: "nil URL and nil Header return raw default safely",
			build: func() *http.Request {
				return &http.Request{}
			},
			want: Command{
				Protocol: "raw",
			},
		},
		{
			name: "nil URL with explicit protocol header",
			build: func() *http.Request {
				return &http.Request{
					Header: http.Header{
						"X-Goog-Upload-Protocol": []string{"Resumable"},
						"X-Goog-Upload-Command":  []string{"query"},
					},
				}
			},
			want: Command{
				Protocol: "resumable",
				Query:    true,
			},
		},
		{
			name: "negative offset becomes -1 sentinel",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPut, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "upload")
				req.Header.Set("X-Goog-Upload-Offset", "-1")
				return req
			},
			want: Command{
				Protocol: "resumable",
				Upload:   true,
				Offset:   -1,
			},
		},
		{
			name: "non-numeric offset becomes -1 sentinel",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPut, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "upload")
				req.Header.Set("X-Goog-Upload-Offset", "not-a-number")
				return req
			},
			want: Command{
				Protocol: "resumable",
				Upload:   true,
				Offset:   -1,
			},
		},
		{
			name: "overflowing offset becomes -1 sentinel",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPut, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "upload")
				req.Header.Set("X-Goog-Upload-Offset", "9223372036854775808")
				return req
			},
			want: Command{
				Protocol: "resumable",
				Upload:   true,
				Offset:   -1,
			},
		},
		{
			name: "conflicting offset headers become -1 sentinel",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPut, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "upload")
				req.Header.Add("X-Goog-Upload-Offset", "0")
				req.Header.Add("X-Goog-Upload-Offset", "512")
				return req
			},
			want: Command{
				Protocol: "resumable",
				Upload:   true,
				Offset:   -1,
			},
		},
		{
			name: "negative content length becomes -1 sentinel",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "start")
				req.Header.Set("X-Goog-Upload-Header-Content-Length", "-100")
				return req
			},
			want: Command{
				Protocol:      "resumable",
				Start:         true,
				ContentLength: -1,
			},
		},
		{
			name: "non-numeric content length becomes -1 sentinel",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "start")
				req.Header.Set("X-Goog-Upload-Header-Content-Length", "abc")
				return req
			},
			want: Command{
				Protocol:      "resumable",
				Start:         true,
				ContentLength: -1,
			},
		},
		{
			name: "overflowing content length becomes -1 sentinel",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "start")
				req.Header.Set("X-Goog-Upload-Content-Length", "9223372036854775808")
				return req
			},
			want: Command{
				Protocol:      "resumable",
				Start:         true,
				ContentLength: -1,
			},
		},
		{
			name: "conflicting content length headers become -1 sentinel",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "start")
				req.Header.Set("X-Goog-Upload-Header-Content-Length", "100")
				req.Header.Set("X-Goog-Upload-Content-Length", "200")
				return req
			},
			want: Command{
				Protocol:      "resumable",
				Start:         true,
				ContentLength: -1,
			},
		},
		{
			name: "absent numeric headers default to 0 on start and ignore request body ContentLength",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", strings.NewReader(`{"file":{"displayName":"a.txt"}}`))
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "start")
				req.Header.Set("Content-Type", "application/json")
				return req
			},
			want: Command{
				Protocol:      "resumable",
				Start:         true,
				Offset:        0,
				ContentLength: 0,
				ContentType:   "application/json",
			},
		},
		{
			name: "absent length header falls back to request ContentLength when not start",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", strings.NewReader("hello"))
				req.Header.Set("Content-Type", "text/plain")
				return req
			},
			want: Command{
				Protocol:      "raw",
				Offset:        0,
				ContentLength: 5,
				ContentType:   "text/plain",
			},
		},
		{
			name: "unknown command token still populates offset and content type in non-strict ParseCommand",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPut, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "upload, bogus")
				req.Header.Set("X-Goog-Upload-Offset", "256")
				req.Header.Set("X-Goog-Upload-Header-Content-Type", "image/png")
				return req
			},
			want: Command{
				Protocol:    "resumable",
				Upload:      true,
				Offset:      256,
				ContentType: "image/png",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseCommand(tc.build())
			if got != tc.want {
				t.Fatalf("ParseCommand() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseCommandStrict(t *testing.T) {
	tests := []struct {
		name    string
		build   func() *http.Request
		want    Command
		wantErr error
	}{
		{
			name: "valid start with absent numeric headers",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "start")
				return req
			},
			want: Command{Protocol: "resumable", Start: true},
		},
		{
			name: "valid query with absent numeric headers",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "query")
				return req
			},
			want: Command{Protocol: "resumable", Query: true},
		},
		{
			name: "valid cancel with absent numeric headers",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "cancel")
				return req
			},
			want: Command{Protocol: "resumable", Cancel: true},
		},
		{
			name: "valid raw request without command header",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("Content-Type", "image/png")
				return req
			},
			want: Command{Protocol: "raw", ContentType: "image/png"},
		},
		{
			name: "valid upload and finalize combined",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPut, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "upload, finalize")
				req.Header.Set("X-Goog-Upload-Offset", "524288")
				return req
			},
			want: Command{Protocol: "resumable", Upload: true, Finalize: true, Offset: 524288},
		},
		{
			name: "valid single-shot start upload finalize across repeated headers",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Add("X-Goog-Upload-Command", "start")
				req.Header.Add("X-Goog-Upload-Command", "upload, finalize")
				req.Header.Add("X-Goog-Upload-Offset", "0")
				req.Header.Add("X-Goog-Upload-Offset", "0")
				req.Header.Add("X-Goog-Upload-Header-Content-Length", "1024")
				req.Header.Add("X-Goog-Upload-Content-Length", "1024")
				return req
			},
			want: Command{
				Protocol:      "resumable",
				Start:         true,
				Upload:        true,
				Finalize:      true,
				Offset:        0,
				ContentLength: 1024,
			},
		},
		{
			name: "valid start and upload",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "start, upload")
				return req
			},
			want: Command{Protocol: "resumable", Start: true, Upload: true},
		},
		{
			name:    "nil request rejected with ErrInvalidCommand",
			build:   func() *http.Request { return nil },
			wantErr: ErrInvalidCommand,
		},
		{
			name: "unknown command token rejected",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "upload, resume")
				return req
			},
			wantErr: ErrInvalidCommand,
		},
		{
			name: "empty X-Goog-Upload-Command header rejected",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", " , ")
				return req
			},
			wantErr: ErrInvalidCommand,
		},
		{
			name: "cancel combined with upload rejected",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Add("X-Goog-Upload-Command", "cancel")
				req.Header.Add("X-Goog-Upload-Command", "upload")
				return req
			},
			wantErr: ErrInvalidCommand,
		},
		{
			name: "query combined with upload rejected",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "query, upload")
				return req
			},
			wantErr: ErrInvalidCommand,
		},
		{
			name: "query combined with cancel rejected",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "query, cancel")
				return req
			},
			wantErr: ErrInvalidCommand,
		},
		{
			name: "start combined with finalize without upload rejected",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "start, finalize")
				return req
			},
			wantErr: ErrInvalidCommand,
		},
		{
			name: "negative offset rejected with ErrInvalidOffset",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPut, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "upload")
				req.Header.Set("X-Goog-Upload-Offset", "-5")
				return req
			},
			wantErr: ErrInvalidOffset,
		},
		{
			name: "negative zero offset rejected with ErrInvalidOffset",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPut, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "upload")
				req.Header.Set("X-Goog-Upload-Offset", "-0")
				return req
			},
			wantErr: ErrInvalidOffset,
		},
		{
			name: "malformed offset rejected with ErrInvalidOffset",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPut, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "upload")
				req.Header.Set("X-Goog-Upload-Offset", "12.5")
				return req
			},
			wantErr: ErrInvalidOffset,
		},
		{
			name: "overflowing offset rejected with ErrInvalidOffset",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPut, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "upload")
				req.Header.Set("X-Goog-Upload-Offset", "9223372036854775808")
				return req
			},
			wantErr: ErrInvalidOffset,
		},
		{
			name: "conflicting offset headers rejected with ErrInvalidOffset",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPut, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "upload")
				req.Header.Add("X-Goog-Upload-Offset", "1024")
				req.Header.Add("X-Goog-Upload-Offset", "2048")
				return req
			},
			wantErr: ErrInvalidOffset,
		},
		{
			name: "negative content length rejected with ErrInvalidContentLength",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "start")
				req.Header.Set("X-Goog-Upload-Header-Content-Length", "-1")
				return req
			},
			wantErr: ErrInvalidContentLength,
		},
		{
			name: "malformed content length rejected with ErrInvalidContentLength",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "start")
				req.Header.Set("X-Goog-Upload-Header-Content-Length", "NaN")
				return req
			},
			wantErr: ErrInvalidContentLength,
		},
		{
			name: "overflowing content length rejected with ErrInvalidContentLength",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "start")
				req.Header.Set("X-Goog-Upload-Header-Content-Length", "99999999999999999999999")
				return req
			},
			wantErr: ErrInvalidContentLength,
		},
		{
			name: "conflicting content length headers rejected with ErrInvalidContentLength",
			build: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
				req.Header.Set("X-Goog-Upload-Protocol", "resumable")
				req.Header.Set("X-Goog-Upload-Command", "start")
				req.Header.Set("X-Goog-Upload-Header-Content-Length", "100")
				req.Header.Set("X-Goog-Upload-Content-Length", "200")
				return req
			},
			wantErr: ErrInvalidContentLength,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseCommandStrict(tc.build())
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ParseCommandStrict() err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseCommandStrict() unexpected err = %v", err)
			}
			if got != tc.want {
				t.Fatalf("ParseCommandStrict() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestCommandValidateOffset(t *testing.T) {
	tests := []struct {
		name     string
		offset   int64
		expected int64
		wantErr  bool
	}{
		{name: "zero matches zero", offset: 0, expected: 0, wantErr: false},
		{name: "positive matches positive", offset: 262144, expected: 262144, wantErr: false},
		{name: "mismatch offset too high", offset: 512, expected: 0, wantErr: true},
		{name: "mismatch offset too low", offset: 0, expected: 512, wantErr: true},
		{name: "negative command offset", offset: -1, expected: 0, wantErr: true},
		{name: "negative expected offset", offset: 0, expected: -1, wantErr: true},
		{name: "both negative", offset: -1, expected: -1, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := (Command{Offset: tc.offset}).ValidateOffset(tc.expected)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidOffset) {
					t.Fatalf("ValidateOffset(%d) with offset %d: err = %v, want ErrInvalidOffset", tc.expected, tc.offset, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateOffset(%d) with offset %d: unexpected err = %v", tc.expected, tc.offset, err)
			}
		})
	}
}

func TestWriteStartResponse(t *testing.T) {
	rec := httptest.NewRecorder()
	uploadURL := "https://example.com/upload/v1beta/files?upload_id=abc123&uploadType=resumable"

	WriteStartResponse(rec, uploadURL)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("X-Goog-Upload-URL"); got != uploadURL {
		t.Fatalf("X-Goog-Upload-URL = %q, want %q", got, uploadURL)
	}
	if got := rec.Header().Get("X-Goog-Upload-Status"); got != "active" {
		t.Fatalf("X-Goog-Upload-Status = %q, want %q", got, "active")
	}
	if got := rec.Header().Get("X-Goog-Upload-Chunk-Granularity"); got != "262144" {
		t.Fatalf("X-Goog-Upload-Chunk-Granularity = %q, want %q", got, "262144")
	}
	if got := rec.Header().Get("X-Goog-Upload-Size-Received"); got != "0" {
		t.Fatalf("X-Goog-Upload-Size-Received = %q, want %q", got, "0")
	}
}

func TestWriteProgressResponse(t *testing.T) {
	tests := []struct {
		name       string
		received   int64
		status     string
		wantStatus string
		wantSize   string
	}{
		{
			name:       "empty status defaults to active",
			received:   262144,
			status:     "",
			wantStatus: "active",
			wantSize:   "262144",
		},
		{
			name:       "explicit final status",
			received:   1048576,
			status:     "final",
			wantStatus: "final",
			wantSize:   "1048576",
		},
		{
			name:       "explicit cancelled status",
			received:   0,
			status:     "cancelled",
			wantStatus: "cancelled",
			wantSize:   "0",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			WriteProgressResponse(rec, tc.received, tc.status)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			if got := rec.Header().Get("X-Goog-Upload-Status"); got != tc.wantStatus {
				t.Fatalf("X-Goog-Upload-Status = %q, want %q", got, tc.wantStatus)
			}
			if got := rec.Header().Get("X-Goog-Upload-Size-Received"); got != tc.wantSize {
				t.Fatalf("X-Goog-Upload-Size-Received = %q, want %q", got, tc.wantSize)
			}
		})
	}
}

func TestBuildFileResource(t *testing.T) {
	created := time.Date(2026, 5, 1, 12, 0, 0, 0, time.FixedZone("UTC+2", 2*3600))
	expires := created.Add(24 * time.Hour)

	res := BuildFileResource("gmux-123", "report.pdf", "application/pdf", 2048, "deadbeef", created, expires)
	if res.Name != "files/gmux-123" {
		t.Fatalf("Name = %q, want %q", res.Name, "files/gmux-123")
	}
	if res.DisplayName != "report.pdf" || res.MIMEType != "application/pdf" || res.SizeBytes != "2048" {
		t.Fatalf("unexpected metadata: %+v", res)
	}
	if res.CreateTime != "2026-05-01T10:00:00Z" || res.UpdateTime != "2026-05-01T10:00:00Z" {
		t.Fatalf("unexpected create/update times: %q / %q", res.CreateTime, res.UpdateTime)
	}
	if res.ExpirationTime != "2026-05-02T10:00:00Z" {
		t.Fatalf("ExpirationTime = %q, want %q", res.ExpirationTime, "2026-05-02T10:00:00Z")
	}
	if res.SHA256Hash != "deadbeef" {
		t.Fatalf("SHA256Hash = %q, want %q", res.SHA256Hash, "deadbeef")
	}
	if res.URI != "https://generativelanguage.googleapis.com/v1beta/files/gmux-123" {
		t.Fatalf("URI = %q", res.URI)
	}
	if res.State != "ACTIVE" {
		t.Fatalf("State = %q, want ACTIVE", res.State)
	}

	// Already prefixed ID and zero timestamps should normalize prefix and default expiration to +48h.
	before := time.Now().UTC().Truncate(time.Second)
	defaultRes := BuildFileResource("files/already-prefixed", "", "text/plain", 0, "", time.Time{}, time.Time{})
	after := time.Now().UTC().Add(time.Second)

	if defaultRes.Name != "files/already-prefixed" {
		t.Fatalf("Name = %q, want %q", defaultRes.Name, "files/already-prefixed")
	}
	parsedCreated, err := time.Parse(time.RFC3339, defaultRes.CreateTime)
	if err != nil {
		t.Fatalf("failed to parse CreateTime %q: %v", defaultRes.CreateTime, err)
	}
	if parsedCreated.Before(before) || parsedCreated.After(after) {
		t.Fatalf("CreateTime %v outside [%v, %v]", parsedCreated, before, after)
	}
	parsedExpires, err := time.Parse(time.RFC3339, defaultRes.ExpirationTime)
	if err != nil {
		t.Fatalf("failed to parse ExpirationTime %q: %v", defaultRes.ExpirationTime, err)
	}
	if diff := parsedExpires.Sub(parsedCreated); diff != 48*time.Hour {
		t.Fatalf("expiration delta = %v, want 48h", diff)
	}
}

func TestMarshalFileEnvelope(t *testing.T) {
	created := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	expires := created.Add(48 * time.Hour)
	res := BuildFileResource("abc", "clip.mp3", "audio/mpeg", 4096, "cafebabe", created, expires)

	raw := MarshalFileEnvelope(res)
	var envelope struct {
		File FileResource `json:"file"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("json.Unmarshal failed: %v (raw=%s)", err, string(raw))
	}
	if envelope.File != res {
		t.Fatalf("unmarshaled file = %+v, want %+v", envelope.File, res)
	}

	// Verify omitempty on optional fields when blank.
	minimal := BuildFileResource("xyz", "", "text/plain", 12, "", created, expires)
	minRaw := string(MarshalFileEnvelope(minimal))
	if strings.Contains(minRaw, "displayName") || strings.Contains(minRaw, "sha256Hash") {
		t.Fatalf("expected optional fields to be omitted, got %s", minRaw)
	}
}

package resumable

import (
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

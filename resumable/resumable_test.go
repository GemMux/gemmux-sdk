package resumable

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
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
	req := httptest.NewRequest(http.MethodPost, "/upload/v1beta/files", nil)
	req.Header.Set("X-Goog-Upload-Protocol", "resumable")
	req.Header.Set("X-Goog-Upload-Command", "upload, finalize")
	req.Header.Set("X-Goog-Upload-Offset", "1048576")
	req.Header.Set("X-Goog-Upload-Header-Content-Type", "audio/mpeg; charset=utf-8")

	cmd := ParseCommand(req)
	if cmd.Protocol != "resumable" || !cmd.Upload || !cmd.Finalize || cmd.Offset != 1048576 || cmd.ContentType != "audio/mpeg" {
		t.Fatalf("unexpected parsed command: %+v", cmd)
	}
}

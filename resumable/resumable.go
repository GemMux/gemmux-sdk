// Package resumable implements Google's X-Goog-Upload-Protocol: resumable
// server-side handshake parser, canonical AI Studio File response builders,
// and first-chunk 4KB magic-byte + official Gemini MIME allowlist validation.
// It has zero external dependencies and is reusable outside GemMux.
package resumable

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	// ErrUnsupportedMIME is returned when an upload declares or sniffs a MIME type not supported by Gemini.
	ErrUnsupportedMIME = errors.New("unsupported MIME type for Gemini Files API")
	// ErrMIMESpoofing is returned when the first-chunk magic bytes contradict the declared MIME category or indicate an executable/archive.
	ErrMIMESpoofing = errors.New("file magic bytes indicate blocked binary or MIME mismatch")
	// ErrInvalidOffset is returned when X-Goog-Upload-Offset does not match current received bytes or is invalid.
	ErrInvalidOffset = errors.New("resumable upload offset mismatch")
	// ErrInvalidCommand is returned when X-Goog-Upload-Command is unknown, conflicting, or the request is nil.
	ErrInvalidCommand = errors.New("invalid resumable upload command")
	// ErrInvalidContentLength is returned when X-Goog-Upload-Header-Content-Length or X-Goog-Upload-Content-Length is invalid or conflicting.
	ErrInvalidContentLength = errors.New("invalid resumable upload content length")
)

// Command represents parsed X-Goog-Upload-Command actions.
type Command struct {
	Protocol      string // "resumable" | "multipart" | "raw"
	Start         bool
	Upload        bool
	Finalize      bool
	Query         bool
	Cancel        bool
	Offset        int64
	ContentLength int64  // From X-Goog-Upload-Header-Content-Length or Content-Length
	ContentType   string // From X-Goog-Upload-Header-Content-Type or Content-Type
}

// ParseCommand inspects Google upload headers on an incoming HTTP request.
// For backward compatibility it does not return an error; malformed, negative,
// overflowing, or conflicting Offset or ContentLength headers are reported as -1.
func ParseCommand(r *http.Request) Command {
	cmd, _ := parseCommand(r)
	return cmd
}

// ParseCommandStrict inspects Google upload headers on an incoming HTTP request
// and validates the command tokens, command combinations, offset, and content length.
func ParseCommandStrict(r *http.Request) (Command, error) {
	return parseCommand(r)
}

// ValidateOffset verifies that c.Offset and expected are non-negative and equal.
// It returns a wrapped ErrInvalidOffset on mismatch or negative values.
func (c Command) ValidateOffset(expected int64) error {
	if expected < 0 {
		return fmt.Errorf("%w: expected offset %d must be non-negative", ErrInvalidOffset, expected)
	}
	if c.Offset < 0 {
		return fmt.Errorf("%w: offset %d must be non-negative", ErrInvalidOffset, c.Offset)
	}
	if c.Offset != expected {
		return fmt.Errorf("%w: got %d, expected %d", ErrInvalidOffset, c.Offset, expected)
	}
	return nil
}

func parseCommand(r *http.Request) (Command, error) {
	cmd := Command{
		Protocol: "raw",
	}
	if r == nil {
		return cmd, fmt.Errorf("%w: nil request", ErrInvalidCommand)
	}

	if proto := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Goog-Upload-Protocol"))); proto != "" {
		cmd.Protocol = proto
	} else if r.URL != nil {
		if uploadType := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("uploadType"))); uploadType != "" {
			cmd.Protocol = uploadType
		}
	}

	var cmdErr, offsetErr, lenErr error

	cmdHeaders := r.Header.Values("X-Goog-Upload-Command")
	for _, rawCmd := range cmdHeaders {
		for _, part := range strings.Split(rawCmd, ",") {
			token := strings.ToLower(strings.TrimSpace(part))
			if token == "" {
				continue
			}
			switch token {
			case "start":
				cmd.Start = true
			case "upload":
				cmd.Upload = true
			case "finalize":
				cmd.Finalize = true
			case "query":
				cmd.Query = true
			case "cancel":
				cmd.Cancel = true
			default:
				if cmdErr == nil {
					cmdErr = fmt.Errorf("%w: unknown command %q", ErrInvalidCommand, token)
				}
			}
		}
	}

	hasAction := cmd.Start || cmd.Upload || cmd.Finalize || cmd.Query || cmd.Cancel
	if cmdErr == nil {
		switch {
		case len(cmdHeaders) > 0 && !hasAction:
			cmdErr = fmt.Errorf("%w: empty X-Goog-Upload-Command header", ErrInvalidCommand)
		case cmd.Query && (cmd.Start || cmd.Upload || cmd.Finalize || cmd.Cancel):
			cmdErr = fmt.Errorf("%w: query cannot be combined with other commands", ErrInvalidCommand)
		case cmd.Cancel && (cmd.Start || cmd.Upload || cmd.Finalize || cmd.Query):
			cmdErr = fmt.Errorf("%w: cancel cannot be combined with other commands", ErrInvalidCommand)
		case cmd.Start && cmd.Finalize && !cmd.Upload:
			cmdErr = fmt.Errorf("%w: start and finalize require upload", ErrInvalidCommand)
		}
	}

	if off, present, err := parseNonNegativeHeaderInt(r.Header.Values("X-Goog-Upload-Offset")); err != nil {
		cmd.Offset = -1
		offsetErr = fmt.Errorf("%w: %v", ErrInvalidOffset, err)
	} else if present {
		cmd.Offset = off
	}

	lenVals := append(
		append([]string(nil), r.Header.Values("X-Goog-Upload-Header-Content-Length")...),
		r.Header.Values("X-Goog-Upload-Content-Length")...,
	)
	if length, present, err := parseNonNegativeHeaderInt(lenVals); err != nil {
		cmd.ContentLength = -1
		lenErr = fmt.Errorf("%w: %v", ErrInvalidContentLength, err)
	} else if present {
		cmd.ContentLength = length
	} else if r.ContentLength > 0 && !cmd.Start {
		cmd.ContentLength = r.ContentLength
	}

	cmd.ContentType = normalizeMIME(firstNonEmpty(
		r.Header.Get("X-Goog-Upload-Header-Content-Type"),
		r.Header.Get("X-Goog-Upload-Content-Type"),
		r.Header.Get("Content-Type"),
	))

	switch {
	case cmdErr != nil:
		return cmd, cmdErr
	case offsetErr != nil:
		return cmd, offsetErr
	case lenErr != nil:
		return cmd, lenErr
	default:
		return cmd, nil
	}
}

func parseNonNegativeHeaderInt(values []string) (int64, bool, error) {
	var (
		parsed  int64
		present bool
	)
	for _, raw := range values {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "-") {
			return -1, true, fmt.Errorf("negative value %q", trimmed)
		}
		n, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			return -1, true, fmt.Errorf("invalid integer %q: %w", trimmed, err)
		}
		if n < 0 {
			return -1, true, fmt.Errorf("negative value %q", trimmed)
		}
		if present && n != parsed {
			return -1, true, fmt.Errorf("conflicting values %d and %d", parsed, n)
		}
		parsed = n
		present = true
	}
	return parsed, present, nil
}

// FileResource models the standard Google AI Studio File metadata JSON envelope.
type FileResource struct {
	Name           string `json:"name"`
	DisplayName    string `json:"displayName,omitempty"`
	MIMEType       string `json:"mimeType"`
	SizeBytes      string `json:"sizeBytes"`
	CreateTime     string `json:"createTime"`
	UpdateTime     string `json:"updateTime"`
	ExpirationTime string `json:"expirationTime"`
	SHA256Hash     string `json:"sha256Hash,omitempty"`
	URI            string `json:"uri"`
	State          string `json:"state"`
}

// BuildFileResource constructs a standard ACTIVE AI Studio File metadata object for gmuxID.
func BuildFileResource(gmuxID, displayName, mimeType string, sizeBytes int64, sha256Hex string, createdAt, expiresAt time.Time) FileResource {
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	if expiresAt.IsZero() {
		expiresAt = createdAt.Add(48 * time.Hour)
	}
	name := "files/" + strings.TrimPrefix(gmuxID, "files/")
	return FileResource{
		Name:           name,
		DisplayName:    displayName,
		MIMEType:       mimeType,
		SizeBytes:      strconv.FormatInt(sizeBytes, 10),
		CreateTime:     createdAt.UTC().Format(time.RFC3339),
		UpdateTime:     createdAt.UTC().Format(time.RFC3339),
		ExpirationTime: expiresAt.UTC().Format(time.RFC3339),
		SHA256Hash:     sha256Hex,
		URI:            "https://generativelanguage.googleapis.com/v1beta/" + name,
		State:          "ACTIVE",
	}
}

// MarshalFileEnvelope serializes {"file": FileResource} matching /upload/v1beta/files finalize output.
func MarshalFileEnvelope(res FileResource) []byte {
	b, _ := json.Marshal(map[string]any{"file": res})
	return b
}

// WriteStartResponse writes the 200 OK headers for a resumable start handshake.
func WriteStartResponse(w http.ResponseWriter, uploadURL string) {
	w.Header().Set("X-Goog-Upload-URL", uploadURL)
	w.Header().Set("X-Goog-Upload-Status", "active")
	w.Header().Set("X-Goog-Upload-Chunk-Granularity", "262144") // 256 KiB
	w.Header().Set("X-Goog-Upload-Size-Received", "0")
	w.WriteHeader(http.StatusOK)
}

// WriteProgressResponse writes the 200 OK headers for an active resumable chunk or query.
func WriteProgressResponse(w http.ResponseWriter, received int64, status string) {
	if status == "" {
		status = "active"
	}
	w.Header().Set("X-Goog-Upload-Status", status)
	w.Header().Set("X-Goog-Upload-Size-Received", strconv.FormatInt(received, 10))
	w.WriteHeader(http.StatusOK)
}

// ValidateMagicAndMIME inspects up to the first 4096 bytes of an upload to:
//  1. Reject executables, archives, and HTML/script payloads masquerading as media;
//  2. Verify the detected format belongs to Gemini's officially supported MIME allowlist;
//  3. Reject cross-category spoofing (e.g. declared image/png containing PDF or binary garbage).
func ValidateMagicAndMIME(declaredMIME string, firstChunk []byte) (string, error) {
	if len(firstChunk) == 0 {
		return "", fmt.Errorf("%w: empty payload cannot be validated", ErrMIMESpoofing)
	}

	decl := normalizeMIME(declaredMIME)

	if len(firstChunk) > 4096 {
		firstChunk = firstChunk[:4096]
	}

	// 1. Hard-block dangerous executable / archive signatures regardless of declared MIME.
	if isBlockedBinarySignature(firstChunk) {
		return "", fmt.Errorf("%w: blocked executable or archive signature", ErrMIMESpoofing)
	}

	sniffed := sniffGeminiMagic(firstChunk)

	// 2. If declared MIME is empty or generic octet-stream, rely strictly on positive magic sniff.
	if decl == "" || decl == "application/octet-stream" {
		if sniffed != "" {
			return sniffed, nil
		}
		if isSafePlainText(firstChunk) {
			return "text/plain", nil
		}
		return "", fmt.Errorf("%w: unable to verify MIME type from content", ErrUnsupportedMIME)
	}

	if !IsAllowedGeminiMIME(decl) {
		return "", fmt.Errorf("%w: %s", ErrUnsupportedMIME, decl)
	}

	// 3. Cross-check declared category against sniffed magic bytes.
	if sniffed != "" {
		if !mimeCategoryCompatible(decl, sniffed) {
			return "", fmt.Errorf("%w: declared %s but magic bytes match %s", ErrMIMESpoofing, decl, sniffed)
		}
		return decl, nil
	}

	// 4. For declared text/* or application/json/xml, ensure content is valid non-binary UTF-8.
	if isTextCategory(decl) {
		if !isSafePlainText(firstChunk) {
			return "", fmt.Errorf("%w: declared text MIME %s contains binary NUL/invalid UTF-8 bytes", ErrMIMESpoofing, decl)
		}
		return decl, nil
	}

	// 5. Raw PCM audio (`audio/pcm`, `audio/L16`) has no magic header; allow if explicitly declared.
	if decl == "audio/pcm" || decl == "audio/l16" {
		return decl, nil
	}

	// 6. Media/PDF declared without matching magic header -> reject spoofing!
	return "", fmt.Errorf("%w: declared %s failed magic-byte verification", ErrMIMESpoofing, decl)
}

// IsAllowedGeminiMIME reports whether a normalized MIME type is permitted by Gemini Files API.
func IsAllowedGeminiMIME(mime string) bool {
	m := normalizeMIME(mime)
	if m == "application/pdf" || m == "application/json" || m == "application/xml" || m == "application/rtf" {
		return true
	}
	if strings.HasPrefix(m, "image/") {
		switch m {
		case "image/png", "image/jpeg", "image/jpg", "image/webp", "image/heic", "image/heif", "image/gif":
			return true
		}
		return false
	}
	if strings.HasPrefix(m, "audio/") {
		switch m {
		case "audio/wav", "audio/x-wav", "audio/mp3", "audio/mpeg", "audio/aiff", "audio/aac",
			"audio/ogg", "audio/flac", "audio/mp4", "audio/m4a", "audio/x-m4a", "audio/webm", "audio/pcm", "audio/l16":
			return true
		}
		return false
	}
	if strings.HasPrefix(m, "video/") {
		switch m {
		case "video/mp4", "video/mpeg", "video/mov", "video/quicktime", "video/avi", "video/x-msvideo",
			"video/x-flv", "video/mpg", "video/webm", "video/wmv", "video/3gpp":
			return true
		}
		return false
	}
	if strings.HasPrefix(m, "text/") {
		// Disallow active HTML/SVG/script vectors unless explicitly plain/markdown/code/csv.
		switch m {
		case "text/html", "text/svg+xml", "text/javascript", "text/ecmascript", "text/xhtml+xml":
			return false
		}
		return true
	}
	return false
}

func isBlockedBinarySignature(b []byte) bool {
	if len(b) < 2 {
		return false
	}
	// Windows PE executable (MZ)
	if b[0] == 'M' && b[1] == 'Z' {
		return true
	}
	if len(b) >= 4 {
		// Linux ELF
		if b[0] == 0x7f && b[1] == 'E' && b[2] == 'L' && b[3] == 'F' {
			return true
		}
		// macOS Mach-O / Fat binary
		if (b[0] == 0xfe && b[1] == 0xed && b[2] == 0xfa && (b[3] == 0xce || b[3] == 0xcf)) ||
			(b[0] == 0xcf && b[1] == 0xfa && b[2] == 0xed && b[3] == 0xfe) ||
			(b[0] == 0xce && b[1] == 0xfa && b[2] == 0xed && b[3] == 0xfe) ||
			(b[0] == 0xca && b[1] == 0xfe && b[2] == 0xba && b[3] == 0xbe) {
			return true
		}
		// ZIP / JAR / APK / DOCX archive bombs
		if b[0] == 'P' && b[1] == 'K' && b[2] == 0x03 && b[3] == 0x04 {
			return true
		}
		// RAR / 7z / GZIP / BZIP2 / XZ
		if bytes.HasPrefix(b, []byte("Rar!")) ||
			bytes.HasPrefix(b, []byte{0x37, 0x7a, 0xbc, 0xaf}) ||
			(b[0] == 0x1f && b[1] == 0x8b) ||
			(b[0] == 'B' && b[1] == 'Z' && b[2] == 'h' && b[3] >= '1' && b[3] <= '9') ||
			bytes.HasPrefix(b, []byte{0xfd, '7', 'z', 'X', 'Z', 0x00}) {
			return true
		}
	}
	// HTML / SVG / script smuggling (strip optional leading UTF-8 BOM before trimming whitespace)
	trimmed := bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
	trimmed = bytes.ToLower(bytes.TrimSpace(trimmed))
	if bytes.HasPrefix(trimmed, []byte("<!doctype html")) ||
		bytes.HasPrefix(trimmed, []byte("<html")) ||
		bytes.HasPrefix(trimmed, []byte("<script")) ||
		bytes.HasPrefix(trimmed, []byte("<svg")) ||
		bytes.HasPrefix(trimmed, []byte("<!doctype svg")) ||
		(bytes.HasPrefix(trimmed, []byte("<?xml")) && (bytes.Contains(trimmed, []byte("<svg")) || bytes.Contains(trimmed, []byte("<!doctype svg")))) {
		return true
	}
	return false
}

func sniffGeminiMagic(b []byte) string {
	if len(b) < 4 {
		return ""
	}
	switch {
	case bytes.HasPrefix(b, []byte("%PDF-")):
		return "application/pdf"
	case bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return "image/png"
	case len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff:
		return "image/jpeg"
	case bytes.HasPrefix(b, []byte("GIF87a")) || bytes.HasPrefix(b, []byte("GIF89a")):
		return "image/gif"
	case len(b) >= 12 && bytes.HasPrefix(b, []byte("RIFF")):
		switch string(b[8:12]) {
		case "WEBP":
			return "image/webp"
		case "WAVE":
			return "audio/wav"
		case "AVI ":
			return "video/avi"
		}
	case len(b) >= 12 && bytes.HasPrefix(b, []byte("FORM")) && string(b[8:12]) == "AIFF":
		return "audio/aiff"
	case bytes.HasPrefix(b, []byte("fLaC")):
		return "audio/flac"
	case bytes.HasPrefix(b, []byte("OggS")):
		return "audio/ogg"
	case bytes.HasPrefix(b, []byte("ID3")):
		return "audio/mpeg"
	case bytes.HasPrefix(b, []byte{0x1a, 0x45, 0xdf, 0xa3}):
		return "video/webm"
	case bytes.HasPrefix(b, []byte("FLV\x01")):
		return "video/x-flv"
	case bytes.HasPrefix(b, []byte{0x00, 0x00, 0x01, 0xba}) || bytes.HasPrefix(b, []byte{0x00, 0x00, 0x01, 0xb3}):
		return "video/mpeg"
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		brand := strings.ToLower(string(b[8:12]))
		switch {
		case strings.HasPrefix(brand, "heic") || strings.HasPrefix(brand, "heix") || strings.HasPrefix(brand, "mif1") || strings.HasPrefix(brand, "msf1"):
			return "image/heic"
		case strings.HasPrefix(brand, "m4a"):
			return "audio/mp4"
		case strings.HasPrefix(brand, "qt"):
			return "video/quicktime"
		case strings.HasPrefix(brand, "3gp"):
			return "video/3gpp"
		default:
			return "video/mp4"
		}
	// Raw MP3 / AAC ADTS frame sync (0xFF 0xE0..0xFF)
	case b[0] == 0xff && (b[1]&0xe0) == 0xe0:
		if (b[1]&0xf6) == 0xf0 {
			return "audio/aac"
		}
		return "audio/mpeg"
	}
	return ""
}

func mimeCategoryCompatible(declared, sniffed string) bool {
	if declared == sniffed {
		return true
	}
	// WebM/Matroska and MP4/M4A containers can carry audio-only or video streams.
	if (sniffed == "video/webm" && declared == "audio/webm") ||
		(sniffed == "video/mp4" && (declared == "audio/mp4" || declared == "audio/m4a" || declared == "audio/x-m4a" || declared == "video/quicktime")) ||
		(sniffed == "audio/mp4" && (declared == "audio/m4a" || declared == "audio/x-m4a" || declared == "video/mp4")) ||
		(sniffed == "audio/mpeg" && (declared == "audio/mp3" || declared == "audio/aac")) ||
		(sniffed == "audio/aac" && (declared == "audio/mp3" || declared == "audio/mpeg")) ||
		(sniffed == "audio/wav" && declared == "audio/x-wav") ||
		(sniffed == "image/jpeg" && declared == "image/jpg") ||
		(sniffed == "image/heic" && declared == "image/heif") ||
		(sniffed == "video/quicktime" && declared == "video/mov") ||
		(sniffed == "video/avi" && declared == "video/x-msvideo") ||
		(sniffed == "video/mpeg" && declared == "video/mpg") {
		return true
	}
	return false
}

func isTextCategory(mime string) bool {
	return strings.HasPrefix(mime, "text/") || mime == "application/json" || mime == "application/xml" || mime == "application/rtf"
}

func isSafePlainText(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	if bytes.IndexByte(b, 0) >= 0 {
		return false
	}
	if utf8.Valid(b) {
		return true
	}
	// Strip a single potentially truncated final UTF-8 rune only on the 4KB read boundary.
	if len(b) != 4096 {
		return false
	}
	for trim := 1; trim <= 3; trim++ {
		prefix := b[:len(b)-trim]
		suffix := b[len(b)-trim:]
		if len(prefix) > 0 && isValidIncompleteUTF8(suffix) && utf8.Valid(prefix) {
			return true
		}
	}
	return false
}

func isValidIncompleteUTF8(suffix []byte) bool {
	n := len(suffix)
	if n < 1 || n > 3 {
		return false
	}
	lead := suffix[0]
	var expectedLen int
	switch {
	case lead >= 0xC2 && lead <= 0xDF:
		expectedLen = 2
	case lead >= 0xE0 && lead <= 0xEF:
		expectedLen = 3
	case lead >= 0xF0 && lead <= 0xF4:
		expectedLen = 4
	default:
		return false
	}
	if n >= expectedLen {
		return false
	}
	for _, c := range suffix[1:] {
		if c < 0x80 || c > 0xBF {
			return false
		}
	}
	if n >= 2 {
		switch lead {
		case 0xE0:
			if suffix[1] < 0xA0 {
				return false
			}
		case 0xED:
			if suffix[1] > 0x9F {
				return false
			}
		case 0xF0:
			if suffix[1] < 0x90 {
				return false
			}
		case 0xF4:
			if suffix[1] > 0x8F {
				return false
			}
		}
	}
	return true
}

func normalizeMIME(m string) string {
	m = strings.TrimSpace(strings.ToLower(m))
	if semi := strings.IndexByte(m, ';'); semi >= 0 {
		m = strings.TrimSpace(m[:semi])
	}
	return m
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

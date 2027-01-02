// Package vertexnorm provides zero-dependency, allocation-conscious protocol
// normalization helpers between Google AI Studio (Gemini Developer API) and
// Google Cloud Vertex AI, plus Fast-Path JSON byte-span splicing that preserves
// Gemini 4 implicit prefix caches.
package vertexnorm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
)

// RegionForModel returns the effective Vertex AI location for a model.
// Models like gemini-transcribe-1 and gemini-decision-2 require regional or
// multi-regional endpoints ("us" or "eu") rather than "global".
func RegionForModel(model, defaultLocation string) string {
	loc := strings.TrimSpace(defaultLocation)
	if loc == "" {
		loc = "global"
	}
	lower := strings.ToLower(strings.TrimSpace(model))
	lower = strings.TrimPrefix(lower, "models/")
	if (strings.Contains(lower, "transcribe") || strings.Contains(lower, "decision")) && strings.EqualFold(loc, "global") {
		return "us"
	}
	return loc
}

// IsDecisionV1Model reports whether model is gemini-decision-1, which is
// available exclusively on Google AI Studio (Vertex AI only supports decision-2).
func IsDecisionV1Model(model string) bool {
	lower := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(model), "models/"))
	return strings.HasPrefix(lower, "gemini-decision-1")
}

func validateVertexProjectID(projectID string) error {
	if projectID == "." || projectID == ".." {
		return fmt.Errorf("vertexnorm: invalid project_id %q", projectID)
	}
	for _, r := range projectID {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("vertexnorm: invalid project_id %q", projectID)
		}
		switch r {
		case '/', '\\', '?', '#', '%', '@':
			return fmt.Errorf("vertexnorm: invalid project_id %q", projectID)
		}
	}
	return nil
}

func isValidVertexLocation(loc string) bool {
	if loc == "" {
		return false
	}
	for i := 0; i < len(loc); i++ {
		c := loc[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			continue
		}
		if c == '-' && i > 0 && i < len(loc)-1 {
			continue
		}
		return false
	}
	return true
}

func normalizeAIStudioPath(aiStudioPath string) (string, error) {
	for _, r := range aiStudioPath {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return "", fmt.Errorf("vertexnorm: invalid aiStudioPath %q", aiStudioPath)
		}
		switch r {
		case '?', '#', '\\':
			return "", fmt.Errorf("vertexnorm: invalid aiStudioPath %q", aiStudioPath)
		}
	}

	path := aiStudioPath
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	for _, seg := range strings.Split(path, "/") {
		if seg == ".." {
			return "", fmt.Errorf("vertexnorm: invalid aiStudioPath %q", aiStudioPath)
		}
		if unescaped, err := url.PathUnescape(seg); err == nil && unescaped == ".." {
			return "", fmt.Errorf("vertexnorm: invalid aiStudioPath %q", aiStudioPath)
		}
	}

	// Strip leading API version (/v1beta or /v1) to normalize onto Vertex paths.
	switch {
	case path == "/v1beta":
		return "", nil
	case strings.HasPrefix(path, "/v1beta/"):
		return strings.TrimPrefix(path, "/v1beta"), nil
	case path == "/v1":
		return "", nil
	case strings.HasPrefix(path, "/v1/"):
		return strings.TrimPrefix(path, "/v1"), nil
	default:
		return path, nil
	}
}

// BuildVertexURL rewrites an AI Studio style REST path into the official
// Google Cloud Vertex AI endpoint URL (always official googleapis.com host).
// For /v1beta/decisions on multi-region "us"/"eu" (or "global" normalized to "us"),
// it routes to the official regional endpoint host https://aiplatform.{us|eu}.rep.googleapis.com.
func BuildVertexURL(projectID, location, aiStudioPath, rawQuery string) (string, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return "", fmt.Errorf("vertexnorm: project_id is required")
	}
	if err := validateVertexProjectID(projectID); err != nil {
		return "", err
	}

	loc := strings.ToLower(strings.TrimSpace(location))
	if loc == "" {
		loc = "global"
	}
	if !isValidVertexLocation(loc) {
		return "", fmt.Errorf("vertexnorm: invalid location %q", location)
	}

	rest, err := normalizeAIStudioPath(aiStudioPath)
	if err != nil {
		return "", err
	}

	var host string
	if strings.HasPrefix(rest, "/decisions") {
		if loc == "global" {
			loc = "us"
		}
		if loc == "us" || loc == "eu" {
			host = fmt.Sprintf("https://aiplatform.%s.rep.googleapis.com", loc)
		} else {
			host = fmt.Sprintf("https://%s-aiplatform.googleapis.com", loc)
		}
	} else {
		host = "https://aiplatform.googleapis.com"
		if loc != "global" {
			host = fmt.Sprintf("https://%s-aiplatform.googleapis.com", loc)
		}
	}

	prefix := fmt.Sprintf("/v1beta1/projects/%s/locations/%s", url.PathEscape(projectID), url.PathEscape(loc))

	var targetPath string
	switch {
	case rest == "/models" || strings.HasPrefix(rest, "/models/"):
		targetPath = prefix + "/publishers/google" + rest
	case rest == "/openai" || strings.HasPrefix(rest, "/openai/"):
		targetPath = prefix + "/endpoints/openapi" + strings.TrimPrefix(rest, "/openai")
	case strings.HasPrefix(rest, "/interactions"):
		targetPath = prefix + rest
	case strings.HasPrefix(rest, "/cachedContents"):
		targetPath = prefix + rest
	case strings.HasPrefix(rest, "/decisions"):
		targetPath = prefix + rest
	default:
		targetPath = prefix + rest
	}

	// Filter out AI Studio API key query parameter so it never leaks to Vertex.
	cleanedQuery := ""
	if rawQuery != "" {
		q, err := url.ParseQuery(rawQuery)
		if err != nil {
			return "", fmt.Errorf("vertexnorm: invalid raw query: %w", err)
		}
		q.Del("key")
		cleanedQuery = q.Encode()
	}

	if cleanedQuery != "" {
		return host + targetPath + "?" + cleanedQuery, nil
	}
	return host + targetPath, nil
}

// BuildVertexExpressURL builds a Vertex AI Express Mode URL authenticated by API key.
func BuildVertexExpressURL(aiStudioPath, rawQuery, apiKey string) (string, error) {
	rest, err := normalizeAIStudioPath(aiStudioPath)
	if err != nil {
		return "", err
	}

	var targetPath string
	switch {
	case rest == "/openai" || strings.HasPrefix(rest, "/openai/"):
		targetPath = "/v1beta1/endpoints/openapi" + strings.TrimPrefix(rest, "/openai")
	case strings.HasPrefix(rest, "/interactions") || strings.HasPrefix(rest, "/decisions"):
		targetPath = "/v1beta1" + rest
	default:
		targetPath = "/v1/publishers/google" + rest
	}

	var q url.Values
	if rawQuery != "" {
		q, err = url.ParseQuery(rawQuery)
		if err != nil {
			return "", fmt.Errorf("vertexnorm: invalid raw query: %w", err)
		}
	} else {
		q = url.Values{}
	}
	q.Del("key")
	if apiKey != "" {
		q.Set("key", apiKey)
	}
	encoded := q.Encode()
	if encoded != "" {
		return "https://aiplatform.googleapis.com" + targetPath + "?" + encoded, nil
	}
	return "https://aiplatform.googleapis.com" + targetPath, nil
}

// ReplaceTopLevelStringField locates a top-level string field inside a JSON
// object and replaces ONLY its value byte spans, preserving all other
// bytes, whitespace, key ordering, and nested payloads bit-for-bit.
// If the field appears multiple times at the top level, the last occurrence
// determines whether the field is a string (matching last-key-wins JSON
// semantics), and every matching top-level span is rewritten in one
// left-to-right pass so both first-key-wins and last-key-wins parsers observe
// newValue. This protects Gemini 4's 95% implicit prefix cache on Fast-Path traffic.
func ReplaceTopLevelStringField(raw []byte, fieldName, newValue string) ([]byte, bool, error) {
	spans, err := findTopLevelValueSpans(raw, fieldName)
	if err != nil || len(spans) == 0 {
		return raw, false, err
	}
	last := spans[len(spans)-1]
	if last.start >= last.end || raw[last.start] != '"' {
		return raw, false, nil
	}

	allEqual := true
	for _, sp := range spans {
		if sp.start >= sp.end || raw[sp.start] != '"' {
			allEqual = false
			continue
		}
		var current string
		if err := json.Unmarshal(raw[sp.start:sp.end], &current); err != nil {
			return raw, false, err
		}
		if current != newValue {
			allEqual = false
		}
	}
	if allEqual {
		return raw, false, nil
	}

	encoded, err := json.Marshal(newValue)
	if err != nil {
		return raw, false, err
	}

	totalDelta := 0
	for _, sp := range spans {
		totalDelta += len(encoded) - (sp.end - sp.start)
	}
	out := make([]byte, 0, len(raw)+totalDelta)
	cursor := 0
	for _, sp := range spans {
		out = append(out, raw[cursor:sp.start]...)
		out = append(out, encoded...)
		cursor = sp.end
	}
	out = append(out, raw[cursor:]...)
	return out, true, nil
}

// ExtractTopLevelStringField reads a top-level string field without parsing the full JSON tree.
// If the key appears multiple times at the top level, the last occurrence wins.
func ExtractTopLevelStringField(raw []byte, fieldName string) (string, bool) {
	valStart, valEnd, found, err := findTopLevelValueSpan(raw, fieldName)
	if err != nil || !found || valStart >= valEnd || raw[valStart] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw[valStart:valEnd], &s); err != nil {
		return "", false
	}
	return s, true
}

// ExtractTopLevelBoolField reads a top-level boolean field without parsing the full JSON tree.
// If the key appears multiple times at the top level, the last occurrence wins.
func ExtractTopLevelBoolField(raw []byte, fieldName string) (bool, bool) {
	valStart, valEnd, found, err := findTopLevelValueSpan(raw, fieldName)
	if err != nil || !found || valStart >= valEnd {
		return false, false
	}
	lit := bytes.TrimSpace(raw[valStart:valEnd])
	if bytes.Equal(lit, []byte("true")) {
		return true, true
	}
	if bytes.Equal(lit, []byte("false")) {
		return false, true
	}
	return false, false
}

type valueSpan struct {
	start int
	end   int
}

// findTopLevelValueSpan scans a JSON object at depth 1 and returns the exact
// byte offsets [start, end) of the final value associated with targetKey
// (matching last-key-wins JSON semantics) without heap allocations on the
// unescaped-key fast path.
func findTopLevelValueSpan(raw []byte, targetKey string) (int, int, bool, error) {
	var lastStart, lastEnd int
	found := false
	err := scanTopLevelKey(raw, targetKey, func(valStart, valEnd int) {
		lastStart = valStart
		lastEnd = valEnd
		found = true
	})
	if err != nil || !found {
		return 0, 0, false, err
	}
	return lastStart, lastEnd, true, nil
}

// findTopLevelValueSpans scans a JSON object at depth 1 through its closing
// brace and collects the exact byte offsets [start, end) of every value
// associated with targetKey in source order.
func findTopLevelValueSpans(raw []byte, targetKey string) ([]valueSpan, error) {
	var spans []valueSpan
	err := scanTopLevelKey(raw, targetKey, func(valStart, valEnd int) {
		spans = append(spans, valueSpan{start: valStart, end: valEnd})
	})
	if err != nil {
		return nil, err
	}
	return spans, nil
}

func scanTopLevelKey(raw []byte, targetKey string, onMatch func(valStart, valEnd int)) error {
	i := skipWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return nil
	}
	i = skipWS(raw, i+1)
	if i >= len(raw) {
		return fmt.Errorf("vertexnorm: unexpected EOF in JSON object")
	}
	if raw[i] == '}' {
		return nil
	}

	for {
		if raw[i] != '"' {
			return fmt.Errorf("vertexnorm: expected key string at offset %d", i)
		}

		keyStart := i
		keyEnd, err := scanJSONStringEnd(raw, i)
		if err != nil {
			return err
		}
		i = skipWS(raw, keyEnd)
		if i >= len(raw) || raw[i] != ':' {
			return fmt.Errorf("vertexnorm: expected ':' at offset %d", i)
		}
		i = skipWS(raw, i+1)
		valStart := i
		valEnd, err := scanJSONValueEnd(raw, valStart)
		if err != nil {
			return err
		}

		// Fast path comparison for unescaped keys.
		matched := false
		inner := raw[keyStart+1 : keyEnd-1]
		if bytes.IndexByte(inner, '\\') < 0 {
			matched = string(inner) == targetKey
		} else {
			var decodedKey string
			if err := json.Unmarshal(raw[keyStart:keyEnd], &decodedKey); err != nil {
				return err
			}
			matched = decodedKey == targetKey
		}

		if matched {
			onMatch(valStart, valEnd)
		}

		i = skipWS(raw, valEnd)
		if i >= len(raw) {
			return fmt.Errorf("vertexnorm: unexpected EOF in JSON object")
		}
		if raw[i] == '}' {
			return nil
		}
		if raw[i] != ',' {
			return fmt.Errorf("vertexnorm: expected ',' or '}' at offset %d", i)
		}
		i = skipWS(raw, i+1)
		if i >= len(raw) {
			return fmt.Errorf("vertexnorm: unexpected EOF in JSON object")
		}
	}
}

func skipWS(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func scanJSONStringEnd(b []byte, i int) (int, error) {
	if i >= len(b) || b[i] != '"' {
		return 0, fmt.Errorf("vertexnorm: invalid string start at %d", i)
	}
	i++
	for i < len(b) {
		q := bytes.IndexByte(b[i:], '"')
		if q < 0 {
			return 0, fmt.Errorf("vertexnorm: unterminated string")
		}
		bs := bytes.IndexByte(b[i:i+q], '\\')
		if bs < 0 {
			return i + q + 1, nil
		}
		i += bs + 2
	}
	return 0, fmt.Errorf("vertexnorm: unterminated string")
}

func scanJSONValueEnd(b []byte, i int) (int, error) {
	if i >= len(b) {
		return 0, fmt.Errorf("vertexnorm: unexpected EOF in value")
	}
	switch b[i] {
	case '"':
		return scanJSONStringEnd(b, i)
	case '{', '[':
		var stackBuf [64]byte
		stack := stackBuf[:0]
		for i < len(b) {
			switch b[i] {
			case '"':
				next, err := scanJSONStringEnd(b, i)
				if err != nil {
					return 0, err
				}
				i = next
				continue
			case '{':
				stack = append(stack, '}')
			case '[':
				stack = append(stack, ']')
			case '}', ']':
				if len(stack) == 0 || stack[len(stack)-1] != b[i] {
					return 0, fmt.Errorf("vertexnorm: unexpected %q at offset %d", b[i], i)
				}
				stack = stack[:len(stack)-1]
				if len(stack) == 0 {
					return i + 1, nil
				}
			}
			i++
		}
		return 0, fmt.Errorf("vertexnorm: unterminated composite value")
	default:
		start := i
		for i < len(b) {
			switch b[i] {
			case ',', '}', ']', ' ', '\t', '\r', '\n':
				if i == start {
					return 0, fmt.Errorf("vertexnorm: expected value at offset %d", start)
				}
				if !isValidJSONPrimitive(b[start:i]) {
					return 0, fmt.Errorf("vertexnorm: invalid literal %q at offset %d", b[start:i], start)
				}
				return i, nil
			}
			i++
		}
		if !isValidJSONPrimitive(b[start:i]) {
			return 0, fmt.Errorf("vertexnorm: invalid literal %q at offset %d", b[start:i], start)
		}
		return i, nil
	}
}

func isValidJSONPrimitive(lit []byte) bool {
	if len(lit) == 0 {
		return false
	}
	if bytes.Equal(lit, []byte("true")) || bytes.Equal(lit, []byte("false")) || bytes.Equal(lit, []byte("null")) {
		return true
	}
	// RFC 8259 JSON number: -? (0 | [1-9][0-9]*) (.[0-9]+)? ([eE][+-]?[0-9]+)?
	i := 0
	if lit[i] == '-' {
		i++
		if i >= len(lit) {
			return false
		}
	}
	if lit[i] == '0' {
		i++
	} else if lit[i] >= '1' && lit[i] <= '9' {
		i++
		for i < len(lit) && lit[i] >= '0' && lit[i] <= '9' {
			i++
		}
	} else {
		return false
	}
	if i < len(lit) && lit[i] == '.' {
		i++
		if i >= len(lit) || lit[i] < '0' || lit[i] > '9' {
			return false
		}
		for i < len(lit) && lit[i] >= '0' && lit[i] <= '9' {
			i++
		}
	}
	if i < len(lit) && (lit[i] == 'e' || lit[i] == 'E') {
		i++
		if i < len(lit) && (lit[i] == '+' || lit[i] == '-') {
			i++
		}
		if i >= len(lit) || lit[i] < '0' || lit[i] > '9' {
			return false
		}
		for i < len(lit) && lit[i] >= '0' && lit[i] <= '9' {
			i++
		}
	}
	return i == len(lit)
}

type byteEdit struct {
	start       int
	end         int
	replacement string
}

// isValidRoleValue reports whether raw JSON value val represents a non-empty,
// non-whitespace-only string. Unescaped strings are checked with zero
// allocations; escaped strings are decoded via json.Unmarshal.
func isValidRoleValue(val []byte) (bool, error) {
	if len(val) < 2 || val[0] != '"' || val[len(val)-1] != '"' {
		return false, nil
	}
	inner := val[1 : len(val)-1]
	if bytes.IndexByte(inner, '\\') < 0 {
		return len(bytes.TrimSpace(inner)) > 0, nil
	}
	var decoded string
	if err := json.Unmarshal(val, &decoded); err != nil {
		return false, err
	}
	return strings.TrimSpace(decoded) != "", nil
}

// EnsureVertexContentRoles checks Gemini :generateContent JSON payloads and
// injects `"role":"user"` into any contents[] object that omits "role" or sets
// it to an empty/whitespace/non-string value. Vertex AI rejects contents items
// without an explicit role, whereas AI Studio allows it.
//
// Scanning and splicing operate on exact byte spans so no-op calls perform zero
// heap allocations and mutated payloads preserve top-level key ordering,
// whitespace, and nested bytes outside the modified contents objects
// bit-for-bit (protecting Gemini 4 implicit prefix caches).
func EnsureVertexContentRoles(raw []byte) ([]byte, bool, error) {
	contentsStart, contentsEnd, found, err := findTopLevelValueSpan(raw, "contents")
	if err != nil {
		return raw, false, err
	}
	if !found || contentsStart >= contentsEnd || raw[contentsStart] != '[' {
		return raw, false, nil
	}
	if raw[contentsEnd-1] != ']' {
		return raw, false, fmt.Errorf("vertexnorm: malformed contents array")
	}

	limit := contentsEnd - 1
	i := skipWS(raw, contentsStart+1)
	if i == limit {
		return raw, false, nil
	}

	var edits []byteEdit
	for {
		if i >= limit {
			return raw, false, fmt.Errorf("vertexnorm: unexpected end of contents array at offset %d", i)
		}
		elemStart := i
		elemEnd, err := scanJSONValueEnd(raw[:limit], elemStart)
		if err != nil {
			return raw, false, err
		}

		if raw[elemStart] == '{' {
			elem := raw[elemStart:elemEnd]
			roleStart, roleEnd, roleFound, err := findTopLevelValueSpan(elem, "role")
			if err != nil {
				return raw, false, err
			}
			if !roleFound {
				firstNonWS := skipWS(elem, 1)
				if firstNonWS < len(elem) && elem[firstNonWS] == '}' {
					edits = append(edits, byteEdit{
						start:       elemStart + 1,
						end:         elemStart + 1,
						replacement: `"role":"user"`,
					})
				} else {
					edits = append(edits, byteEdit{
						start:       elemStart + 1,
						end:         elemStart + 1,
						replacement: `"role":"user",`,
					})
				}
			} else {
				valid, err := isValidRoleValue(elem[roleStart:roleEnd])
				if err != nil {
					return raw, false, err
				}
				if !valid {
					edits = append(edits, byteEdit{
						start:       elemStart + roleStart,
						end:         elemStart + roleEnd,
						replacement: `"user"`,
					})
				}
			}
		}

		i = skipWS(raw, elemEnd)
		if i == limit {
			break
		}
		if i > limit || raw[i] != ',' {
			return raw, false, fmt.Errorf("vertexnorm: expected ',' or ']' in contents array at offset %d", i)
		}
		i = skipWS(raw, i+1)
	}

	if len(edits) == 0 {
		return raw, false, nil
	}

	totalDelta := 0
	for _, ed := range edits {
		totalDelta += len(ed.replacement) - (ed.end - ed.start)
	}
	out := make([]byte, 0, len(raw)+totalDelta)
	cursor := 0
	for _, ed := range edits {
		out = append(out, raw[cursor:ed.start]...)
		out = append(out, ed.replacement...)
		cursor = ed.end
	}
	out = append(out, raw[cursor:]...)
	return out, true, nil
}

// VirtualFileMarker is the fast-path substring marker for GemMux managed virtual files.
var VirtualFileMarker = []byte("files/gmux_")

var (
	virtualFileEscapedSlash = []byte(`files\/gmux_`)
	virtualFileGmuxSub      = []byte("gmux_")
	virtualFileUnicodeEsc   = []byte(`\u00`)
)

// MaxUniqueVirtualFileLookups caps the number of distinct virtual file IDs
// resolved within a single RewriteVirtualFileURIs call to prevent DB lookup
// amplification DoS.
const MaxUniqueVirtualFileLookups = 128

// HasVirtualFileURI returns true if raw contains any GemMux virtual file reference
// (including JSON-escaped slash or unicode-escaped forms such as `files\/gmux_`
// or `\u0066iles/gmux_`). Runs in < 2 microseconds with zero allocations.
func HasVirtualFileURI(raw []byte) bool {
	if bytes.Contains(raw, VirtualFileMarker) || bytes.Contains(raw, virtualFileEscapedSlash) {
		return true
	}
	if bytes.IndexByte(raw, '\\') < 0 {
		return false
	}
	return bytes.Contains(raw, virtualFileGmuxSub) || bytes.Contains(raw, virtualFileUnicodeEsc)
}

// FileResolution represents a resolved upstream URI and its mandatory MIME type.
type FileResolution struct {
	URI      string
	MIMEType string
}

// RewriteVirtualFileURIs replaces GemMux virtual file URIs (`files/gmux_<id>` or
// `https://.../files/gmux_<id>`) with resolved upstream URIs (`gs://...` or AI Studio
// `files/...`) and automatically backfills Vertex-required mimeType / mime_type fields.
//
// It operates via byte-span JSON splicing so untouched keys, whitespace, and unicode
// escapes remain bit-for-bit identical (preserving Gemini 4 implicit prefix caches),
// and memoizes resolver results per call so duplicate virtual file IDs in one payload
// invoke resolve at most once.
func RewriteVirtualFileURIs(raw []byte, resolve func(gmuxID string) (FileResolution, error)) ([]byte, bool, error) {
	if !HasVirtualFileURI(raw) {
		return raw, false, nil
	}

	start := skipWS(raw, 0)
	if start >= len(raw) {
		return raw, false, fmt.Errorf("vertexnorm: unexpected EOF in JSON")
	}

	rw := &virtualFileRewriter{
		raw:     raw,
		resolve: resolve,
	}

	end, err := rw.scanValue(start)
	if err != nil {
		return raw, false, err
	}
	if tail := skipWS(raw, end); tail != len(raw) {
		return raw, false, fmt.Errorf("vertexnorm: unexpected trailing token at offset %d", tail)
	}
	if len(rw.edits) == 0 {
		return raw, false, nil
	}

	slices.SortStableFunc(rw.edits, func(a, b byteSpanEdit) int {
		if a.start < b.start {
			return -1
		}
		if a.start > b.start {
			return 1
		}
		if a.end < b.end {
			return -1
		}
		if a.end > b.end {
			return 1
		}
		return 0
	})

	totalDelta := 0
	for _, ed := range rw.edits {
		totalDelta += len(ed.replacement) - (ed.end - ed.start)
	}
	out := make([]byte, 0, len(raw)+totalDelta)
	cursor := 0
	for _, ed := range rw.edits {
		out = append(out, raw[cursor:ed.start]...)
		out = append(out, ed.replacement...)
		cursor = ed.end
	}
	out = append(out, raw[cursor:]...)
	return out, true, nil
}

type byteSpanEdit struct {
	start       int
	end         int
	replacement []byte
}

type virtualFileRewriter struct {
	raw     []byte
	resolve func(string) (FileResolution, error)
	cache   map[string]FileResolution
	edits   []byteSpanEdit
}

func (rw *virtualFileRewriter) resolveCached(gmuxID string) (FileResolution, error) {
	if rw.cache != nil {
		if res, ok := rw.cache[gmuxID]; ok {
			return res, nil
		}
		if len(rw.cache) >= MaxUniqueVirtualFileLookups {
			return FileResolution{}, fmt.Errorf("vertexnorm: too many unique virtual file references (limit %d)", MaxUniqueVirtualFileLookups)
		}
	}
	if rw.resolve == nil {
		return FileResolution{}, fmt.Errorf("vertexnorm: nil virtual file resolver")
	}
	res, err := rw.resolve(gmuxID)
	if err != nil {
		return FileResolution{}, err
	}
	if rw.cache == nil {
		rw.cache = make(map[string]FileResolution, 4)
	}
	rw.cache[gmuxID] = res
	return res, nil
}

func (rw *virtualFileRewriter) scanValue(i int) (int, error) {
	if i >= len(rw.raw) {
		return 0, fmt.Errorf("vertexnorm: unexpected EOF in JSON value")
	}
	end, err := scanJSONValueEnd(rw.raw, i)
	if err != nil {
		return 0, err
	}
	if !HasVirtualFileURI(rw.raw[i:end]) {
		return end, nil
	}
	switch rw.raw[i] {
	case '{':
		if err := rw.scanObject(i, end); err != nil {
			return 0, err
		}
	case '[':
		if err := rw.scanArray(i, end); err != nil {
			return 0, err
		}
	}
	return end, nil
}

func (rw *virtualFileRewriter) scanArray(arrStart, arrEnd int) error {
	i := skipWS(rw.raw, arrStart+1)
	if i >= arrEnd {
		return fmt.Errorf("vertexnorm: unexpected EOF in JSON array")
	}
	if rw.raw[i] == ']' {
		return nil
	}
	for {
		valEnd, err := rw.scanValue(i)
		if err != nil {
			return err
		}
		i = skipWS(rw.raw, valEnd)
		if i >= arrEnd {
			return fmt.Errorf("vertexnorm: unexpected EOF in JSON array")
		}
		if rw.raw[i] == ']' {
			return nil
		}
		if rw.raw[i] != ',' {
			return fmt.Errorf("vertexnorm: expected ',' or ']' at offset %d", i)
		}
		i = skipWS(rw.raw, i+1)
		if i >= arrEnd {
			return fmt.Errorf("vertexnorm: unexpected EOF in JSON array")
		}
		if rw.raw[i] == ']' {
			return fmt.Errorf("vertexnorm: trailing comma in JSON array at offset %d", i)
		}
	}
}

func (rw *virtualFileRewriter) scanObject(objStart, objEnd int) error {
	i := skipWS(rw.raw, objStart+1)
	if i >= objEnd {
		return fmt.Errorf("vertexnorm: unexpected EOF in JSON object")
	}
	if rw.raw[i] == '}' {
		return nil
	}

	var (
		hasCamelMIME  bool
		camelMIMESpan valueSpan
		hasSnakeMIME  bool
		snakeMIMESpan valueSpan
		needCamelMIME string
		needSnakeMIME string
		lastValEnd    int
	)

	for {
		if rw.raw[i] != '"' {
			return fmt.Errorf("vertexnorm: expected key string at offset %d", i)
		}
		keyStart := i
		keyEnd, err := scanJSONStringEnd(rw.raw, i)
		if err != nil {
			return err
		}

		i = skipWS(rw.raw, keyEnd)
		if i >= objEnd || rw.raw[i] != ':' {
			return fmt.Errorf("vertexnorm: expected ':' at offset %d", i)
		}
		i = skipWS(rw.raw, i+1)
		valStart := i
		valEnd, err := scanJSONValueEnd(rw.raw, valStart)
		if err != nil {
			return err
		}
		lastValEnd = valEnd

		keyName, err := matchRewriteObjectKey(rw.raw, keyStart, keyEnd)
		if err != nil {
			return err
		}

		switch keyName {
		case "fileUri", "file_uri", "uri":
			if rw.raw[valStart] == '"' && (bytes.Contains(rw.raw[valStart:valEnd], VirtualFileMarker) || bytes.IndexByte(rw.raw[valStart:valEnd], '\\') >= 0) {
				var strVal string
				if err := json.Unmarshal(rw.raw[valStart:valEnd], &strVal); err != nil {
					return err
				}
				if gmuxID, found := extractGmuxID(strVal); found {
					res, err := rw.resolveCached(gmuxID)
					if err != nil {
						return err
					}
					encodedURI, err := json.Marshal(res.URI)
					if err != nil {
						return err
					}
					rw.edits = append(rw.edits, byteSpanEdit{
						start:       valStart,
						end:         valEnd,
						replacement: encodedURI,
					})
					if res.MIMEType != "" {
						if keyName == "fileUri" {
							needCamelMIME = res.MIMEType
						} else {
							needSnakeMIME = res.MIMEType
						}
					}
				}
			}
		case "mimeType":
			hasCamelMIME = true
			camelMIMESpan = valueSpan{start: valStart, end: valEnd}
		case "mime_type":
			hasSnakeMIME = true
			snakeMIMESpan = valueSpan{start: valStart, end: valEnd}
		}

		if (rw.raw[valStart] == '{' || rw.raw[valStart] == '[') && HasVirtualFileURI(rw.raw[valStart:valEnd]) && !isPrunedRewriteSubtreeKey(rw.raw, keyStart, keyEnd) {
			if rw.raw[valStart] == '{' {
				if err := rw.scanObject(valStart, valEnd); err != nil {
					return err
				}
			} else {
				if err := rw.scanArray(valStart, valEnd); err != nil {
					return err
				}
			}
		}

		i = skipWS(rw.raw, valEnd)
		if i >= objEnd {
			return fmt.Errorf("vertexnorm: unexpected EOF in JSON object")
		}
		if rw.raw[i] == '}' {
			break
		}
		if rw.raw[i] != ',' {
			return fmt.Errorf("vertexnorm: expected ',' or '}' at offset %d", i)
		}
		i = skipWS(rw.raw, i+1)
		if i >= objEnd {
			return fmt.Errorf("vertexnorm: unexpected EOF in JSON object")
		}
	}

	if needCamelMIME != "" {
		if err := rw.applyMIMEBackfill("mimeType", needCamelMIME, hasCamelMIME, camelMIMESpan, lastValEnd); err != nil {
			return err
		}
	}
	if needSnakeMIME != "" {
		if err := rw.applyMIMEBackfill("mime_type", needSnakeMIME, hasSnakeMIME, snakeMIMESpan, lastValEnd); err != nil {
			return err
		}
	}
	return nil
}

func (rw *virtualFileRewriter) applyMIMEBackfill(fieldName, mimeType string, exists bool, span valueSpan, insertAt int) error {
	if exists {
		// Enforce authoritative server-verified MIME type to prevent client MIME spoofing.
		// Keep untouched bytes bit-for-bit when the client already supplied the matching MIME type.
		if rw.raw[span.start] == '"' {
			var cur string
			if err := json.Unmarshal(rw.raw[span.start:span.end], &cur); err != nil {
				return err
			}
			if strings.EqualFold(strings.TrimSpace(cur), strings.TrimSpace(mimeType)) {
				return nil
			}
		}
		encodedMIME, err := json.Marshal(mimeType)
		if err != nil {
			return err
		}
		// Drop any edits strictly contained within the replaced non-string value span.
		rw.dropEditsWithin(span.start, span.end)
		rw.edits = append(rw.edits, byteSpanEdit{
			start:       span.start,
			end:         span.end,
			replacement: encodedMIME,
		})
		return nil
	}

	encodedMIME, err := json.Marshal(mimeType)
	if err != nil {
		return err
	}
	insertion := make([]byte, 0, len(fieldName)+4+len(encodedMIME))
	insertion = append(insertion, ',', '"')
	insertion = append(insertion, fieldName...)
	insertion = append(insertion, '"', ':')
	insertion = append(insertion, encodedMIME...)
	rw.edits = append(rw.edits, byteSpanEdit{
		start:       insertAt,
		end:         insertAt,
		replacement: insertion,
	})
	return nil
}

func (rw *virtualFileRewriter) dropEditsWithin(start, end int) {
	n := 0
	for _, ed := range rw.edits {
		if ed.start >= start && ed.end <= end {
			continue
		}
		rw.edits[n] = ed
		n++
	}
	rw.edits = rw.edits[:n]
}

// isPrunedRewriteSubtreeKey reports whether a JSON object key names a tool,
// schema, or function-call subtree where virtual file URIs must never be
// rewritten (preventing internal GCS bucket URI disclosure via schema/tool echo).
func isPrunedRewriteSubtreeKey(raw []byte, keyStart, keyEnd int) bool {
	inner := raw[keyStart+1 : keyEnd-1]
	var key string
	if bytes.IndexByte(inner, '\\') < 0 {
		key = string(inner)
	} else {
		if err := json.Unmarshal(raw[keyStart:keyEnd], &key); err != nil {
			return false
		}
	}
	switch key {
	case "tools", "tool_declarations", "toolConfig", "tool_config",
		"functionDeclarations", "function_declarations",
		"functionCall", "function_call",
		"responseSchema", "response_schema",
		"responseJsonSchema", "response_json_schema",
		"parameters", "parametersJsonSchema", "parameters_json_schema":
		return true
	default:
		return false
	}
}

// matchRewriteObjectKey returns one of the five keys relevant to virtual file
// rewriting ("fileUri", "file_uri", "uri", "mimeType", "mime_type"), or "" for
// any other key. Escaped keys are decoded via json.Unmarshal.
func matchRewriteObjectKey(raw []byte, keyStart, keyEnd int) (string, error) {
	inner := raw[keyStart+1 : keyEnd-1]
	if bytes.IndexByte(inner, '\\') < 0 {
		switch string(inner) {
		case "fileUri":
			return "fileUri", nil
		case "file_uri":
			return "file_uri", nil
		case "uri":
			return "uri", nil
		case "mimeType":
			return "mimeType", nil
		case "mime_type":
			return "mime_type", nil
		default:
			return "", nil
		}
	}
	var decoded string
	if err := json.Unmarshal(raw[keyStart:keyEnd], &decoded); err != nil {
		return "", err
	}
	switch decoded {
	case "fileUri", "file_uri", "uri", "mimeType", "mime_type":
		return decoded, nil
	default:
		return "", nil
	}
}

func extractGmuxID(s string) (string, bool) {
	idx := strings.Index(s, "files/gmux_")
	if idx < 0 {
		return "", false
	}
	tail := s[idx+len("files/"):]
	// Stop at query/fragment/slash if any.
	for i := 0; i < len(tail); i++ {
		switch tail[i] {
		case '/', '?', '#', ' ':
			tail = tail[:i]
		}
	}
	if !strings.HasPrefix(tail, "gmux_") || len(tail) <= len("gmux_") {
		return "", false
	}
	return tail, true
}

// Protocol identifies a client-facing API protocol family.
type Protocol string

const (
	ProtocolGemini          Protocol = "gemini"
	ProtocolInteractions    Protocol = "interactions"
	ProtocolOpenAI          Protocol = "openai"
	ProtocolOpenAIResponses Protocol = "openai-responses"
	ProtocolAnthropic       Protocol = "anthropic"
)

// NormalizeErrorEnvelope translates upstream Google RPC errors or gateway errors
// into the error JSON schema expected by the downstream client SDK.
func NormalizeErrorEnvelope(proto Protocol, statusCode int, upstreamBody []byte) (string, []byte) {
	msg, rpcStatus := extractGoogleErrorMessage(upstreamBody)
	if msg == "" {
		msg = fmt.Sprintf("upstream returned HTTP %d", statusCode)
	}

	switch proto {
	case ProtocolAnthropic:
		errType := "api_error"
		switch statusCode {
		case 400:
			errType = "invalid_request_error"
		case 401:
			errType = "authentication_error"
		case 403:
			errType = "permission_error"
		case 404:
			errType = "not_found_error"
		case 429:
			errType = "rate_limit_error"
		case 529, 503:
			errType = "overloaded_error"
		}
		payload := map[string]any{
			"type": "error",
			"error": map[string]any{
				"type":    errType,
				"message": msg,
			},
		}
		b, _ := json.Marshal(payload)
		return "application/json", b

	case ProtocolOpenAI, ProtocolOpenAIResponses:
		errType := "api_error"
		errCode := strings.ToLower(rpcStatus)
		switch statusCode {
		case 400:
			errType = "invalid_request_error"
		case 401:
			errType = "authentication_error"
			if errCode == "" {
				errCode = "invalid_api_key"
			}
		case 403:
			errType = "permission_error"
		case 404:
			errType = "not_found_error"
			if errCode == "" {
				errCode = "model_not_found"
			}
		case 429:
			errType = "rate_limit_error"
			if errCode == "" {
				errCode = "rate_limit_exceeded"
			}
		case 503:
			errType = "server_error"
		}
		payload := map[string]any{
			"error": map[string]any{
				"message": msg,
				"type":    errType,
				"code":    errCode,
			},
		}
		b, _ := json.Marshal(payload)
		return "application/json", b

	default:
		// If upstream already returned a valid Google JSON error object, preserve it verbatim.
		trimmed := bytes.TrimSpace(upstreamBody)
		if len(trimmed) > 0 && trimmed[0] == '{' && bytes.Contains(trimmed, []byte(`"error"`)) {
			return "application/json", trimmed
		}
		if rpcStatus == "" {
			rpcStatus = httpStatusToGoogleStatus(statusCode)
		}
		payload := map[string]any{
			"error": map[string]any{
				"code":    statusCode,
				"message": msg,
				"status":  rpcStatus,
			},
		}
		b, _ := json.Marshal(payload)
		return "application/json", b
	}
}

func extractGoogleErrorMessage(body []byte) (string, string) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return "", ""
	}
	var env struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	if json.Unmarshal(trimmed, &env) == nil && env.Error.Message != "" {
		return env.Error.Message, env.Error.Status
	}
	// Some Google endpoints wrap errors in a JSON array `[{"error": ...}]`.
	var arr []struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	if json.Unmarshal(trimmed, &arr) == nil && len(arr) > 0 && arr[0].Error.Message != "" {
		return arr[0].Error.Message, arr[0].Error.Status
	}
	if len(trimmed) > 512 {
		trimmed = trimmed[:512]
	}
	return string(trimmed), ""
}

func httpStatusToGoogleStatus(code int) string {
	switch code {
	case 400:
		return "INVALID_ARGUMENT"
	case 401:
		return "UNAUTHENTICATED"
	case 403:
		return "PERMISSION_DENIED"
	case 404:
		return "NOT_FOUND"
	case 429:
		return "RESOURCE_EXHAUSTED"
	case 503:
		return "UNAVAILABLE"
	default:
		return "INTERNAL"
	}
}

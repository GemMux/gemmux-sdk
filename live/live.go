// Package live implements zero-dependency pure protocol helpers for both
// generations of Google real-time bidirectional APIs:
//   - Live Interactions API (WSS /v1beta/interactions/live, required for gemini-live-duplex-1)
//   - Legacy BidiGenerateContent API (WSS .../BidiGenerateContent, for gemini-4-live / transcribe-live-1)
//
// It handles first-frame model/Vertex-path rewriting, upstream WSS URL building,
// non-destructive server-frame billing telemetry tapping, and graceful cutoff frames.
package live

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/gemmux/gemmux-sdk/vertexnorm"
)

// Mode identifies the Live WebSocket protocol generation.
type Mode string

const (
	ModeLiveInteractions Mode = "live_interactions"
	ModeBidiLegacy       Mode = "bidi_generate_content"
)

// FrameTelemetry summarizes billing/session metadata tapped from a single server frame.
type FrameTelemetry struct {
	InteractionID    string
	Status           string
	PromptTokens     int64
	CachedTokens     int64
	OutputTokens     int64
	ThinkingTokens   int64
	AudioSeconds     float64
	VideoSeconds     float64
	StandbySeconds   float64
	HasVideoFrame    bool
	HasAudioActivity bool
}

// DetectMode classifies an incoming WebSocket request path.
func DetectMode(path string) (Mode, bool) {
	p := strings.ToLower(path)
	switch {
	case hasPathSegmentPrefix(p, "/v1beta/interactions/live") || hasPathSegmentPrefix(p, "/v1/interactions/live"):
		return ModeLiveInteractions, true
	case isBidiLegacyPath(p):
		return ModeBidiLegacy, true
	default:
		return "", false
	}
}

func hasPathSegmentPrefix(p, prefix string) bool {
	if !strings.HasPrefix(p, prefix) {
		return false
	}
	return len(p) == len(prefix) || p[len(prefix)] == '/'
}

func isBidiLegacyPath(p string) bool {
	if !strings.HasPrefix(p, "/ws/") {
		return false
	}
	rest := strings.TrimRight(p[len("/ws/"):], "/")
	for _, suffix := range []string{
		".bidigeneratecontent",
		"/bidigeneratecontent",
		".bidigeneratecontentconstrained",
		"/bidigeneratecontentconstrained",
	} {
		if strings.HasSuffix(rest, suffix) {
			service := rest[:len(rest)-len(suffix)]
			if strings.Trim(service, "./") != "" {
				return true
			}
		}
	}
	return false
}

// ExtractFirstFrameModel reads the requested model name from the initial WebSocket setup frame.
func ExtractFirstFrameModel(mode Mode, frame []byte) string {
	if len(frame) == 0 || frame[0] != '{' {
		return ""
	}
	if mode == ModeLiveInteractions {
		if m, ok := vertexnorm.ExtractTopLevelStringField(frame, "model"); ok && m != "" {
			return normalizeModelID(m)
		}
		var env struct {
			Setup struct {
				Model string `json:"model"`
			} `json:"setup"`
			Interaction struct {
				Model string `json:"model"`
			} `json:"interaction"`
		}
		if json.Unmarshal(frame, &env) == nil {
			if env.Setup.Model != "" {
				return normalizeModelID(env.Setup.Model)
			}
			if env.Interaction.Model != "" {
				return normalizeModelID(env.Interaction.Model)
			}
		}
		return ""
	}

	// BidiGenerateContent: {"setup": {"model": "models/gemini-4-live", ...}}
	var bidi struct {
		Setup struct {
			Model string `json:"model"`
		} `json:"setup"`
	}
	if json.Unmarshal(frame, &bidi) == nil && bidi.Setup.Model != "" {
		return normalizeModelID(bidi.Setup.Model)
	}
	return ""
}

// RewriteFirstFrameModel rewrites the model identifier inside the initial WebSocket setup
// frame for either AI Studio (`models/{m}` or `{m}`) or Vertex AI
// (`projects/{project}/locations/{loc}/publishers/google/models/{m}`).
func RewriteFirstFrameModel(mode Mode, frame []byte, backendFamily, projectID, location, upstreamModel string) ([]byte, bool, error) {
	if len(frame) == 0 || upstreamModel == "" {
		return frame, false, nil
	}
	canonical := strings.TrimPrefix(upstreamModel, "models/")
	targetModel := canonical
	if mode == ModeBidiLegacy {
		if strings.EqualFold(backendFamily, "vertex") {
			loc := vertexnorm.RegionForModel(canonical, location)
			targetModel = fmt.Sprintf("projects/%s/locations/%s/publishers/google/models/%s", projectID, loc, canonical)
		} else {
			targetModel = "models/" + canonical
		}
	} else if strings.EqualFold(backendFamily, "vertex") {
		loc := vertexnorm.RegionForModel(canonical, location)
		targetModel = fmt.Sprintf("projects/%s/locations/%s/publishers/google/models/%s", projectID, loc, canonical)
	}

	var doc map[string]any
	if err := json.Unmarshal(frame, &doc); err != nil {
		return frame, false, err
	}
	changed := false
	if setup, ok := doc["setup"].(map[string]any); ok {
		if cur, _ := setup["model"].(string); cur != targetModel {
			setup["model"] = targetModel
			changed = true
		}
	} else if _, hasTop := doc["model"]; hasTop {
		if cur, _ := doc["model"].(string); cur != targetModel {
			doc["model"] = targetModel
			changed = true
		}
	} else if inter, ok := doc["interaction"].(map[string]any); ok {
		if cur, _ := inter["model"].(string); cur != targetModel {
			inter["model"] = targetModel
			changed = true
		}
	}

	if !changed {
		return frame, false, nil
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return frame, false, err
	}
	return out, true, nil
}

// BuildUpstreamWSURL computes the upstream WebSocket URL and auth headers for AI Studio or Vertex AI.
func BuildUpstreamWSURL(mode Mode, backendFamily, aiStudioBaseURL, projectID, location, apiKey, bearerToken, authToken, rawQuery string) (string, http.Header, error) {
	switch mode {
	case ModeLiveInteractions, ModeBidiLegacy:
	default:
		return "", nil, fmt.Errorf("live: unsupported mode %q", mode)
	}

	headers := make(http.Header)
	q, _ := url.ParseQuery(rawQuery)
	if q == nil {
		q = url.Values{}
	}
	q.Del("key")
	q.Del("auth_token")

	if strings.EqualFold(backendFamily, "vertex") {
		loc := strings.TrimSpace(location)
		if loc == "" {
			loc = "global"
		}
		if loc != "global" && !isValidVertexLocation(loc) {
			return "", nil, fmt.Errorf("live: invalid vertex location %q", location)
		}
		host := "wss://aiplatform.googleapis.com"
		if loc != "global" {
			host = fmt.Sprintf("wss://%s-aiplatform.googleapis.com", loc)
		}
		var path string
		if mode == ModeLiveInteractions {
			proj := strings.TrimSpace(projectID)
			if proj == "" {
				return "", nil, fmt.Errorf("live: vertex project_id is required for %s", mode)
			}
			path = fmt.Sprintf("/v1beta1/projects/%s/locations/%s/interactions/live", url.PathEscape(proj), url.PathEscape(loc))
		} else {
			path = "/ws/google.cloud.aiplatform.v1beta1.LlmBidiService/BidiGenerateContent"
		}
		if bearerToken != "" {
			headers.Set("Authorization", "Bearer "+bearerToken)
		} else if apiKey != "" {
			q.Set("key", apiKey)
		}
		if authToken != "" {
			q.Set("auth_token", authToken)
		}
		if enc := q.Encode(); enc != "" {
			return host + path + "?" + enc, headers, nil
		}
		return host + path, headers, nil
	}

	// Google AI Studio (supports custom base_url http/https/ws/wss -> ws/wss)
	base := strings.TrimSpace(aiStudioBaseURL)
	if base == "" {
		base = "https://generativelanguage.googleapis.com"
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", nil, fmt.Errorf("live: invalid aiStudioBaseURL %q: %w", aiStudioBaseURL, err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "ws":
		u.Scheme = "ws"
	case "https", "wss":
		u.Scheme = "wss"
	default:
		return "", nil, fmt.Errorf("live: unsupported aiStudioBaseURL scheme %q", u.Scheme)
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", nil, fmt.Errorf("live: aiStudioBaseURL missing host %q", aiStudioBaseURL)
	}

	var path string
	if mode == ModeLiveInteractions {
		path = "/v1beta/interactions/live"
	} else {
		path = "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
	}

	if authToken != "" {
		q.Set("auth_token", authToken)
	} else if apiKey != "" {
		headers.Set("x-goog-api-key", apiKey)
	}
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawPath = ""
	u.RawQuery = q.Encode()
	u.Fragment = ""
	return u.String(), headers, nil
}

// isValidVertexLocation reports whether loc is a valid lowercase DNS label
// (a-z, 0-9, and internal hyphens only, 1..63 characters) so host injection cannot occur.
func isValidVertexLocation(loc string) bool {
	if len(loc) == 0 || len(loc) > 63 {
		return false
	}
	if loc[0] == '-' || loc[len(loc)-1] == '-' {
		return false
	}
	for i := 0; i < len(loc); i++ {
		c := loc[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if !isLower && !isDigit && c != '-' {
			return false
		}
	}
	return true
}

type serverFrameUsage struct {
	TotalInputTokens   int64   `json:"total_input_tokens"`
	TotalCachedTokens  int64   `json:"total_cached_tokens"`
	TotalOutputTokens  int64   `json:"total_output_tokens"`
	TotalThoughtTokens int64   `json:"total_thought_tokens"`
	AudioSeconds       float64 `json:"audio_seconds"`
	VideoSeconds       float64 `json:"video_seconds"`
	StandbySeconds     float64 `json:"standby_seconds"`
}

func (u serverFrameUsage) hasTokens() bool {
	return u.TotalInputTokens > 0 ||
		u.TotalCachedTokens > 0 ||
		u.TotalOutputTokens > 0 ||
		u.TotalThoughtTokens > 0
}

// TapServerFrame extracts non-destructive usage, status, and duration telemetry from server JSON frames.
func TapServerFrame(frame []byte) FrameTelemetry {
	var t FrameTelemetry
	trimmed := bytes.TrimSpace(frame)
	if len(trimmed) == 0 || trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
		return t
	}
	// Quick skip for pure media delta frames lacking usage/status/interaction metadata.
	if !bytes.Contains(trimmed, []byte(`"usage"`)) &&
		!bytes.Contains(trimmed, []byte(`"usageMetadata"`)) &&
		!bytes.Contains(trimmed, []byte(`"status"`)) &&
		!bytes.Contains(trimmed, []byte(`"session_duration_seconds"`)) &&
		!bytes.Contains(trimmed, []byte(`"interaction"`)) {
		if bytes.Contains(trimmed, []byte(`"interaction_id"`)) {
			if id, ok := vertexnorm.ExtractTopLevelStringField(trimmed, "interaction_id"); ok {
				t.InteractionID = id
			}
		}
		return t
	}

	var parsed struct {
		Type          string `json:"type"`
		Status        string `json:"status"`
		InteractionID string `json:"interaction_id"`
		Interaction   struct {
			ID     string           `json:"id"`
			Status string           `json:"status"`
			Usage  serverFrameUsage `json:"usage"`
		} `json:"interaction"`
		UsageMetadata struct {
			PromptTokenCount        int64 `json:"promptTokenCount"`
			CachedContentTokenCount int64 `json:"cachedContentTokenCount"`
			CandidatesTokenCount    int64 `json:"candidatesTokenCount"`
			ResponseTokenCount      int64 `json:"responseTokenCount"`
			ThoughtsTokenCount      int64 `json:"thoughtsTokenCount"`
		} `json:"usageMetadata"`
		Usage                  serverFrameUsage `json:"usage"`
		SessionDurationSeconds float64          `json:"session_duration_seconds"`
	}
	if json.Unmarshal(trimmed, &parsed) != nil {
		return t
	}

	t.InteractionID = parsed.InteractionID
	if t.InteractionID == "" {
		t.InteractionID = parsed.Interaction.ID
	}
	t.Status = parsed.Status
	if t.Status == "" {
		t.Status = parsed.Interaction.Status
	}

	if parsed.UsageMetadata.PromptTokenCount > 0 ||
		parsed.UsageMetadata.CachedContentTokenCount > 0 ||
		parsed.UsageMetadata.CandidatesTokenCount > 0 ||
		parsed.UsageMetadata.ResponseTokenCount > 0 ||
		parsed.UsageMetadata.ThoughtsTokenCount > 0 {
		t.PromptTokens = parsed.UsageMetadata.PromptTokenCount
		t.CachedTokens = parsed.UsageMetadata.CachedContentTokenCount
		t.OutputTokens = parsed.UsageMetadata.CandidatesTokenCount
		if t.OutputTokens == 0 {
			t.OutputTokens = parsed.UsageMetadata.ResponseTokenCount
		}
		t.ThinkingTokens = parsed.UsageMetadata.ThoughtsTokenCount
	} else if parsed.Usage.hasTokens() {
		t.PromptTokens = parsed.Usage.TotalInputTokens
		t.CachedTokens = parsed.Usage.TotalCachedTokens
		t.OutputTokens = parsed.Usage.TotalOutputTokens
		t.ThinkingTokens = parsed.Usage.TotalThoughtTokens
	} else if parsed.Interaction.Usage.hasTokens() {
		t.PromptTokens = parsed.Interaction.Usage.TotalInputTokens
		t.CachedTokens = parsed.Interaction.Usage.TotalCachedTokens
		t.OutputTokens = parsed.Interaction.Usage.TotalOutputTokens
		t.ThinkingTokens = parsed.Interaction.Usage.TotalThoughtTokens
	}

	t.AudioSeconds = parsed.Usage.AudioSeconds
	if t.AudioSeconds == 0 {
		t.AudioSeconds = parsed.Interaction.Usage.AudioSeconds
	}
	if t.AudioSeconds == 0 && parsed.SessionDurationSeconds > 0 {
		t.AudioSeconds = parsed.SessionDurationSeconds
	}
	t.VideoSeconds = parsed.Usage.VideoSeconds
	if t.VideoSeconds == 0 {
		t.VideoSeconds = parsed.Interaction.Usage.VideoSeconds
	}
	t.StandbySeconds = parsed.Usage.StandbySeconds
	if t.StandbySeconds == 0 {
		t.StandbySeconds = parsed.Interaction.Usage.StandbySeconds
	}
	return t
}

// TapClientFrame inspects a client WebSocket JSON frame for video modality & non-silent activity.
func TapClientFrame(frame []byte) (hasVideo bool, hasActivity bool) {
	if len(frame) == 0 || frame[0] != '{' {
		return false, false
	}
	if bytes.Contains(frame, []byte("input.video.append")) || bytes.Contains(frame, []byte("image/jpeg")) {
		hasVideo = true
		hasActivity = true
	}
	if bytes.Contains(frame, []byte("input.audio.activity_start")) ||
		bytes.Contains(frame, []byte(`"clientContent"`)) ||
		bytes.Contains(frame, []byte(`"type":"input"`)) {
		hasActivity = true
	}
	// Non-zero PCM audio chunks count as activity; pure silence keepalives (mostly 'A' in base64) do not reset silence timer.
	if bytes.Contains(frame, []byte("input.audio.append")) || bytes.Contains(frame, []byte("realtimeInput")) {
		if !isLikelyBase64Silence(frame) {
			hasActivity = true
		}
	}
	return hasVideo, hasActivity
}

// isLikelyBase64Silence detects continuous zero-PCM keepalive chunks (`AAAAAAAA...`).
func isLikelyBase64Silence(frame []byte) bool {
	return bytes.Contains(frame, []byte("AAAAAAAAAAAAAAAAAAAA"))
}

// BuildCompleteFrame builds the graceful stop event for Live Interactions cutoff.
func BuildCompleteFrame(interactionID string) []byte {
	payload := map[string]any{"type": "interaction.complete"}
	if id := strings.TrimSpace(interactionID); id != "" {
		payload["interaction_id"] = id
	}
	b, _ := json.Marshal(payload)
	return b
}

func normalizeModelID(m string) string {
	m = strings.TrimSpace(m)
	if idx := strings.LastIndex(m, "/models/"); idx >= 0 {
		return m[idx+len("/models/"):]
	}
	return strings.TrimPrefix(m, "models/")
}

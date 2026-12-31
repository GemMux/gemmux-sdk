package live

import (
	"strings"
	"testing"
)

func TestRewriteFirstFrameModelAndWSURLs(t *testing.T) {
	frame := []byte(`{"setup":{"model":"models/my-live-alias","generationConfig":{"responseModalities":["AUDIO"]}}}`)
	if m := ExtractFirstFrameModel(ModeBidiLegacy, frame); m != "my-live-alias" {
		t.Fatalf("expected my-live-alias, got %q", m)
	}

	outVtx, changed, err := RewriteFirstFrameModel(ModeBidiLegacy, frame, "vertex", "gcp-proj", "us", "gemini-4-live")
	if err != nil || !changed {
		t.Fatalf("rewrite vertex failed: changed=%v err=%v", changed, err)
	}
	if !strings.Contains(string(outVtx), "projects/gcp-proj/locations/us/publishers/google/models/gemini-4-live") {
		t.Fatalf("unexpected vertex rewritten setup: %s", outVtx)
	}

	wsURL, hdrs, err := BuildUpstreamWSURL(ModeLiveInteractions, "aistudio", "https://proxy.example.com", "", "", "secret-key", "", "", "alt=json")
	if err != nil {
		t.Fatalf("build ws url: %v", err)
	}
	if wsURL != "wss://proxy.example.com/v1beta/interactions/live?alt=json" || hdrs.Get("x-goog-api-key") != "secret-key" {
		t.Fatalf("unexpected ws url=%q hdrs=%v", wsURL, hdrs)
	}
}

func TestTapFramesAndSilenceDetection(t *testing.T) {
	srv := []byte(`{"type":"interaction.status_update","interaction_id":"v1_live_1","usage":{"total_thought_tokens":320,"audio_seconds":45}}`)
	tel := TapServerFrame(srv)
	if tel.InteractionID != "v1_live_1" || tel.ThinkingTokens != 320 || tel.AudioSeconds != 45 {
		t.Fatalf("unexpected telemetry: %+v", tel)
	}

	silenceFrame := []byte(`{"type":"input.audio.append","data":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}`)
	_, active := TapClientFrame(silenceFrame)
	if active {
		t.Fatalf("zero-PCM keepalive frame should not reset silence timer")
	}

	videoFrame := []byte(`{"type":"input.video.append","mime_type":"image/jpeg","data":"/9j/4AAQ"}`)
	hasVid, activeVid := TapClientFrame(videoFrame)
	if !hasVid || !activeVid {
		t.Fatalf("expected video frame detected")
	}
}

func TestBuildUpstreamWSURL(t *testing.T) {
	maxLabel := strings.Repeat("a", 63)

	tests := []struct {
		name            string
		mode            Mode
		backendFamily   string
		aiStudioBaseURL string
		projectID       string
		location        string
		apiKey          string
		bearerToken     string
		authToken       string
		rawQuery        string
		wantURL         string
		wantHeaderKey   string
		wantHeaderVal   string
		wantNoHeader    []string
	}{
		{
			name:          "vertex live interactions global default with bearer token and stripped client creds",
			mode:          ModeLiveInteractions,
			backendFamily: "vertex",
			projectID:     " my-gcp-proj ",
			location:      "",
			apiKey:        "ignored-when-bearer-present",
			bearerToken:   "ya29.secret",
			authToken:     "",
			rawQuery:      "key=leaked-key&auth_token=leaked-tok&alt=json",
			wantURL:       "wss://aiplatform.googleapis.com/v1beta1/projects/my-gcp-proj/locations/global/interactions/live?alt=json",
			wantHeaderKey: "Authorization",
			wantHeaderVal: "Bearer ya29.secret",
			wantNoHeader:  []string{"x-goog-api-key"},
		},
		{
			name:          "vertex live interactions regional with api key and explicit auth token",
			mode:          ModeLiveInteractions,
			backendFamily: "VERTEX",
			projectID:     "my-proj",
			location:      " us-central1 ",
			apiKey:        "vtx-express-key",
			authToken:     "explicit-tok",
			rawQuery:      "key=client-key&auth_token=client-tok&alt=json",
			wantURL:       "wss://us-central1-aiplatform.googleapis.com/v1beta1/projects/my-proj/locations/us-central1/interactions/live?alt=json&auth_token=explicit-tok&key=vtx-express-key",
			wantNoHeader:  []string{"Authorization", "x-goog-api-key"},
		},
		{
			name:          "vertex live interactions global whitespace only defaults to global",
			mode:          ModeLiveInteractions,
			backendFamily: "vertex",
			projectID:     "my-proj",
			location:      "   ",
			bearerToken:   "tok",
			wantURL:       "wss://aiplatform.googleapis.com/v1beta1/projects/my-proj/locations/global/interactions/live",
			wantHeaderKey: "Authorization",
			wantHeaderVal: "Bearer tok",
		},
		{
			name:          "vertex live interactions 63 char dns label",
			mode:          ModeLiveInteractions,
			backendFamily: "vertex",
			projectID:     "my-proj",
			location:      maxLabel,
			bearerToken:   "tok",
			wantURL:       "wss://" + maxLabel + "-aiplatform.googleapis.com/v1beta1/projects/my-proj/locations/" + maxLabel + "/interactions/live",
			wantHeaderKey: "Authorization",
			wantHeaderVal: "Bearer tok",
		},
		{
			name:          "vertex bidi legacy regional allows empty projectID and strips client tokens",
			mode:          ModeBidiLegacy,
			backendFamily: "vertex",
			projectID:     "",
			location:      "europe-west4",
			bearerToken:   "ya29.bidi",
			rawQuery:      "key=evil&auth_token=evil2",
			wantURL:       "wss://europe-west4-aiplatform.googleapis.com/ws/google.cloud.aiplatform.v1beta1.LlmBidiService/BidiGenerateContent",
			wantHeaderKey: "Authorization",
			wantHeaderVal: "Bearer ya29.bidi",
		},
		{
			name:          "vertex bidi legacy global with api key",
			mode:          ModeBidiLegacy,
			backendFamily: "vertex",
			location:      "global",
			apiKey:        "express-key",
			wantURL:       "wss://aiplatform.googleapis.com/ws/google.cloud.aiplatform.v1beta1.LlmBidiService/BidiGenerateContent?key=express-key",
			wantNoHeader:  []string{"Authorization"},
		},
		{
			name:            "aistudio live interactions default base URL with api key strips client creds",
			mode:            ModeLiveInteractions,
			backendFamily:   "aistudio",
			aiStudioBaseURL: "",
			apiKey:          "ai-key",
			rawQuery:        "key=client-key&auth_token=client-tok&alt=json",
			wantURL:         "wss://generativelanguage.googleapis.com/v1beta/interactions/live?alt=json",
			wantHeaderKey:   "x-goog-api-key",
			wantHeaderVal:   "ai-key",
			wantNoHeader:    []string{"Authorization"},
		},
		{
			name:            "aistudio live interactions whitespace base URL defaults to googleapis",
			mode:            ModeLiveInteractions,
			backendFamily:   "",
			aiStudioBaseURL: "   ",
			apiKey:          "ai-key",
			wantURL:         "wss://generativelanguage.googleapis.com/v1beta/interactions/live",
			wantHeaderKey:   "x-goog-api-key",
			wantHeaderVal:   "ai-key",
		},
		{
			name:            "aistudio live interactions authToken overrides apiKey header",
			mode:            ModeLiveInteractions,
			backendFamily:   "aistudio",
			aiStudioBaseURL: "https://generativelanguage.googleapis.com",
			apiKey:          "ai-key",
			authToken:       "ephemeral-tok",
			rawQuery:        "auth_token=leaked&alt=json",
			wantURL:         "wss://generativelanguage.googleapis.com/v1beta/interactions/live?alt=json&auth_token=ephemeral-tok",
			wantNoHeader:    []string{"x-goog-api-key", "Authorization"},
		},
		{
			name:            "aistudio bidi legacy http scheme normalized to ws with base path and port",
			mode:            ModeBidiLegacy,
			backendFamily:   "aistudio",
			aiStudioBaseURL: "  HTTP://proxy.example.com:8080/custom/base/  ",
			apiKey:          "ai-key",
			rawQuery:        "key=leaked&auth_token=leaked2&alt=json",
			wantURL:         "ws://proxy.example.com:8080/custom/base/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent?alt=json",
			wantHeaderKey:   "x-goog-api-key",
			wantHeaderVal:   "ai-key",
		},
		{
			name:            "aistudio uppercase HTTPS scheme normalized to wss",
			mode:            ModeLiveInteractions,
			backendFamily:   "aistudio",
			aiStudioBaseURL: "HTTPS://proxy.example.com/",
			apiKey:          "ai-key",
			wantURL:         "wss://proxy.example.com/v1beta/interactions/live",
			wantHeaderKey:   "x-goog-api-key",
			wantHeaderVal:   "ai-key",
		},
		{
			name:            "aistudio uppercase WS scheme preserved as lowercase ws",
			mode:            ModeLiveInteractions,
			backendFamily:   "aistudio",
			aiStudioBaseURL: "WS://127.0.0.1:9000/gw",
			apiKey:          "ai-key",
			wantURL:         "ws://127.0.0.1:9000/gw/v1beta/interactions/live",
			wantHeaderKey:   "x-goog-api-key",
			wantHeaderVal:   "ai-key",
		},
		{
			name:            "aistudio uppercase WSS scheme preserved as lowercase wss",
			mode:            ModeBidiLegacy,
			backendFamily:   "aistudio",
			aiStudioBaseURL: "WSS://proxy.example.com",
			apiKey:          "ai-key",
			wantURL:         "wss://proxy.example.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent",
			wantHeaderKey:   "x-goog-api-key",
			wantHeaderVal:   "ai-key",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotURL, gotHdrs, err := BuildUpstreamWSURL(
				tc.mode,
				tc.backendFamily,
				tc.aiStudioBaseURL,
				tc.projectID,
				tc.location,
				tc.apiKey,
				tc.bearerToken,
				tc.authToken,
				tc.rawQuery,
			)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotURL != tc.wantURL {
				t.Fatalf("url mismatch:\n got:  %q\n want: %q", gotURL, tc.wantURL)
			}
			if tc.wantHeaderKey != "" {
				if got := gotHdrs.Get(tc.wantHeaderKey); got != tc.wantHeaderVal {
					t.Fatalf("header %q = %q, want %q", tc.wantHeaderKey, got, tc.wantHeaderVal)
				}
			}
			for _, h := range tc.wantNoHeader {
				if got := gotHdrs.Get(h); got != "" {
					t.Fatalf("expected header %q to be absent, got %q", h, got)
				}
			}
		})
	}
}

func TestBuildUpstreamWSURLErrors(t *testing.T) {
	tooLongLabel := strings.Repeat("a", 64)

	tests := []struct {
		name            string
		mode            Mode
		backendFamily   string
		aiStudioBaseURL string
		projectID       string
		location        string
	}{
		{
			name:          "empty mode on aistudio",
			mode:          "",
			backendFamily: "aistudio",
		},
		{
			name:          "unknown mode on vertex",
			mode:          Mode("unknown_mode"),
			backendFamily: "vertex",
			projectID:     "my-proj",
			location:      "global",
		},
		{
			name:          "empty vertex projectID in live interactions",
			mode:          ModeLiveInteractions,
			backendFamily: "vertex",
			projectID:     "",
			location:      "global",
		},
		{
			name:          "whitespace vertex projectID in live interactions",
			mode:          ModeLiveInteractions,
			backendFamily: "vertex",
			projectID:     "   ",
			location:      "us-central1",
		},
		{
			name:          "vertex location with dot host injection",
			mode:          ModeLiveInteractions,
			backendFamily: "vertex",
			projectID:     "my-proj",
			location:      "us.evil",
		},
		{
			name:          "vertex location with slash host injection",
			mode:          ModeLiveInteractions,
			backendFamily: "vertex",
			projectID:     "my-proj",
			location:      "us/evil",
		},
		{
			name:          "vertex location with at-sign host injection",
			mode:          ModeLiveInteractions,
			backendFamily: "vertex",
			projectID:     "my-proj",
			location:      "us@evil",
		},
		{
			name:          "vertex location with internal whitespace",
			mode:          ModeLiveInteractions,
			backendFamily: "vertex",
			projectID:     "my-proj",
			location:      "us central1",
		},
		{
			name:          "vertex location with leading hyphen",
			mode:          ModeBidiLegacy,
			backendFamily: "vertex",
			location:      "-us",
		},
		{
			name:          "vertex location with trailing hyphen",
			mode:          ModeBidiLegacy,
			backendFamily: "vertex",
			location:      "us-",
		},
		{
			name:          "vertex location with uppercase letters",
			mode:          ModeLiveInteractions,
			backendFamily: "vertex",
			projectID:     "my-proj",
			location:      "US-CENTRAL1",
		},
		{
			name:          "vertex location exceeding 63 chars",
			mode:          ModeLiveInteractions,
			backendFamily: "vertex",
			projectID:     "my-proj",
			location:      tooLongLabel,
		},
		{
			name:            "aistudio schemeless host",
			mode:            ModeLiveInteractions,
			backendFamily:   "aistudio",
			aiStudioBaseURL: "proxy.example.com",
		},
		{
			name:            "aistudio unsupported ftp scheme",
			mode:            ModeLiveInteractions,
			backendFamily:   "aistudio",
			aiStudioBaseURL: "ftp://proxy.example.com",
		},
		{
			name:            "aistudio empty host with https",
			mode:            ModeLiveInteractions,
			backendFamily:   "aistudio",
			aiStudioBaseURL: "https://",
		},
		{
			name:            "aistudio empty host with path",
			mode:            ModeBidiLegacy,
			backendFamily:   "aistudio",
			aiStudioBaseURL: "wss:///v1beta",
		},
		{
			name:            "aistudio port only host",
			mode:            ModeLiveInteractions,
			backendFamily:   "aistudio",
			aiStudioBaseURL: "https://:8080",
		},
		{
			name:            "aistudio malformed URL",
			mode:            ModeLiveInteractions,
			backendFamily:   "aistudio",
			aiStudioBaseURL: "https://[::1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotURL, gotHdrs, err := BuildUpstreamWSURL(
				tc.mode,
				tc.backendFamily,
				tc.aiStudioBaseURL,
				tc.projectID,
				tc.location,
				"key",
				"bearer",
				"",
				"alt=json",
			)
			if err == nil {
				t.Fatalf("expected error, got nil (url=%q hdrs=%v)", gotURL, gotHdrs)
			}
		})
	}
}

package live

import (
	"bytes"
	"encoding/json"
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

func TestTapServerFrame(t *testing.T) {
	tests := []struct {
		name  string
		frame string
		want  FrameTelemetry
	}{
		{
			name:  "bidi usageMetadata responseTokenCount fallback",
			frame: `{"usageMetadata":{"promptTokenCount":120,"responseTokenCount":85,"thoughtsTokenCount":15,"cachedContentTokenCount":30}}`,
			want: FrameTelemetry{
				PromptTokens:   120,
				CachedTokens:   30,
				OutputTokens:   85,
				ThinkingTokens: 15,
			},
		},
		{
			name:  "bidi usageMetadata responseTokenCount only",
			frame: `{"usageMetadata":{"responseTokenCount":64}}`,
			want: FrameTelemetry{
				OutputTokens: 64,
			},
		},
		{
			name:  "bidi usageMetadata candidatesTokenCount takes precedence over responseTokenCount",
			frame: `{"usageMetadata":{"promptTokenCount":50,"candidatesTokenCount":40,"responseTokenCount":99}}`,
			want: FrameTelemetry{
				PromptTokens: 50,
				OutputTokens: 40,
			},
		},
		{
			name:  "bidi usageMetadata cached-only frame",
			frame: `{"usageMetadata":{"cachedContentTokenCount":256}}`,
			want: FrameTelemetry{
				CachedTokens: 256,
			},
		},
		{
			name:  "bidi usageMetadata thinking-only frame",
			frame: `{"usageMetadata":{"thoughtsTokenCount":180}}`,
			want: FrameTelemetry{
				ThinkingTokens: 180,
			},
		},
		{
			name:  "top-level usage thinking-only frame",
			frame: `{"type":"interaction.status_update","interaction_id":"int_think","usage":{"total_thought_tokens":420}}`,
			want: FrameTelemetry{
				InteractionID:  "int_think",
				ThinkingTokens: 420,
			},
		},
		{
			name:  "top-level usage cached-only frame",
			frame: `{"type":"interaction.status_update","interaction_id":"int_cache","usage":{"total_cached_tokens":512}}`,
			want: FrameTelemetry{
				InteractionID: "int_cache",
				CachedTokens:  512,
			},
		},
		{
			name:  "nested interaction usage durations and tokens",
			frame: `{"type":"interaction.completed","interaction":{"id":"int_nested_1","status":"completed","usage":{"total_input_tokens":100,"total_cached_tokens":20,"total_output_tokens":55,"total_thought_tokens":12,"audio_seconds":18.5,"video_seconds":6.25,"standby_seconds":3.5}}}`,
			want: FrameTelemetry{
				InteractionID:  "int_nested_1",
				Status:         "completed",
				PromptTokens:   100,
				CachedTokens:   20,
				OutputTokens:   55,
				ThinkingTokens: 12,
				AudioSeconds:   18.5,
				VideoSeconds:   6.25,
				StandbySeconds: 3.5,
			},
		},
		{
			name:  "nested interaction usage thinking-only frame",
			frame: `{"interaction":{"id":"int_nested_think","usage":{"total_thought_tokens":95}}}`,
			want: FrameTelemetry{
				InteractionID:  "int_nested_think",
				ThinkingTokens: 95,
			},
		},
		{
			name:  "nested interaction usage cached-only frame",
			frame: `{"interaction":{"id":"int_nested_cache","usage":{"total_cached_tokens":77}}}`,
			want: FrameTelemetry{
				InteractionID: "int_nested_cache",
				CachedTokens:  77,
			},
		},
		{
			name:  "nested interaction usage duration-only frame",
			frame: `{"interaction":{"id":"int_nested_dur","usage":{"audio_seconds":12.0,"video_seconds":4.5,"standby_seconds":1.25}}}`,
			want: FrameTelemetry{
				InteractionID:  "int_nested_dur",
				AudioSeconds:   12.0,
				VideoSeconds:   4.5,
				StandbySeconds: 1.25,
			},
		},
		{
			name:  "top-level usage durations take precedence with nested fallback for zero fields",
			frame: `{"usage":{"audio_seconds":30.0},"interaction":{"id":"int_mix","usage":{"audio_seconds":10.0,"video_seconds":7.5,"standby_seconds":2.0}}}`,
			want: FrameTelemetry{
				InteractionID:  "int_mix",
				AudioSeconds:   30.0,
				VideoSeconds:   7.5,
				StandbySeconds: 2.0,
			},
		},
		{
			name:  "top-level status without nested interaction",
			frame: `{"type":"session.update","status":"in_progress"}`,
			want: FrameTelemetry{
				Status: "in_progress",
			},
		},
		{
			name:  "top-level status takes precedence over nested interaction status",
			frame: `{"status":"failed","interaction":{"id":"int_stat","status":"in_progress"}}`,
			want: FrameTelemetry{
				InteractionID: "int_stat",
				Status:        "failed",
			},
		},
		{
			name:  "standalone session_duration_seconds frame",
			frame: `{"type":"session.heartbeat","session_duration_seconds":42.75}`,
			want: FrameTelemetry{
				AudioSeconds: 42.75,
			},
		},
		{
			name:  "leading spaces tabs and newlines",
			frame: " \t\r\n  {\"interaction_id\":\"int_ws\",\"status\":\"completed\",\"usage\":{\"total_output_tokens\":88,\"audio_seconds\":9.5}} \n",
			want: FrameTelemetry{
				InteractionID: "int_ws",
				Status:        "completed",
				OutputTokens:  88,
				AudioSeconds:  9.5,
			},
		},
		{
			name:  "pure audio frame hits fast skip path",
			frame: `{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"mimeType":"audio/pcm;rate=24000","data":"AAAA"}}]},"turnComplete":false}}`,
			want:  FrameTelemetry{},
		},
		{
			name:  "empty frame",
			frame: "",
			want:  FrameTelemetry{},
		},
		{
			name:  "whitespace-only frame",
			frame: "  \t\n  ",
			want:  FrameTelemetry{},
		},
		{
			name:  "non-object json frame",
			frame: `  ["usage", "status"]`,
			want:  FrameTelemetry{},
		},
		{
			name:  "malformed json with telemetry keyword",
			frame: `{"usage": {broken`,
			want:  FrameTelemetry{},
		},
		{
			name:  "large 64KiB live interactions media delta extracts interaction_id on fast path",
			frame: `{"type":"interaction.delta","interaction_id":"int_delta_64k","delta":{"type":"audio","mime_type":"audio/pcm;rate=24000","data":"` + strings.Repeat("QUFB", 16384) + `"}}`,
			want: FrameTelemetry{
				InteractionID: "int_delta_64k",
			},
		},
		{
			name:  "large 64KiB live interactions media delta with interaction_id after delta",
			frame: `{"type":"interaction.delta","delta":{"type":"audio","mime_type":"audio/pcm;rate=24000","data":"` + strings.Repeat("QUFB", 16384) + `"},"interaction_id":"int_after_delta"}`,
			want: FrameTelemetry{
				InteractionID: "int_after_delta",
			},
		},
		{
			name:  "pretty-printed nested interaction object still triggers full unmarshal",
			frame: "{\n  \"type\" : \"interaction.completed\",\n  \"interaction\" : {\n    \"id\" : \"int_pretty\",\n    \"status\" : \"completed\",\n    \"usage\" : {\"total_input_tokens\": 12, \"total_output_tokens\": 34}\n  }\n}",
			want: FrameTelemetry{
				InteractionID: "int_pretty",
				Status:        "completed",
				PromptTokens:  12,
				OutputTokens:  34,
			},
		},
		{
			name:  "nested interaction_id without top-level interaction_id is ignored on fast path",
			frame: `{"type":"interaction.delta","delta":{"interaction_id":"nested_only","data":"AAAA"}}`,
			want:  FrameTelemetry{},
		},
		{
			name:  "malformed json with interaction_id returns empty telemetry",
			frame: `{"type":"interaction.delta","interaction_id":"int_bad","delta":{broken}`,
			want:  FrameTelemetry{},
		},
		{
			name:  "non-string interaction_id returns empty telemetry",
			frame: `{"type":"interaction.delta","interaction_id":12345,"delta":{"data":"AAAA"}}`,
			want:  FrameTelemetry{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := []byte(tc.frame)
			orig := append([]byte(nil), in...)

			got := TapServerFrame(in)
			if got != tc.want {
				t.Fatalf("TapServerFrame mismatch:\n got:  %+v\n want: %+v", got, tc.want)
			}
			if !bytes.Equal(in, orig) {
				t.Fatalf("TapServerFrame mutated caller input slice: got %q, want %q", in, orig)
			}
		})
	}
}

func BenchmarkTapServerFrame_64KiB_InteractionDelta(b *testing.B) {
	frame := []byte(`{"type":"interaction.delta","interaction_id":"int_bench_64k","delta":{"type":"audio","mime_type":"audio/pcm;rate=24000","data":"` + strings.Repeat("QUFB", 16384) + `"}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tel := TapServerFrame(frame)
		if tel.InteractionID != "int_bench_64k" {
			b.Fatalf("unexpected InteractionID: %q", tel.InteractionID)
		}
	}
}

func TestDetectMode(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		wantMode Mode
		wantOK   bool
	}{
		{
			name:     "aistudio v1beta live interactions exact",
			path:     "/v1beta/interactions/live",
			wantMode: ModeLiveInteractions,
			wantOK:   true,
		},
		{
			name:     "aistudio v1 live interactions exact",
			path:     "/v1/interactions/live",
			wantMode: ModeLiveInteractions,
			wantOK:   true,
		},
		{
			name:     "aistudio v1beta live interactions trailing slash",
			path:     "/v1beta/interactions/live/",
			wantMode: ModeLiveInteractions,
			wantOK:   true,
		},
		{
			name:     "aistudio v1 live interactions trailing slash",
			path:     "/v1/interactions/live/",
			wantMode: ModeLiveInteractions,
			wantOK:   true,
		},
		{
			name:     "aistudio v1beta live interactions subpath",
			path:     "/v1beta/interactions/live/session",
			wantMode: ModeLiveInteractions,
			wantOK:   true,
		},
		{
			name:     "aistudio uppercase live interactions",
			path:     "/V1BETA/INTERACTIONS/LIVE",
			wantMode: ModeLiveInteractions,
			wantOK:   true,
		},
		{
			name:     "aistudio mixed case v1 live interactions with trailing slash",
			path:     "/V1/Interactions/Live/",
			wantMode: ModeLiveInteractions,
			wantOK:   true,
		},
		{
			name:     "aistudio bidi legacy",
			path:     "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent",
			wantMode: ModeBidiLegacy,
			wantOK:   true,
		},
		{
			name:     "aistudio bidi legacy constrained",
			path:     "/ws/google.ai.generativelanguage.v1alpha.GenerativeService.BidiGenerateContentConstrained",
			wantMode: ModeBidiLegacy,
			wantOK:   true,
		},
		{
			name:     "vertex bidi legacy",
			path:     "/ws/google.cloud.aiplatform.v1beta1.LlmBidiService/BidiGenerateContent",
			wantMode: ModeBidiLegacy,
			wantOK:   true,
		},
		{
			name:     "vertex bidi legacy constrained",
			path:     "/ws/google.cloud.aiplatform.v1beta1.LlmBidiService/BidiGenerateContentConstrained",
			wantMode: ModeBidiLegacy,
			wantOK:   true,
		},
		{
			name:     "aistudio bidi legacy uppercase with trailing slash",
			path:     "/WS/GOOGLE.AI.GENERATIVELANGUAGE.V1BETA.GENERATIVESERVICE.BIDIGENERATECONTENT/",
			wantMode: ModeBidiLegacy,
			wantOK:   true,
		},
		{
			name:     "vertex bidi legacy trailing slash",
			path:     "/ws/google.cloud.aiplatform.v1beta1.LlmBidiService/BidiGenerateContent/",
			wantMode: ModeBidiLegacy,
			wantOK:   true,
		},
		{
			name:     "reject empty path",
			path:     "",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject root path",
			path:     "/",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject sibling interaction id with live underscore prefix",
			path:     "/v1beta/interactions/live_123",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject sibling interaction id with live hyphen prefix",
			path:     "/v1beta/interactions/live-session",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject interaction colon action on live id",
			path:     "/v1beta/interactions/live:cancel",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject sibling interaction auth_tokens subroute",
			path:     "/v1beta/interactions/live_123/auth_tokens",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject v1 sibling interaction id with live prefix",
			path:     "/v1/interactions/live2",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject v1beta interactions collection",
			path:     "/v1beta/interactions",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject rest files route containing bidigeneratecontent",
			path:     "/v1beta/files/bidigeneratecontent",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject rest interactions route containing bidigeneratecontent",
			path:     "/v1beta/interactions/bidigeneratecontent",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject rest v1 models route containing bidigeneratecontent",
			path:     "/v1/models/bidigeneratecontent",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject rest files route containing constrained suffix",
			path:     "/v1beta/files/BidiGenerateContentConstrained",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject ws path without method delimiter before bidigeneratecontent",
			path:     "/ws/google.ai.generativelanguage.v1beta.GenerativeService.NotBidiGenerateContent",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject ws path with trailing characters after method",
			path:     "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContentExtra",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject ws path with extra subpath after method",
			path:     "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent/extra",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject ws bare method without service name",
			path:     "/ws/BidiGenerateContent",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject ws dot method without service name",
			path:     "/ws/.BidiGenerateContent",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject ws double slash without service name",
			path:     "/ws//BidiGenerateContent",
			wantMode: "",
			wantOK:   false,
		},
		{
			name:     "reject ws different method",
			path:     "/ws/google.cloud.aiplatform.v1beta1.LlmBidiService/GenerateContent",
			wantMode: "",
			wantOK:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotMode, gotOK := DetectMode(tc.path)
			if gotMode != tc.wantMode || gotOK != tc.wantOK {
				t.Fatalf("DetectMode(%q) = (%q, %v), want (%q, %v)", tc.path, gotMode, gotOK, tc.wantMode, tc.wantOK)
			}
		})
	}
}

func TestBuildCompleteFrame(t *testing.T) {
	tests := []struct {
		name          string
		interactionID string
		wantHasID     bool
		wantID        string
	}{
		{
			name:          "valid interaction id",
			interactionID: "v1_live_123",
			wantHasID:     true,
			wantID:        "v1_live_123",
		},
		{
			name:          "interaction id with surrounding whitespace is trimmed",
			interactionID: " \t v1_live_456 \r\n ",
			wantHasID:     true,
			wantID:        "v1_live_456",
		},
		{
			name:          "empty interaction id omits field",
			interactionID: "",
			wantHasID:     false,
		},
		{
			name:          "whitespace-only interaction id omits field",
			interactionID: "  \t\r\n  ",
			wantHasID:     false,
		},
		{
			name:          "interaction id with json special characters",
			interactionID: "int_\"quoted\"\\slash\nline",
			wantHasID:     true,
			wantID:        "int_\"quoted\"\\slash\nline",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := BuildCompleteFrame(tc.interactionID)

			var got map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("BuildCompleteFrame(%q) returned invalid JSON %q: %v", tc.interactionID, raw, err)
			}
			if gotType, _ := got["type"].(string); gotType != "interaction.complete" {
				t.Fatalf("type = %q, want %q (raw=%s)", gotType, "interaction.complete", raw)
			}
			idVal, hasID := got["interaction_id"]
			if hasID != tc.wantHasID {
				t.Fatalf("has interaction_id = %v, want %v (raw=%s)", hasID, tc.wantHasID, raw)
			}
			if tc.wantHasID {
				if idStr, _ := idVal.(string); idStr != tc.wantID {
					t.Fatalf("interaction_id = %q, want %q (raw=%s)", idStr, tc.wantID, raw)
				}
			}
		})
	}
}

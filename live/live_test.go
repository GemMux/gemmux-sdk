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

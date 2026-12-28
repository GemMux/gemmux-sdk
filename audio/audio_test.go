package audio

import (
	"strings"
	"testing"
)

func TestBuildTranscribeLockedVerbatimAndSRTFormatting(t *testing.T) {
	body, err := BuildTranscribeInteractionRequest(TranscribeRequest{
		UpstreamModel:  "gemini-transcribe-1",
		LanguageISO:    "zh",
		ResponseFormat: "srt",
		MIMEType:       "audio/mpeg",
		FileURI:        "https://generativelanguage.googleapis.com/v1beta/files/gmux_audio1",
	})
	if err != nil {
		t.Fatalf("build transcribe req: %v", err)
	}
	s := string(body)
	if !strings.Contains(s, `"mode":"verbatim"`) || !strings.Contains(s, `"diarization_mode":"none"`) || !strings.Contains(s, `"language_code":"zh-CN"`) {
		t.Fatalf("unexpected transcribe payload: %s", s)
	}

	words := []WordTiming{
		{Word: "Hello", Start: 0.1, End: 0.5},
		{Word: "world.", Start: 0.6, End: 1.2},
		{Word: "Next", Start: 2.5, End: 2.9},
		{Word: "line!", Start: 3.0, End: 3.4},
	}
	ct, srt := FormatWhisperResponse("srt", "en", "Hello world. Next line!", words, 3.4, false)
	if !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("unexpected content-type: %s", ct)
	}
	got := string(srt)
	if !strings.Contains(got, "00:00:00,100 --> 00:00:01,200\nHello world.") || !strings.Contains(got, "00:00:02,500 --> 00:00:03,400\nNext line!") {
		t.Fatalf("unexpected SRT output:\n%s", got)
	}

	_, vj := FormatWhisperResponse("verbose_json", "en", "Hello world. Next line!", words, 3.4, false)
	if !strings.Contains(string(vj), `"avg_logprob":0`) || !strings.Contains(string(vj), `"compression_ratio":1`) {
		t.Fatalf("missing Whisper zero-value compat fields in verbose_json: %s", vj)
	}
}

func TestWrapPCM24kMonoWAV(t *testing.T) {
	pcm := make([]byte, 480)
	wav := WrapPCM24kMonoWAV(pcm)
	if len(wav) != 44+480 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatalf("invalid WAV header: len=%d prefix=%q", len(wav), string(wav[:12]))
	}
}

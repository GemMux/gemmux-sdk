package audio

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"reflect"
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

func TestBuildTranscribeInteractionRequest_InlineEquivalence(t *testing.T) {
	allBytes := make([]byte, 256)
	for i := range allBytes {
		allBytes[i] = byte(i)
	}

	cases := []struct {
		name               string
		req                TranscribeRequest
		wantModel          string
		wantMIME           string
		wantWordTimestamps bool
		wantLangCode       string
		wantTranslate      bool
	}{
		{
			name: "defaults_and_all_byte_values",
			req: TranscribeRequest{
				InlineBytes: allBytes,
			},
			wantModel:          "gemini-transcribe-1",
			wantMIME:           "audio/mpeg",
			wantWordTimestamps: false,
		},
		{
			name: "padding_1_byte_translate_srt_iso_lang",
			req: TranscribeRequest{
				UpstreamModel:  "gemini-transcribe-1",
				LanguageISO:    "zh",
				ResponseFormat: "srt",
				TranslateToEN:  true,
				MIMEType:       "audio/wav",
				InlineBytes:    []byte{0xFF},
			},
			wantModel:          "gemini-transcribe-1",
			wantMIME:           "audio/wav",
			wantWordTimestamps: true,
			wantLangCode:       "zh-CN",
			wantTranslate:      true,
		},
		{
			name: "padding_2_bytes_vtt_bcp47_passthrough",
			req: TranscribeRequest{
				LanguageISO:    "en-GB",
				ResponseFormat: "vtt",
				MIMEType:       "audio/ogg",
				InlineBytes:    []byte{0x01, 0x02},
			},
			wantModel:          "gemini-transcribe-1",
			wantMIME:           "audio/ogg",
			wantWordTimestamps: true,
			wantLangCode:       "en-GB",
		},
		{
			name: "padding_3_bytes_verbose_json",
			req: TranscribeRequest{
				ResponseFormat: "verbose_json",
				InlineBytes:    []byte{0x01, 0x02, 0x03},
			},
			wantModel:          "gemini-transcribe-1",
			wantMIME:           "audio/mpeg",
			wantWordTimestamps: true,
		},
		{
			name: "special_characters_in_metadata",
			req: TranscribeRequest{
				UpstreamModel:  "custom/\"model\"\\<v1>&\n\t日本語",
				MIMEType:       "audio/ogg; codecs=\"opus\"\\<tag>&",
				LanguageISO:    "xx-\"quoted\"\\<tag>&\n",
				ResponseFormat: "json",
				TranslateToEN:  true,
				InlineBytes:    []byte("inline audio payload"),
			},
			wantModel:          "custom/\"model\"\\<v1>&\n\t日本語",
			wantMIME:           "audio/ogg; codecs=\"opus\"\\<tag>&",
			wantWordTimestamps: false,
			wantLangCode:       "xx-\"quoted\"\\<tag>&",
			wantTranslate:      true,
		},
		{
			name: "long_escaped_metadata_no_overflow",
			req: TranscribeRequest{
				UpstreamModel: strings.Repeat(`"`, 1024),
				MIMEType:      strings.Repeat(`\`, 1024),
				LanguageISO:   "en-" + strings.Repeat(`"`, 1024),
				InlineBytes:   []byte{0xAA, 0xBB, 0xCC, 0xDD},
			},
			wantModel:          strings.Repeat(`"`, 1024),
			wantMIME:           strings.Repeat(`\`, 1024),
			wantWordTimestamps: false,
			wantLangCode:       "en-" + strings.Repeat(`"`, 1024),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := BuildTranscribeInteractionRequest(tc.req)
			if err != nil {
				t.Fatalf("BuildTranscribeInteractionRequest() error = %v", err)
			}
			if !json.Valid(raw) {
				t.Fatalf("output is not valid JSON: %s", string(raw))
			}

			var got map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("json.Unmarshal() error = %v", err)
			}

			wantInput := []any{
				map[string]any{
					"type":      "audio",
					"data":      base64.StdEncoding.EncodeToString(tc.req.InlineBytes),
					"mime_type": tc.wantMIME,
				},
			}
			if tc.wantTranslate {
				wantInput = append(wantInput, map[string]any{
					"type": "text",
					"text": "Translate the spoken audio verbatim into English.",
				})
			}

			wantTranscriptionCfg := map[string]any{
				"mode":             "verbatim",
				"diarization_mode": "none",
				"word_timestamps":  tc.wantWordTimestamps,
			}
			if tc.wantLangCode != "" {
				wantTranscriptionCfg["language_code"] = tc.wantLangCode
			}

			want := map[string]any{
				"model": tc.wantModel,
				"store": false,
				"input": wantInput,
				"generation_config": map[string]any{
					"transcription_config": wantTranscriptionCfg,
				},
			}

			if !reflect.DeepEqual(got, want) {
				t.Fatalf("JSON mismatch:\ngot:  %#v\nwant: %#v", got, want)
			}

			// Verify base64 round-trip decoding.
			gotInput := got["input"].([]any)
			gotAudio := gotInput[0].(map[string]any)
			decoded, err := base64.StdEncoding.DecodeString(gotAudio["data"].(string))
			if err != nil {
				t.Fatalf("base64 decode error: %v", err)
			}
			if !bytes.Equal(decoded, tc.req.InlineBytes) {
				t.Fatalf("decoded bytes mismatch: got %d bytes, want %d bytes", len(decoded), len(tc.req.InlineBytes))
			}
		})
	}
}

func TestBuildTranscribeInteractionRequest_FileURIPrecedenceAndEmptyError(t *testing.T) {
	t.Run("file_uri_takes_precedence_over_inline_bytes", func(t *testing.T) {
		uri := "https://generativelanguage.googleapis.com/v1beta/files/gmux_audio_precedence"
		raw, err := BuildTranscribeInteractionRequest(TranscribeRequest{
			FileURI:     uri,
			InlineBytes: []byte("should be ignored"),
			MIMEType:    "audio/flac",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("json.Unmarshal error: %v", err)
		}
		input := got["input"].([]any)
		audioItem := input[0].(map[string]any)
		if audioItem["uri"] != uri {
			t.Fatalf("expected uri=%q, got %v", uri, audioItem["uri"])
		}
		if _, hasData := audioItem["data"]; hasData {
			t.Fatalf("expected inline data to be omitted when FileURI is set")
		}
		if got["store"] != false {
			t.Fatalf("expected store=false, got %v", got["store"])
		}
		genCfg := got["generation_config"].(map[string]any)
		txCfg := genCfg["transcription_config"].(map[string]any)
		if txCfg["mode"] != "verbatim" || txCfg["diarization_mode"] != "none" {
			t.Fatalf("verbatim lock violated: %#v", txCfg)
		}
	})

	t.Run("empty_file_uri_and_inline_bytes_returns_error", func(t *testing.T) {
		_, err := BuildTranscribeInteractionRequest(TranscribeRequest{
			UpstreamModel: "gemini-transcribe-1",
		})
		if err == nil {
			t.Fatal("expected error when both FileURI and InlineBytes are empty, got nil")
		}
	})
}

func BenchmarkBuildTranscribeInteractionRequest_14MiB(b *testing.B) {
	payload := make([]byte, InlineAudioLimitBytes)
	for i := range payload {
		payload[i] = byte(i)
	}
	req := TranscribeRequest{
		UpstreamModel:  "gemini-transcribe-1",
		LanguageISO:    "en",
		ResponseFormat: "verbose_json",
		TranslateToEN:  false,
		MIMEType:       "audio/mpeg",
		InlineBytes:    payload,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := BuildTranscribeInteractionRequest(req)
		if err != nil {
			b.Fatalf("BuildTranscribeInteractionRequest() error = %v", err)
		}
		if len(out) == 0 {
			b.Fatal("empty output")
		}
	}
}

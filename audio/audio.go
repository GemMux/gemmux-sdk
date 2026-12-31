// Package audio implements GemMux's zero-dependency OpenAI Audio protocol codecs:
//   - /v1/audio/transcriptions & /v1/audio/translations -> gemini-transcribe-1
//     strictly locked to mode="verbatim" (no voice editing, no 15-min diarization cap;
//     unlocks full 8-hour audio at ~$0.19/hr)
//   - word_info timestamp aggregation into standard Whisper text, json, srt, vtt, verbose_json
//   - /v1/audio/speech -> gemini-3.8-flash-tts + 24kHz PCM-to-WAV RIFF encapsulation
package audio

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// InlineAudioLimitBytes is the 14 MiB threshold (~18.7 MiB base64) above which
// audio files MUST be uploaded through the Files engine instead of inline base64.
const InlineAudioLimitBytes = 14 << 20

// TranscribeRequest holds normalized OpenAI Whisper parameters.
// Non-standard parameters (prompt, temperature, diarization switches) are intentionally
// ignored to enforce pure verbatim downgrade compatibility.
type TranscribeRequest struct {
	RequestedModel string
	UpstreamModel  string // defaults to gemini-transcribe-1
	LanguageISO    string // ISO-639-1 (e.g. "zh", "en")
	ResponseFormat string // json | text | srt | vtt | verbose_json
	TranslateToEN  bool   // true for /v1/audio/translations
	MIMEType       string
	FileURI        string // Set when audio > 14 MiB (via Files engine)
	InlineBytes    []byte // Set when audio <= 14 MiB
}

// WordTiming represents one word timestamp entry from gemini-transcribe-1 output.
type WordTiming struct {
	Word  string  `json:"word"`
	Start float64 `json:"start"` // seconds
	End   float64 `json:"end"`   // seconds
}

// Segment represents a Whisper-compatible subtitle / verbose_json segment.
type Segment struct {
	ID               int     `json:"id"`
	Seek             int     `json:"seek"`
	Start            float64 `json:"start"`
	End              float64 `json:"end"`
	Text             string  `json:"text"`
	Tokens           []int   `json:"tokens"`
	Temperature      float64 `json:"temperature"`
	AvgLogprob       float64 `json:"avg_logprob"`
	CompressionRatio float64 `json:"compression_ratio"`
	NoSpeechProb     float64 `json:"no_speech_prob"`
}

// ISO639ToBCP47 maps standard Whisper ISO-639-1 two-letter codes to Google BCP-47 tags.
var ISO639ToBCP47 = map[string]string{
	"zh": "zh-CN",
	"en": "en-US",
	"ja": "ja-JP",
	"ko": "ko-KR",
	"fr": "fr-FR",
	"de": "de-DE",
	"es": "es-ES",
	"pt": "pt-BR",
	"ru": "ru-RU",
	"ar": "ar-SA",
	"hi": "hi-IN",
	"it": "it-IT",
	"nl": "nl-NL",
	"pl": "pl-PL",
	"tr": "tr-TR",
	"vi": "vi-VN",
	"th": "th-TH",
	"id": "id-ID",
	"uk": "uk-UA",
	"sv": "sv-SE",
	"da": "da-DK",
	"fi": "fi-FI",
	"no": "nb-NO",
	"cs": "cs-CZ",
	"el": "el-GR",
	"he": "he-IL",
	"ms": "ms-MY",
	"ro": "ro-RO",
	"hu": "hu-HU",
	"yue": "yue-Hant-HK",
}

// MapLanguageToBCP47 converts an ISO-639-1 code to BCP-47 (passes through existing BCP-47 tags).
func MapLanguageToBCP47(code string) string {
	c := strings.TrimSpace(code)
	if c == "" {
		return ""
	}
	if strings.Contains(c, "-") {
		return c
	}
	if mapped, ok := ISO639ToBCP47[strings.ToLower(c)]; ok {
		return mapped
	}
	return c
}

// BuildTranscribeInteractionRequest constructs a Google Interactions API JSON body
// for gemini-transcribe-1 strictly locked to verbatim mode (diarization disabled,
// store=false) so legacy Whisper clients achieve up to 8-hour lossless transcription.
func BuildTranscribeInteractionRequest(req TranscribeRequest) ([]byte, error) {
	model := strings.TrimSpace(req.UpstreamModel)
	if model == "" {
		model = "gemini-transcribe-1"
	}
	mime := strings.TrimSpace(req.MIMEType)
	if mime == "" {
		mime = "audio/mpeg"
	}

	wordTimestamps := req.ResponseFormat == "srt" || req.ResponseFormat == "vtt" || req.ResponseFormat == "verbose_json"
	bcp := MapLanguageToBCP47(req.LanguageISO)

	if req.FileURI != "" {
		audioItem := map[string]any{
			"type":      "audio",
			"uri":       req.FileURI,
			"mime_type": mime,
		}
		input := []any{audioItem}
		if req.TranslateToEN {
			input = append(input, map[string]any{
				"type": "text",
				"text": "Translate the spoken audio verbatim into English.",
			})
		}

		// Strictly lock mode="verbatim" and disable speaker diarization.
		transcriptionCfg := map[string]any{
			"mode":             "verbatim",
			"diarization_mode": "none",
			"word_timestamps":  wordTimestamps,
		}
		if bcp != "" {
			transcriptionCfg["language_code"] = bcp
		}

		payload := map[string]any{
			"model": model,
			"store": false,
			"input": input,
			"generation_config": map[string]any{
				"transcription_config": transcriptionCfg,
			},
		}
		return json.Marshal(payload)
	}

	if len(req.InlineBytes) == 0 {
		return nil, fmt.Errorf("audio: either FileURI or InlineBytes is required")
	}

	modelJSON, err := json.Marshal(model)
	if err != nil {
		return nil, err
	}
	mimeJSON, err := json.Marshal(mime)
	if err != nil {
		return nil, err
	}
	var bcpJSON []byte
	if bcp != "" {
		bcpJSON, err = json.Marshal(bcp)
		if err != nil {
			return nil, err
		}
	}

	// Pre-size a single buffer for the inline base64 payload so we avoid an
	// intermediate base64 string, geometric encoder growth, and escape scanning
	// over escape-safe standard base64 bytes (A-Za-z0-9+/=).
	encodedLen := base64.StdEncoding.EncodedLen(len(req.InlineBytes))
	buf := make([]byte, 0, encodedLen+512+len(modelJSON)+len(mimeJSON)+len(bcpJSON))
	buf = append(buf, `{"model":`...)
	buf = append(buf, modelJSON...)
	buf = append(buf, `,"store":false,"input":[{"type":"audio","data":"`...)
	start := len(buf)
	buf = buf[:start+encodedLen]
	base64.StdEncoding.Encode(buf[start:], req.InlineBytes)
	buf = append(buf, `","mime_type":`...)
	buf = append(buf, mimeJSON...)
	buf = append(buf, '}')
	if req.TranslateToEN {
		buf = append(buf, `,{"type":"text","text":"Translate the spoken audio verbatim into English."}`...)
	}
	// Strictly lock mode="verbatim" and disable speaker diarization.
	buf = append(buf, `],"generation_config":{"transcription_config":{"mode":"verbatim","diarization_mode":"none","word_timestamps":`...)
	if wordTimestamps {
		buf = append(buf, "true"...)
	} else {
		buf = append(buf, "false"...)
	}
	if len(bcpJSON) > 0 {
		buf = append(buf, `,"language_code":`...)
		buf = append(buf, bcpJSON...)
	}
	buf = append(buf, "}}}"...)
	return buf, nil
}

// ExtractTranscriptFromInteraction parses text and word_info timestamps from
// Google's Interactions API response for gemini-transcribe-1.
func ExtractTranscriptFromInteraction(raw []byte) (text string, words []WordTiming, duration float64, err error) {
	var resp struct {
		Outputs []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			WordInfo []struct {
				Word      string  `json:"word"`
				StartTime float64 `json:"start_time"`
				EndTime   float64 `json:"end_time"`
				StartSec  float64 `json:"start"`
				EndSec    float64 `json:"end"`
			} `json:"word_info"`
		} `json:"outputs"`
		Steps []struct {
			Type    string `json:"type"`
			Content []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				WordInfo []struct {
					Word      string  `json:"word"`
					StartTime float64 `json:"start_time"`
					EndTime   float64 `json:"end_time"`
					StartSec  float64 `json:"start"`
					EndSec    float64 `json:"end"`
				} `json:"word_info"`
			} `json:"content"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", nil, 0, fmt.Errorf("parse transcribe response: %w", err)
	}

	var sb strings.Builder
	appendWord := func(w string, st, et, ss, es float64) {
		start := st
		if start == 0 && ss > 0 {
			start = ss
		}
		end := et
		if end == 0 && es > 0 {
			end = es
		}
		if end > duration {
			duration = end
		}
		words = append(words, WordTiming{Word: w, Start: start, End: end})
	}

	for _, o := range resp.Outputs {
		if o.Text != "" {
			sb.WriteString(o.Text)
		}
		for _, wi := range o.WordInfo {
			appendWord(wi.Word, wi.StartTime, wi.EndTime, wi.StartSec, wi.EndSec)
		}
	}
	for _, st := range resp.Steps {
		if st.Type != "model_output" {
			continue
		}
		for _, c := range st.Content {
			if c.Text != "" {
				sb.WriteString(c.Text)
			}
			for _, wi := range c.WordInfo {
				appendWord(wi.Word, wi.StartTime, wi.EndTime, wi.StartSec, wi.EndSec)
			}
		}
	}

	fullText := strings.TrimSpace(sb.String())
	if fullText == "" && len(words) > 0 {
		parts := make([]string, len(words))
		for i, w := range words {
			parts[i] = w.Word
		}
		fullText = strings.Join(parts, " ")
	}
	return fullText, words, duration, nil
}

// AggregateSegments groups word_info timestamps into clean subtitle cues
// splitting on sentence punctuation, pauses > 0.8s, duration > 6s, or ~48 runes.
func AggregateSegments(fullText string, words []WordTiming) []Segment {
	if len(words) == 0 {
		if strings.TrimSpace(fullText) == "" {
			return nil
		}
		return []Segment{{
			ID:               0,
			Start:            0,
			End:              0,
			Text:             strings.TrimSpace(fullText),
			Tokens:           []int{},
			CompressionRatio: 1.0,
		}}
	}

	var segs []Segment
	var curWords []string
	segStart := words[0].Start
	segEnd := words[0].End
	charCount := 0

	flush := func() {
		if len(curWords) == 0 {
			return
		}
		segs = append(segs, Segment{
			ID:               len(segs),
			Seek:             int(math.Round(segStart * 100)),
			Start:            segStart,
			End:              segEnd,
			Text:             strings.TrimSpace(joinWords(curWords)),
			Tokens:           []int{},
			Temperature:      0,
			AvgLogprob:       0,
			CompressionRatio: 1.0,
			NoSpeechProb:     0,
		})
		curWords = curWords[:0]
		charCount = 0
	}

	for i, w := range words {
		if len(curWords) == 0 {
			segStart = w.Start
		} else {
			gap := w.Start - segEnd
			if gap > 0.8 || (w.End-segStart) > 6.0 || charCount >= 48 {
				flush()
				segStart = w.Start
			}
		}
		curWords = append(curWords, w.Word)
		segEnd = w.End
		charCount += len([]rune(w.Word)) + 1

		if endsSentence(w.Word) && i < len(words)-1 {
			flush()
		}
	}
	flush()
	return segs
}

func joinWords(words []string) string {
	var sb strings.Builder
	for i, w := range words {
		if i > 0 && needsSpaceBetween(words[i-1], w) {
			sb.WriteByte(' ')
		}
		sb.WriteString(w)
	}
	return sb.String()
}

func needsSpaceBetween(prev, next string) bool {
	if prev == "" || next == "" {
		return false
	}
	// Do not insert ASCII spaces between CJK characters.
	r1 := []rune(prev)
	r2 := []rune(next)
	if isCJK(r1[len(r1)-1]) && isCJK(r2[0]) {
		return false
	}
	return true
}

func isCJK(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3040 && r <= 0x30FF) || (r >= 0xAC00 && r <= 0xD7AF)
}

func endsSentence(w string) bool {
	w = strings.TrimSpace(w)
	if w == "" {
		return false
	}
	r := []rune(w)
	switch r[len(r)-1] {
	case '.', '?', '!', '。', '？', '！':
		return true
	}
	return false
}

// FormatWhisperResponse encodes transcript + words into the exact format requested
// by OpenAI Whisper clients (json, text, srt, vtt, verbose_json).
func FormatWhisperResponse(format, language, fullText string, words []WordTiming, duration float64, isTranslation bool) (contentType string, body []byte) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "text":
		return "text/plain; charset=utf-8", []byte(fullText + "\n")

	case "srt":
		segs := AggregateSegments(fullText, words)
		var sb strings.Builder
		for i, s := range segs {
			fmt.Fprintf(&sb, "%d\n%s --> %s\n%s\n\n", i+1, formatSRTTime(s.Start), formatSRTTime(s.End), s.Text)
		}
		return "text/plain; charset=utf-8", []byte(sb.String())

	case "vtt":
		segs := AggregateSegments(fullText, words)
		var sb strings.Builder
		sb.WriteString("WEBVTT\n\n")
		for _, s := range segs {
			fmt.Fprintf(&sb, "%s --> %s\n%s\n\n", formatVTTTime(s.Start), formatVTTTime(s.End), s.Text)
		}
		return "text/vtt; charset=utf-8", []byte(sb.String())

	case "verbose_json":
		task := "transcribe"
		if isTranslation {
			task = "translate"
		}
		segs := AggregateSegments(fullText, words)
		if segs == nil {
			segs = []Segment{}
		}
		if words == nil {
			words = []WordTiming{}
		}
		b, _ := json.Marshal(map[string]any{
			"task":     task,
			"language": language,
			"duration": duration,
			"text":     fullText,
			"words":    words,
			"segments": segs,
		})
		return "application/json", b

	default: // "json"
		b, _ := json.Marshal(map[string]any{"text": fullText})
		return "application/json", b
	}
}

func formatSRTTime(sec float64) string {
	return formatSubtitleTime(sec, ',')
}

func formatVTTTime(sec float64) string {
	return formatSubtitleTime(sec, '.')
}

func formatSubtitleTime(sec float64, sep byte) string {
	if sec < 0 {
		sec = 0
	}
	totalMS := int64(math.Round(sec * 1000))
	h := totalMS / 3600000
	m := (totalMS % 3600000) / 60000
	s := (totalMS % 60000) / 1000
	ms := totalMS % 1000
	return fmt.Sprintf("%02d:%02d:%02d%c%03d", h, m, s, sep, ms)
}

// --- OpenAI /v1/audio/speech -> gemini-3.8-flash-tts ---

// OpenAISpeechRequest mirrors POST /v1/audio/speech.
type OpenAISpeechRequest struct {
	Model          string  `json:"model"`
	Input          string  `json:"input"`
	Voice          string  `json:"voice"`
	ResponseFormat string  `json:"response_format"` // wav | pcm | mp3 (defaults to wav)
	Speed          float64 `json:"speed"`
}

// MapOpenAIVoiceToGemini maps standard OpenAI voice names to Gemini 3.8 TTS studio voices.
func MapOpenAIVoiceToGemini(voice string) string {
	switch strings.ToLower(strings.TrimSpace(voice)) {
	case "", "alloy":
		return "Kore"
	case "echo":
		return "Charon"
	case "fable":
		return "Aoede"
	case "onyx":
		return "Algenib"
	case "nova":
		return "Puck"
	case "shimmer":
		return "Sulafat"
	default:
		// Preserve native Gemini voice names (e.g. Kore, Puck, voice_<id>).
		return strings.TrimSpace(voice)
	}
}

// BuildTTSInteractionRequest constructs a Google Interactions payload for gemini-3.8-flash-tts.
func BuildTTSInteractionRequest(upstreamModel string, req OpenAISpeechRequest) ([]byte, error) {
	if strings.TrimSpace(req.Input) == "" {
		return nil, fmt.Errorf("audio: speech input text is required")
	}
	if strings.TrimSpace(upstreamModel) == "" {
		upstreamModel = "gemini-3.8-flash-tts"
	}
	payload := map[string]any{
		"model":               upstreamModel,
		"store":               false,
		"input":               req.Input,
		"response_modalities": []string{"AUDIO"},
		"generation_config": map[string]any{
			"speech_config": map[string]any{
				"voice": MapOpenAIVoiceToGemini(req.Voice),
			},
		},
	}
	return json.Marshal(payload)
}

// ExtractAudioPCMFromInteraction extracts decoded audio bytes and MIME from a TTS response.
func ExtractAudioPCMFromInteraction(raw []byte) ([]byte, string, error) {
	var resp struct {
		Outputs []struct {
			Type     string `json:"type"`
			Data     string `json:"data"`
			MIMEType string `json:"mime_type"`
		} `json:"outputs"`
		Steps []struct {
			Content []struct {
				Type     string `json:"type"`
				Data     string `json:"data"`
				MIMEType string `json:"mime_type"`
			} `json:"content"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, "", err
	}
	for _, o := range resp.Outputs {
		if o.Type == "audio" && o.Data != "" {
			b, err := base64.StdEncoding.DecodeString(o.Data)
			return b, o.MIMEType, err
		}
	}
	for _, s := range resp.Steps {
		for _, c := range s.Content {
			if c.Type == "audio" && c.Data != "" {
				b, err := base64.StdEncoding.DecodeString(c.Data)
				return b, c.MIMEType, err
			}
		}
	}
	return nil, "", fmt.Errorf("audio: no audio payload found in TTS response")
}

// WrapPCM24kMonoWAV wraps raw 24 kHz 16-bit signed little-endian mono PCM in a standard WAV RIFF header.
func WrapPCM24kMonoWAV(pcm []byte) []byte {
	const (
		sampleRate    = 24000
		numChannels   = 1
		bitsPerSample = 16
	)
	byteRate := sampleRate * numChannels * bitsPerSample / 8
	blockAlign := numChannels * bitsPerSample / 8
	dataSize := uint32(len(pcm))
	riffSize := 36 + dataSize

	var buf bytes.Buffer
	buf.Grow(44 + len(pcm))
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, riffSize)
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16)) // PCM subchunk size
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))  // AudioFormat = PCM
	_ = binary.Write(&buf, binary.LittleEndian, uint16(numChannels))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(byteRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(blockAlign))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(bitsPerSample))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, dataSize)
	buf.Write(pcm)
	return buf.Bytes()
}

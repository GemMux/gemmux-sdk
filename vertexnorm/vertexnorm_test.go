package vertexnorm

import (
	"strings"
	"testing"
)

func TestBuildVertexURL(t *testing.T) {
	got, err := BuildVertexURL("my-proj", "global", "/v1beta/models/gemini-4-neon:streamGenerateContent", "alt=sse&key=secret-key")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	want := "https://aiplatform.googleapis.com/v1beta1/projects/my-proj/locations/global/publishers/google/models/gemini-4-neon:streamGenerateContent?alt=sse"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	gotReg, err := BuildVertexURL("my-proj", "us", "/v1beta/interactions", "")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	wantReg := "https://us-aiplatform.googleapis.com/v1beta1/projects/my-proj/locations/us/interactions"
	if gotReg != wantReg {
		t.Fatalf("got %q, want %q", gotReg, wantReg)
	}

	gotDecUS, err := BuildVertexURL("my-proj", "global", "/v1beta/decisions", "")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	wantDecUS := "https://aiplatform.us.rep.googleapis.com/v1beta1/projects/my-proj/locations/us/decisions"
	if gotDecUS != wantDecUS {
		t.Fatalf("got %q, want %q", gotDecUS, wantDecUS)
	}

	gotDecEU, err := BuildVertexURL("my-proj", "eu", "/v1beta/decisions", "")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	wantDecEU := "https://aiplatform.eu.rep.googleapis.com/v1beta1/projects/my-proj/locations/eu/decisions"
	if gotDecEU != wantDecEU {
		t.Fatalf("got %q, want %q", gotDecEU, wantDecEU)
	}
}

func TestRegionForModel(t *testing.T) {
	if got := RegionForModel("gemini-transcribe-1", "global"); got != "us" {
		t.Fatalf("expected us for gemini-transcribe-1, got %q", got)
	}
	if got := RegionForModel("gemini-decision-2", "global"); got != "us" {
		t.Fatalf("expected us for gemini-decision-2, got %q", got)
	}
	if got := RegionForModel("gemini-decision-2", "eu"); got != "eu" {
		t.Fatalf("expected eu preserved for gemini-decision-2, got %q", got)
	}
	if got := RegionForModel("gemini-transcribe-1", "eu"); got != "eu" {
		t.Fatalf("expected eu preserved, got %q", got)
	}
	if got := RegionForModel("gemini-4-neon", "global"); got != "global" {
		t.Fatalf("expected global for gemini-4-neon, got %q", got)
	}
	if !IsDecisionV1Model("gemini-decision-1") || IsDecisionV1Model("gemini-decision-2") {
		t.Fatalf("IsDecisionV1Model mismatch")
	}
}

func TestReplaceTopLevelStringFieldPreservesByteOrder(t *testing.T) {
	// Deliberate irregular spacing, key order, and unicode escapes inside contents
	// that MUST remain bit-for-bit identical for Gemini 4 95% implicit prefix caching.
	raw := []byte("{\n  \"system_instruction\": { \"z\": 1, \"a\": \"\\u4f60\\u597d\" },\n  \"model\": \"my-alias\",\n  \"input\": [{\"text\": \"keep   exact   spaces\"}]\n}")

	out, changed, err := ReplaceTopLevelStringField(raw, "model", "gemini-4-neon")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !changed {
		t.Fatalf("expected changed=true")
	}
	want := "{\n  \"system_instruction\": { \"z\": 1, \"a\": \"\\u4f60\\u597d\" },\n  \"model\": \"gemini-4-neon\",\n  \"input\": [{\"text\": \"keep   exact   spaces\"}]\n}"
	if string(out) != want {
		t.Fatalf("byte-order preservation failed:\ngot:  %s\nwant: %s", out, want)
	}

	// No-op when value already matches.
	same, changed2, err := ReplaceTopLevelStringField(out, "model", "gemini-4-neon")
	if err != nil || changed2 || string(same) != want {
		t.Fatalf("expected no-op on identical value")
	}
}

func TestEnsureVertexContentRoles(t *testing.T) {
	withRole := []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	out, changed, err := EnsureVertexContentRoles(withRole)
	if err != nil || changed || string(out) != string(withRole) {
		t.Fatalf("expected untouched when role exists")
	}

	noRole := []byte(`{"contents":[{"parts":[{"text":"hi"}]}]}`)
	out2, changed2, err := EnsureVertexContentRoles(noRole)
	if err != nil || !changed2 || !strings.Contains(string(out2), `"role":"user"`) {
		t.Fatalf("expected role injected, got %s (changed=%v, err=%v)", out2, changed2, err)
	}
}

func TestRewriteVirtualFileURIs(t *testing.T) {
	raw := []byte(`{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"https://generativelanguage.googleapis.com/v1beta/files/gmux_abc123"}}]}]}`)
	out, changed, err := RewriteVirtualFileURIs(raw, func(id string) (FileResolution, error) {
		if id != "gmux_abc123" {
			t.Fatalf("unexpected id %q", id)
		}
		return FileResolution{URI: "gs://my-bucket/gemmux-tmp/gmux_abc123", MIMEType: "audio/mpeg"}, nil
	})
	if err != nil || !changed {
		t.Fatalf("rewrite failed: changed=%v err=%v", changed, err)
	}
	s := string(out)
	if !strings.Contains(s, `"fileUri":"gs://my-bucket/gemmux-tmp/gmux_abc123"`) {
		t.Fatalf("missing gs:// URI in %s", s)
	}
	if !strings.Contains(s, `"mimeType":"audio/mpeg"`) {
		t.Fatalf("missing backfilled mimeType in %s", s)
	}
}

func TestNormalizeErrorEnvelope(t *testing.T) {
	googleErr := []byte(`{"error":{"code":429,"message":"Quota exceeded","status":"RESOURCE_EXHAUSTED"}}`)
	_, claude := NormalizeErrorEnvelope(ProtocolAnthropic, 429, googleErr)
	if !strings.Contains(string(claude), `"rate_limit_error"`) {
		t.Fatalf("unexpected anthropic error: %s", claude)
	}
	_, oai := NormalizeErrorEnvelope(ProtocolOpenAI, 429, googleErr)
	if !strings.Contains(string(oai), `"rate_limit_error"`) {
		t.Fatalf("unexpected openai error: %s", oai)
	}
}

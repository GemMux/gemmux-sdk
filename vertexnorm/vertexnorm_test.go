package vertexnorm

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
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

	validCases := []struct {
		name      string
		projectID string
		location  string
		path      string
		rawQuery  string
		want      string
	}{
		{
			name:      "empty location defaults to global",
			projectID: "my-proj",
			location:  "  ",
			path:      "/v1beta/models",
			rawQuery:  "",
			want:      "https://aiplatform.googleapis.com/v1beta1/projects/my-proj/locations/global/publishers/google/models",
		},
		{
			name:      "exact v1 models routes under publishers/google/models",
			projectID: "my-proj",
			location:  "us-central1",
			path:      "/v1/models",
			rawQuery:  "pageSize=10",
			want:      "https://us-central1-aiplatform.googleapis.com/v1beta1/projects/my-proj/locations/us-central1/publishers/google/models?pageSize=10",
		},
		{
			name:      "uppercase regional location normalized in host and path",
			projectID: "my-proj",
			location:  "  US-CENTRAL1 ",
			path:      "/v1beta/models/gemini-2.5-pro:generateContent",
			rawQuery:  "",
			want:      "https://us-central1-aiplatform.googleapis.com/v1beta1/projects/my-proj/locations/us-central1/publishers/google/models/gemini-2.5-pro:generateContent",
		},
		{
			name:      "uppercase GLOBAL decisions routes to us rep host",
			projectID: "my-proj",
			location:  "GLOBAL",
			path:      "/v1beta/decisions",
			rawQuery:  "",
			want:      "https://aiplatform.us.rep.googleapis.com/v1beta1/projects/my-proj/locations/us/decisions",
		},
		{
			name:      "uppercase US decisions routes to us rep host",
			projectID: "my-proj",
			location:  "US",
			path:      "/v1beta/decisions",
			rawQuery:  "",
			want:      "https://aiplatform.us.rep.googleapis.com/v1beta1/projects/my-proj/locations/us/decisions",
		},
		{
			name:      "uppercase EU decisions routes to eu rep host",
			projectID: "my-proj",
			location:  "EU",
			path:      "/v1beta/decisions",
			rawQuery:  "",
			want:      "https://aiplatform.eu.rep.googleapis.com/v1beta1/projects/my-proj/locations/eu/decisions",
		},
		{
			name:      "regional decisions uses lowercase regional host",
			projectID: "my-proj",
			location:  "US-EAST4",
			path:      "/v1beta/decisions",
			rawQuery:  "",
			want:      "https://us-east4-aiplatform.googleapis.com/v1beta1/projects/my-proj/locations/us-east4/decisions",
		},
		{
			name:      "legacy domain-scoped projectID supported",
			projectID: "example.com:my-proj",
			location:  "global",
			path:      "/v1beta/models",
			rawQuery:  "",
			want:      "https://aiplatform.googleapis.com/v1beta1/projects/example.com:my-proj/locations/global/publishers/google/models",
		},
		{
			name:      "openai exact path routes to endpoints/openapi",
			projectID: "my-proj",
			location:  "us-central1",
			path:      "/v1beta/openai",
			rawQuery:  "",
			want:      "https://us-central1-aiplatform.googleapis.com/v1beta1/projects/my-proj/locations/us-central1/endpoints/openapi",
		},
		{
			name:      "openai chat completions routes to endpoints/openapi",
			projectID: "my-proj",
			location:  "us-central1",
			path:      "/v1beta/openai/chat/completions",
			rawQuery:  "key=drop-me",
			want:      "https://us-central1-aiplatform.googleapis.com/v1beta1/projects/my-proj/locations/us-central1/endpoints/openapi/chat/completions",
		},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildVertexURL(tc.projectID, tc.location, tc.path, tc.rawQuery)
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}

	invalidCases := []struct {
		name      string
		projectID string
		location  string
		path      string
		rawQuery  string
	}{
		{name: "empty projectID", projectID: "   ", location: "global", path: "/v1beta/models"},
		{name: "dot projectID", projectID: ".", location: "global", path: "/v1beta/models"},
		{name: "dotdot projectID", projectID: "..", location: "global", path: "/v1beta/models"},
		{name: "slash in projectID", projectID: "my-proj/../other", location: "global", path: "/v1beta/models"},
		{name: "backslash in projectID", projectID: `my-proj\other`, location: "global", path: "/v1beta/models"},
		{name: "question mark in projectID", projectID: "my-proj?a=1", location: "global", path: "/v1beta/models"},
		{name: "hash in projectID", projectID: "my-proj#frag", location: "global", path: "/v1beta/models"},
		{name: "percent in projectID", projectID: "my-proj%2f..", location: "global", path: "/v1beta/models"},
		{name: "at sign in projectID", projectID: "my-proj@evil.com", location: "global", path: "/v1beta/models"},
		{name: "space in projectID", projectID: "my proj", location: "global", path: "/v1beta/models"},
		{name: "control char in projectID", projectID: "my-proj\nid", location: "global", path: "/v1beta/models"},
		{name: "host injection hash in location", projectID: "my-proj", location: "evil.com#", path: "/v1beta/models"},
		{name: "host injection slash in location", projectID: "my-proj", location: "evil.com/path", path: "/v1beta/models"},
		{name: "host injection query in location", projectID: "my-proj", location: "evil.com?x=1", path: "/v1beta/models"},
		{name: "host injection userinfo in location", projectID: "my-proj", location: "user@evil.com", path: "/v1beta/models"},
		{name: "dot in location", projectID: "my-proj", location: "us.central1", path: "/v1beta/models"},
		{name: "leading hyphen in location", projectID: "my-proj", location: "-us-central1", path: "/v1beta/models"},
		{name: "trailing hyphen in location", projectID: "my-proj", location: "us-central1-", path: "/v1beta/models"},
		{name: "underscore in location", projectID: "my-proj", location: "us_central1", path: "/v1beta/models"},
		{name: "space in location", projectID: "my-proj", location: "us central1", path: "/v1beta/models"},
		{name: "embedded query in path", projectID: "my-proj", location: "global", path: "/v1beta/models?key=leaked"},
		{name: "embedded fragment in path", projectID: "my-proj", location: "global", path: "/v1beta/models#frag"},
		{name: "backslash in path", projectID: "my-proj", location: "global", path: `/v1beta/models\evil`},
		{name: "control char in path", projectID: "my-proj", location: "global", path: "/v1beta/models\r\nX-Injected: 1"},
		{name: "dotdot segment in path", projectID: "my-proj", location: "global", path: "/v1beta/models/../../other"},
		{name: "encoded dotdot segment in path", projectID: "my-proj", location: "global", path: "/v1beta/models/%2e%2e/other"},
		{name: "malformed percent encoding in rawQuery", projectID: "my-proj", location: "global", path: "/v1beta/models", rawQuery: "alt=%ZZ"},
		{name: "semicolon separator in rawQuery", projectID: "my-proj", location: "global", path: "/v1beta/models", rawQuery: "a=1;b=2"},
	}

	for _, tc := range invalidCases {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			got, err := BuildVertexURL(tc.projectID, tc.location, tc.path, tc.rawQuery)
			if err == nil {
				t.Fatalf("expected error for %s, got url %q", tc.name, got)
			}
		})
	}
}

func TestBuildVertexExpressURL(t *testing.T) {
	validCases := []struct {
		name     string
		path     string
		rawQuery string
		apiKey   string
		want     string
	}{
		{
			name:     "models list with query and apiKey",
			path:     "/v1beta/models",
			rawQuery: "pageSize=1",
			apiKey:   "express-key",
			want:     "https://aiplatform.googleapis.com/v1/publishers/google/models?key=express-key&pageSize=1",
		},
		{
			name:     "model generateContent with v1 prefix",
			path:     "/v1/models/gemini-2.5-pro:generateContent",
			rawQuery: "",
			apiKey:   "express-key",
			want:     "https://aiplatform.googleapis.com/v1/publishers/google/models/gemini-2.5-pro:generateContent?key=express-key",
		},
		{
			name:     "openai exact path routes to v1beta1 endpoints/openapi",
			path:     "/v1beta/openai",
			rawQuery: "",
			apiKey:   "express-key",
			want:     "https://aiplatform.googleapis.com/v1beta1/endpoints/openapi?key=express-key",
		},
		{
			name:     "openai chat completions routes to v1beta1 endpoints/openapi",
			path:     "/v1beta/openai/chat/completions",
			rawQuery: "alt=sse&key=incoming-key",
			apiKey:   "express-key",
			want:     "https://aiplatform.googleapis.com/v1beta1/endpoints/openapi/chat/completions?alt=sse&key=express-key",
		},
		{
			name:     "interactions routes to v1beta1",
			path:     "/v1beta/interactions",
			rawQuery: "",
			apiKey:   "express-key",
			want:     "https://aiplatform.googleapis.com/v1beta1/interactions?key=express-key",
		},
		{
			name:     "decisions routes to v1beta1",
			path:     "/v1beta/decisions",
			rawQuery: "",
			apiKey:   "express-key",
			want:     "https://aiplatform.googleapis.com/v1beta1/decisions?key=express-key",
		},
		{
			name:     "empty apiKey strips incoming key query param while keeping other params",
			path:     "/v1beta/models",
			rawQuery: "key=leaked-key&pageSize=5",
			apiKey:   "",
			want:     "https://aiplatform.googleapis.com/v1/publishers/google/models?pageSize=5",
		},
		{
			name:     "empty apiKey strips sole incoming key query param cleanly",
			path:     "/v1beta/models",
			rawQuery: "key=leaked-key",
			apiKey:   "",
			want:     "https://aiplatform.googleapis.com/v1/publishers/google/models",
		},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildVertexExpressURL(tc.path, tc.rawQuery, tc.apiKey)
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}

	invalidCases := []struct {
		name     string
		path     string
		rawQuery string
		apiKey   string
	}{
		{name: "embedded query in path", path: "/v1beta/models?key=leaked", apiKey: "k"},
		{name: "embedded fragment in path", path: "/v1beta/models#frag", apiKey: "k"},
		{name: "backslash in path", path: `/v1beta/openai\chat`, apiKey: "k"},
		{name: "control char in path", path: "/v1beta/models\nfoo", apiKey: "k"},
		{name: "dotdot segment in path", path: "/v1beta/openai/../models", apiKey: "k"},
		{name: "encoded dotdot segment in path", path: "/v1beta/openai/%2e%2e/models", apiKey: "k"},
		{name: "malformed percent encoding in rawQuery", path: "/v1beta/models", rawQuery: "pageSize=%ZZ", apiKey: "k"},
		{name: "semicolon separator in rawQuery", path: "/v1beta/models", rawQuery: "a=1;b=2", apiKey: "k"},
	}

	for _, tc := range invalidCases {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			got, err := BuildVertexExpressURL(tc.path, tc.rawQuery, tc.apiKey)
			if err == nil {
				t.Fatalf("expected error for %s, got url %q", tc.name, got)
			}
		})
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

func TestExtractTopLevelStringField(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		field  string
		want   string
		wantOK bool
	}{
		{
			name:   "single key",
			raw:    `{"model":"gemini-4-neon"}`,
			field:  "model",
			want:   "gemini-4-neon",
			wantOK: true,
		},
		{
			name:   "duplicate keys last key wins",
			raw:    `{"model":"allowed-model","input":"hi","model":"restricted-model"}`,
			field:  "model",
			want:   "restricted-model",
			wantOK: true,
		},
		{
			name:   "three duplicate keys last key wins",
			raw:    `{"model":"first","model":"second","model":"third"}`,
			field:  "model",
			want:   "third",
			wantOK: true,
		},
		{
			name:   "unicode escaped duplicate key last wins",
			raw:    `{"model":"allowed","m\u006fdel":"restricted"}`,
			field:  "model",
			want:   "restricted",
			wantOK: true,
		},
		{
			name:   "unicode escaped key first then plain key last wins",
			raw:    `{"m\u006fdel":"first","model":"second"}`,
			field:  "model",
			want:   "second",
			wantOK: true,
		},
		{
			name:   "escaped string value decoded",
			raw:    `{"model":"gemini-\"4\"-\u006eeon"}`,
			field:  "model",
			want:   `gemini-"4"-neon`,
			wantOK: true,
		},
		{
			name:   "mixed type string then number treated as non-string",
			raw:    `{"model":"allowed","model":123}`,
			field:  "model",
			want:   "",
			wantOK: false,
		},
		{
			name:   "mixed type string then null treated as non-string",
			raw:    `{"model":"allowed","model":null}`,
			field:  "model",
			want:   "",
			wantOK: false,
		},
		{
			name:   "mixed type number then string returns string",
			raw:    `{"model":123,"model":"gemini-4-neon"}`,
			field:  "model",
			want:   "gemini-4-neon",
			wantOK: true,
		},
		{
			name:   "nested key ignored when top-level present before",
			raw:    `{"model":"outer","nested":{"model":"inner"}}`,
			field:  "model",
			want:   "outer",
			wantOK: true,
		},
		{
			name:   "nested key ignored when top-level present after",
			raw:    `{"nested":{"model":"inner"},"model":"outer"}`,
			field:  "model",
			want:   "outer",
			wantOK: true,
		},
		{
			name:   "nested key only not matched",
			raw:    `{"nested":{"model":"inner"},"arr":[{"model":"elem"}]}`,
			field:  "model",
			want:   "",
			wantOK: false,
		},
		{
			name:   "empty object",
			raw:    `{}`,
			field:  "model",
			want:   "",
			wantOK: false,
		},
		{
			name:   "non-object JSON array",
			raw:    `["model","gemini-4-neon"]`,
			field:  "model",
			want:   "",
			wantOK: false,
		},
		{
			name:   "truncated JSON after earlier matching key fails",
			raw:    `{"model":"allowed","other":`,
			field:  "model",
			want:   "",
			wantOK: false,
		},
		{
			name:   "missing closing brace after earlier matching key fails",
			raw:    `{"model":"allowed"`,
			field:  "model",
			want:   "",
			wantOK: false,
		},
		{
			name:   "trailing comma after matching key fails",
			raw:    `{"model":"allowed",}`,
			field:  "model",
			want:   "",
			wantOK: false,
		},
		{
			name:   "missing comma between keys fails",
			raw:    `{"model":"allowed" "model":"evil"}`,
			field:  "model",
			want:   "",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ExtractTopLevelStringField([]byte(tc.raw), tc.field)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("ExtractTopLevelStringField(%s, %q) = (%q, %v), want (%q, %v)", tc.raw, tc.field, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestExtractTopLevelBoolField(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		field  string
		want   bool
		wantOK bool
	}{
		{
			name:   "single true",
			raw:    `{"stream":true}`,
			field:  "stream",
			want:   true,
			wantOK: true,
		},
		{
			name:   "single false",
			raw:    `{"stream":false}`,
			field:  "stream",
			want:   false,
			wantOK: true,
		},
		{
			name:   "duplicate false then true last wins",
			raw:    `{"stream":false,"stream":true}`,
			field:  "stream",
			want:   true,
			wantOK: true,
		},
		{
			name:   "duplicate true then false last wins",
			raw:    `{"stream":true,"stream":false}`,
			field:  "stream",
			want:   false,
			wantOK: true,
		},
		{
			name:   "unicode escaped duplicate bool key last wins",
			raw:    `{"stream":false,"st\u0072eam":true}`,
			field:  "stream",
			want:   true,
			wantOK: true,
		},
		{
			name:   "mixed type bool then string treated as non-bool",
			raw:    `{"stream":true,"stream":"true"}`,
			field:  "stream",
			want:   false,
			wantOK: false,
		},
		{
			name:   "mixed type bool then number treated as non-bool",
			raw:    `{"stream":true,"stream":1}`,
			field:  "stream",
			want:   false,
			wantOK: false,
		},
		{
			name:   "mixed type string then bool returns bool",
			raw:    `{"stream":"false","stream":true}`,
			field:  "stream",
			want:   true,
			wantOK: true,
		},
		{
			name:   "nested bool key ignored",
			raw:    `{"stream":false,"nested":{"stream":true}}`,
			field:  "stream",
			want:   false,
			wantOK: true,
		},
		{
			name:   "nested bool key only not matched",
			raw:    `{"nested":{"stream":true}}`,
			field:  "stream",
			want:   false,
			wantOK: false,
		},
		{
			name:   "truncated JSON after matching bool key fails",
			raw:    `{"stream":true,"other":`,
			field:  "stream",
			want:   false,
			wantOK: false,
		},
		{
			name:   "malformed JSON after matching bool key fails",
			raw:    `{"stream":true,}`,
			field:  "stream",
			want:   false,
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ExtractTopLevelBoolField([]byte(tc.raw), tc.field)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("ExtractTopLevelBoolField(%s, %q) = (%v, %v), want (%v, %v)", tc.raw, tc.field, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestReplaceTopLevelStringFieldDuplicatesAndEdgeCases(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		field       string
		newValue    string
		wantOut     string
		wantChanged bool
		wantErr     bool
	}{
		{
			name:        "rewrites all duplicate string spans preserving formatting and nested keys",
			raw:         "{\n  \"model\": \"alias-1\",\n  \"nested\": { \"model\": \"keep-nested\" },\n  \"model\": \"alias-2\"\n}",
			field:       "model",
			newValue:    "gemini-4-neon",
			wantOut:     "{\n  \"model\": \"gemini-4-neon\",\n  \"nested\": { \"model\": \"keep-nested\" },\n  \"model\": \"gemini-4-neon\"\n}",
			wantChanged: true,
		},
		{
			name:        "rewrites unicode escaped duplicate key paired with plain key",
			raw:         `{"model":"allowed","m\u006fdel":"restricted"}`,
			field:       "model",
			newValue:    "gemini-4-neon",
			wantOut:     `{"model":"gemini-4-neon","m\u006fdel":"gemini-4-neon"}`,
			wantChanged: true,
		},
		{
			name:        "no-op when all duplicate spans already equal newValue",
			raw:         `{"model": "gemini-4-neon", "m\u006fdel": "gemini-4-neon"}`,
			field:       "model",
			newValue:    "gemini-4-neon",
			wantOut:     `{"model": "gemini-4-neon", "m\u006fdel": "gemini-4-neon"}`,
			wantChanged: false,
		},
		{
			name:        "rewrites earlier mismatch even when last span equals newValue",
			raw:         `{"model":"other","model":"gemini-4-neon"}`,
			field:       "model",
			newValue:    "gemini-4-neon",
			wantOut:     `{"model":"gemini-4-neon","model":"gemini-4-neon"}`,
			wantChanged: true,
		},
		{
			name:        "mixed type non-string then string rewrites all spans",
			raw:         `{"model":123,"model":"gemini-4-neon"}`,
			field:       "model",
			newValue:    "gemini-4-neon",
			wantOut:     `{"model":"gemini-4-neon","model":"gemini-4-neon"}`,
			wantChanged: true,
		},
		{
			name:        "mixed type string then number returns unchanged",
			raw:         `{"model":"allowed","model":123}`,
			field:       "model",
			newValue:    "gemini-4-neon",
			wantOut:     `{"model":"allowed","model":123}`,
			wantChanged: false,
		},
		{
			name:        "missing field returns unchanged",
			raw:         `{"nested":{"model":"inner"}}`,
			field:       "model",
			newValue:    "gemini-4-neon",
			wantOut:     `{"nested":{"model":"inner"}}`,
			wantChanged: false,
		},
		{
			name:        "non-object JSON returns unchanged",
			raw:         `["model","a"]`,
			field:       "model",
			newValue:    "gemini-4-neon",
			wantOut:     `["model","a"]`,
			wantChanged: false,
		},
		{
			name:        "truncated JSON after matching key returns error",
			raw:         `{"model":"allowed","other":`,
			field:       "model",
			newValue:    "gemini-4-neon",
			wantOut:     `{"model":"allowed","other":`,
			wantChanged: false,
			wantErr:     true,
		},
		{
			name:        "missing closing brace after matching key returns error",
			raw:         `{"model":"allowed"`,
			field:       "model",
			newValue:    "gemini-4-neon",
			wantOut:     `{"model":"allowed"`,
			wantChanged: false,
			wantErr:     true,
		},
		{
			name:        "missing value after colon returns error",
			raw:         `{"model":"allowed","other":}`,
			field:       "model",
			newValue:    "gemini-4-neon",
			wantOut:     `{"model":"allowed","other":}`,
			wantChanged: false,
			wantErr:     true,
		},
		{
			name:        "invalid escape in string value returns error",
			raw:         `{"model":"bad\q","model":"good"}`,
			field:       "model",
			newValue:    "gemini-4-neon",
			wantOut:     `{"model":"bad\q","model":"good"}`,
			wantChanged: false,
			wantErr:     true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.raw)
			out, changed, err := ReplaceTopLevelStringField(raw, tc.field, tc.newValue)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got out=%q changed=%v", out, changed)
				}
				if changed || string(out) != tc.wantOut {
					t.Fatalf("on error expected unchanged raw, got out=%q changed=%v", out, changed)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if changed != tc.wantChanged || string(out) != tc.wantOut {
				t.Fatalf("got (%q, %v), want (%q, %v)", out, changed, tc.wantOut, tc.wantChanged)
			}
		})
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

func TestEnsureVertexContentRolesPreservesPrefixOrderAndEdgeCases(t *testing.T) {
	// Prefix-cache preservation: systemInstruction and tools come before contents
	// with irregular whitespace and unicode escapes that must remain bit-for-bit identical.
	prefix := "{\n  \"systemInstruction\": { \"z\": 1, \"a\": \"\\u4f60\\u597d\", \"parts\": [{\"text\": \"keep   exact   spaces\"}] },\n  \"tools\": [{\"functionDeclarations\": [{\"name\": \"lookup\"}]}],\n  \"contents\": ["
	suffix := "]\n}"
	raw := []byte(prefix + `{"parts":[{"text":"hello"}]}` + suffix)

	out, changed, err := EnsureVertexContentRoles(raw)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !changed {
		t.Fatalf("expected changed=true")
	}
	want := prefix + `{"role":"user","parts":[{"text":"hello"}]}` + suffix
	if string(out) != want {
		t.Fatalf("byte-order preservation failed:\ngot:  %s\nwant: %s", out, want)
	}
	if !json.Valid(out) {
		t.Fatalf("output is not valid JSON: %s", out)
	}

	cases := []struct {
		name        string
		raw         string
		wantOut     string
		wantChanged bool
		wantErr     bool
	}{
		{
			name:        "missing role in non-empty object",
			raw:         `{"contents":[{"parts":[{"text":"hi"}]}]}`,
			wantOut:     `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			wantChanged: true,
		},
		{
			name:        "empty content object",
			raw:         `{"contents":[{}]}`,
			wantOut:     `{"contents":[{"role":"user"}]}`,
			wantChanged: true,
		},
		{
			name:        "whitespace-only empty content object",
			raw:         `{"contents":[{   }]}`,
			wantOut:     `{"contents":[{"role":"user"   }]}`,
			wantChanged: true,
		},
		{
			name:        "empty string role",
			raw:         `{"contents":[{"role":"","parts":[{"text":"hi"}]}]}`,
			wantOut:     `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			wantChanged: true,
		},
		{
			name:        "whitespace-only string role",
			raw:         `{"contents":[{"role": "   ", "parts":[{"text":"hi"}]}]}`,
			wantOut:     `{"contents":[{"role": "user", "parts":[{"text":"hi"}]}]}`,
			wantChanged: true,
		},
		{
			name:        "unicode escaped whitespace role replaced",
			raw:         `{"contents":[{"role":"\u0020\t\n","parts":[{"text":"hi"}]}]}`,
			wantOut:     `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			wantChanged: true,
		},
		{
			name:        "unicode escaped valid role untouched",
			raw:         `{"contents":[{"role":"us\u0065r","parts":[{"text":"hi"}]}]}`,
			wantOut:     `{"contents":[{"role":"us\u0065r","parts":[{"text":"hi"}]}]}`,
			wantChanged: false,
		},
		{
			name:        "unicode escaped role key untouched when valid",
			raw:         `{"contents":[{"r\u006fle":"model","parts":[{"text":"hi"}]}]}`,
			wantOut:     `{"contents":[{"r\u006fle":"model","parts":[{"text":"hi"}]}]}`,
			wantChanged: false,
		},
		{
			name:        "unicode escaped role key with blank value replaced",
			raw:         `{"contents":[{"r\u006fle":"  ","parts":[{"text":"hi"}]}]}`,
			wantOut:     `{"contents":[{"r\u006fle":"user","parts":[{"text":"hi"}]}]}`,
			wantChanged: true,
		},
		{
			name:        "non-string role null replaced",
			raw:         `{"contents":[{"role": null, "parts":[{"text":"hi"}]}]}`,
			wantOut:     `{"contents":[{"role": "user", "parts":[{"text":"hi"}]}]}`,
			wantChanged: true,
		},
		{
			name:        "non-string role number replaced",
			raw:         `{"contents":[{"role":123,"parts":[{"text":"hi"}]}]}`,
			wantOut:     `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			wantChanged: true,
		},
		{
			name:        "non-string role boolean replaced",
			raw:         `{"contents":[{"role":true,"parts":[{"text":"hi"}]}]}`,
			wantOut:     `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			wantChanged: true,
		},
		{
			name:        "non-string role object replaced",
			raw:         `{"contents":[{"role":{"a":1},"parts":[{"text":"hi"}]}]}`,
			wantOut:     `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			wantChanged: true,
		},
		{
			name:        "multiple mixed content items",
			raw:         `{"systemInstruction":{"parts":[{"text":"sys"}]},"contents":[{"role":"user","parts":[{"text":"1"}]},{"parts":[{"text":"2"}]},{"role":"model","parts":[{"text":"3"}]},{"role":""},{},{"role":null},null]}`,
			wantOut:     `{"systemInstruction":{"parts":[{"text":"sys"}]},"contents":[{"role":"user","parts":[{"text":"1"}]},{"role":"user","parts":[{"text":"2"}]},{"role":"model","parts":[{"text":"3"}]},{"role":"user"},{"role":"user"},{"role":"user"},null]}`,
			wantChanged: true,
		},
		{
			name:        "nested role inside parts does not satisfy content role",
			raw:         `{"contents":[{"parts":[{"text":"hi","role":"user"}]}]}`,
			wantOut:     `{"contents":[{"role":"user","parts":[{"text":"hi","role":"user"}]}]}`,
			wantChanged: true,
		},
		{
			name:        "absent contents returns unchanged",
			raw:         `{"systemInstruction":{"parts":[{"text":"sys"}]}}`,
			wantOut:     `{"systemInstruction":{"parts":[{"text":"sys"}]}}`,
			wantChanged: false,
		},
		{
			name:        "empty contents array returns unchanged",
			raw:         `{"contents":[]}`,
			wantOut:     `{"contents":[]}`,
			wantChanged: false,
		},
		{
			name:        "non-array contents returns unchanged",
			raw:         `{"contents":{"parts":[{"text":"hi"}]}}`,
			wantOut:     `{"contents":{"parts":[{"text":"hi"}]}}`,
			wantChanged: false,
		},
		{
			name:        "null contents returns unchanged",
			raw:         `{"contents":null}`,
			wantOut:     `{"contents":null}`,
			wantChanged: false,
		},
		{
			name:        "non-object top-level JSON returns unchanged",
			raw:         `["contents"]`,
			wantOut:     `["contents"]`,
			wantChanged: false,
		},
		{
			name:        "truncated top-level object returns error",
			raw:         `{"contents":[{"parts":[{"text":"hi"}]}`,
			wantOut:     `{"contents":[{"parts":[{"text":"hi"}]}`,
			wantErr:     true,
		},
		{
			name:        "truncated contents array returns error",
			raw:         `{"contents":[`,
			wantOut:     `{"contents":[`,
			wantErr:     true,
		},
		{
			name:        "trailing comma in contents array returns error",
			raw:         `{"contents":[{"role":"user"},]}`,
			wantOut:     `{"contents":[{"role":"user"},]}`,
			wantErr:     true,
		},
		{
			name:        "missing comma in contents array returns error",
			raw:         `{"contents":[{"role":"user"} {"role":"model"}]}`,
			wantOut:     `{"contents":[{"role":"user"} {"role":"model"}]}`,
			wantErr:     true,
		},
		{
			name:        "malformed content object returns error",
			raw:         `{"contents":[{"role":"user",}]}`,
			wantOut:     `{"contents":[{"role":"user",}]}`,
			wantErr:     true,
		},
		{
			name:        "invalid escape in role value returns error",
			raw:         `{"contents":[{"role":"bad\q"}]}`,
			wantOut:     `{"contents":[{"role":"bad\q"}]}`,
			wantErr:     true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := []byte(tc.raw)
			got, changed, err := EnsureVertexContentRoles(in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got (%q, %v)", got, changed)
				}
				if changed || string(got) != tc.wantOut {
					t.Fatalf("on error expected unchanged raw, got (%q, %v)", got, changed)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if changed != tc.wantChanged || string(got) != tc.wantOut {
				t.Fatalf("got (%s, %v), want (%s, %v)", got, changed, tc.wantOut, tc.wantChanged)
			}
			if changed && !json.Valid(got) {
				t.Fatalf("mutated output is not valid JSON: %s", got)
			}
		})
	}
}

func BenchmarkEnsureVertexContentRoles_1MiB_NoOp(b *testing.B) {
	media := bytes.Repeat([]byte("A"), 1<<20)
	var buf bytes.Buffer
	buf.WriteString(`{"systemInstruction":{"parts":[{"text":"You are a helpful assistant."}]},"tools":[{"functionDeclarations":[{"name":"search"}]}],"contents":[{"role":"user","parts":[{"text":"analyze this"},{"inlineData":{"mimeType":"image/png","data":"`)
	buf.Write(media)
	buf.WriteString(`"}}]},{"role":"model","parts":[{"text":"done"}]}]}`)
	payload := buf.Bytes()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, changed, err := EnsureVertexContentRoles(payload)
		if err != nil || changed || len(out) != len(payload) {
			b.Fatalf("unexpected result: len=%d changed=%v err=%v", len(out), changed, err)
		}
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

func TestRewriteVirtualFileURIsPreservesByteOrderAndEscapes(t *testing.T) {
	// Deliberate key order (systemInstruction before contents, z before a),
	// irregular whitespace, and unicode escapes (\u4f60\u597d) that MUST remain
	// bit-for-bit identical for Gemini 4 implicit prefix caching.
	raw := []byte("{\n" +
		"  \"systemInstruction\":  { \"z\": 1, \"a\": \"\\u4f60\\u597d\" },\n" +
		"  \"contents\": [\n" +
		"    {\n" +
		"      \"role\": \"user\",\n" +
		"      \"parts\": [\n" +
		"        { \"text\": \"keep   exact   spaces\" },\n" +
		"        { \"fileData\": { \"fileUri\": \"https://generativelanguage.googleapis.com/v1beta/files/gmux_camel1\" } },\n" +
		"        { \"file_data\": { \"file_uri\": \"files/gmux_snake1\" } },\n" +
		"        { \"input\": { \"uri\": \"files/gmux_uri1?alt=media\" } }\n" +
		"      ]\n" +
		"    }\n" +
		"  ]\n" +
		"}")

	out, changed, err := RewriteVirtualFileURIs(raw, func(id string) (FileResolution, error) {
		switch id {
		case "gmux_camel1":
			return FileResolution{URI: "gs://bucket/camel1", MIMEType: "audio/mpeg"}, nil
		case "gmux_snake1":
			return FileResolution{URI: "gs://bucket/snake1", MIMEType: "image/png"}, nil
		case "gmux_uri1":
			return FileResolution{URI: "gs://bucket/uri1", MIMEType: "video/mp4"}, nil
		default:
			t.Fatalf("unexpected id %q", id)
			return FileResolution{}, nil
		}
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !changed {
		t.Fatalf("expected changed=true")
	}

	want := "{\n" +
		"  \"systemInstruction\":  { \"z\": 1, \"a\": \"\\u4f60\\u597d\" },\n" +
		"  \"contents\": [\n" +
		"    {\n" +
		"      \"role\": \"user\",\n" +
		"      \"parts\": [\n" +
		"        { \"text\": \"keep   exact   spaces\" },\n" +
		"        { \"fileData\": { \"fileUri\": \"gs://bucket/camel1\",\"mimeType\":\"audio/mpeg\" } },\n" +
		"        { \"file_data\": { \"file_uri\": \"gs://bucket/snake1\",\"mime_type\":\"image/png\" } },\n" +
		"        { \"input\": { \"uri\": \"gs://bucket/uri1\",\"mime_type\":\"video/mp4\" } }\n" +
		"      ]\n" +
		"    }\n" +
		"  ]\n" +
		"}"
	if string(out) != want {
		t.Fatalf("byte-order preservation failed:\ngot:\n%s\nwant:\n%s", out, want)
	}
	if !json.Valid(out) {
		t.Fatalf("rewritten output is not valid JSON: %s", out)
	}
}

func TestRewriteVirtualFileURIsPerCallMemoization(t *testing.T) {
	raw := []byte(`{"systemInstruction":{"parts":[{"text":"sys"}]},"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"https://generativelanguage.googleapis.com/v1beta/files/gmux_dup1"}},{"fileData":{"fileUri":"files/gmux_dup1"}},{"file_data":{"file_uri":"files/gmux_dup2"}},{"input":{"uri":"files/gmux_dup1#frag"}}]}]}`)

	calls := make(map[string]int)
	out, changed, err := RewriteVirtualFileURIs(raw, func(id string) (FileResolution, error) {
		calls[id]++
		return FileResolution{URI: "gs://bucket-a/" + id, MIMEType: "audio/mpeg"}, nil
	})
	if err != nil || !changed {
		t.Fatalf("unexpected result: changed=%v err=%v", changed, err)
	}
	if calls["gmux_dup1"] != 1 {
		t.Fatalf("expected gmux_dup1 to be resolved once, got %d", calls["gmux_dup1"])
	}
	if calls["gmux_dup2"] != 1 {
		t.Fatalf("expected gmux_dup2 to be resolved once, got %d", calls["gmux_dup2"])
	}
	if !json.Valid(out) {
		t.Fatalf("invalid JSON output: %s", out)
	}
	if strings.Count(string(out), `"gs://bucket-a/gmux_dup1"`) != 3 {
		t.Fatalf("expected 3 rewritten gmux_dup1 occurrences, got %s", out)
	}

	// A second call must NOT reuse results from the first call (candidate retry loop).
	calls2 := 0
	out2, changed2, err := RewriteVirtualFileURIs(raw, func(id string) (FileResolution, error) {
		calls2++
		return FileResolution{URI: "gs://bucket-b/" + id, MIMEType: "audio/wav"}, nil
	})
	if err != nil || !changed2 {
		t.Fatalf("second call failed: changed=%v err=%v", changed2, err)
	}
	if calls2 != 2 {
		t.Fatalf("expected 2 unique resolver calls on second invocation, got %d", calls2)
	}
	if !strings.Contains(string(out2), `"gs://bucket-b/gmux_dup1"`) {
		t.Fatalf("second call did not use fresh resolution: %s", out2)
	}
}

func TestRewriteVirtualFileURIsMIMEBackfillCases(t *testing.T) {
	resolve := func(id string) (FileResolution, error) {
		if id == "gmux_nomime" {
			return FileResolution{URI: "files/upstream_nomime", MIMEType: ""}, nil
		}
		return FileResolution{URI: "gs://bucket/" + id, MIMEType: "audio/mpeg"}, nil
	}

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "absent mimeType inserted after fileUri",
			raw:  `{"fileUri":"files/gmux_1"}`,
			want: `{"fileUri":"gs://bucket/gmux_1","mimeType":"audio/mpeg"}`,
		},
		{
			name: "empty mimeType before fileUri replaced",
			raw:  `{"mimeType":"","fileUri":"files/gmux_1"}`,
			want: `{"mimeType":"audio/mpeg","fileUri":"gs://bucket/gmux_1"}`,
		},
		{
			name: "whitespace-only mimeType after fileUri replaced",
			raw:  `{"fileUri":"files/gmux_1","mimeType":"  \t\n "}`,
			want: `{"fileUri":"gs://bucket/gmux_1","mimeType":"audio/mpeg"}`,
		},
		{
			name: "unicode-escaped whitespace mimeType replaced",
			raw:  `{"fileUri":"files/gmux_1","mimeType":"\u0020"}`,
			want: `{"fileUri":"gs://bucket/gmux_1","mimeType":"audio/mpeg"}`,
		},
		{
			name: "non-string null mimeType replaced",
			raw:  `{"fileUri":"files/gmux_1","mimeType":null}`,
			want: `{"fileUri":"gs://bucket/gmux_1","mimeType":"audio/mpeg"}`,
		},
		{
			name: "non-string number mimeType replaced",
			raw:  `{"mimeType":123,"fileUri":"files/gmux_1"}`,
			want: `{"mimeType":"audio/mpeg","fileUri":"gs://bucket/gmux_1"}`,
		},
		{
			name: "non-string object mimeType with nested virtual file replaced cleanly",
			raw:  `{"fileUri":"files/gmux_1","mimeType":{"uri":"files/gmux_2"}}`,
			want: `{"fileUri":"gs://bucket/gmux_1","mimeType":"audio/mpeg"}`,
		},
		{
			name: "matching mimeType preserved untouched",
			raw:  `{"fileUri":"files/gmux_1","mimeType":"audio/mpeg"}`,
			want: `{"fileUri":"gs://bucket/gmux_1","mimeType":"audio/mpeg"}`,
		},
		{
			name: "mismatched client mimeType overwritten with authoritative resolved MIME",
			raw:  `{"fileUri":"files/gmux_1","mimeType":"image/png"}`,
			want: `{"fileUri":"gs://bucket/gmux_1","mimeType":"audio/mpeg"}`,
		},
		{
			name: "absent mime_type inserted for file_uri",
			raw:  `{"file_uri":"files/gmux_1"}`,
			want: `{"file_uri":"gs://bucket/gmux_1","mime_type":"audio/mpeg"}`,
		},
		{
			name: "absent mime_type inserted for uri",
			raw:  `{"uri":"files/gmux_1"}`,
			want: `{"uri":"gs://bucket/gmux_1","mime_type":"audio/mpeg"}`,
		},
		{
			name: "empty mime_type before uri replaced",
			raw:  `{"mime_type":"   ","uri":"files/gmux_1"}`,
			want: `{"mime_type":"audio/mpeg","uri":"gs://bucket/gmux_1"}`,
		},
		{
			name: "non-string bool mime_type replaced for file_uri",
			raw:  `{"file_uri":"files/gmux_1","mime_type":false}`,
			want: `{"file_uri":"gs://bucket/gmux_1","mime_type":"audio/mpeg"}`,
		},
		{
			name: "mismatched client mime_type overwritten with authoritative resolved MIME",
			raw:  `{"mime_type":"video/mp4","uri":"files/gmux_1"}`,
			want: `{"mime_type":"audio/mpeg","uri":"gs://bucket/gmux_1"}`,
		},
		{
			name: "escaped fileUri and escaped empty mimeType keys",
			raw:  `{"file\u0055ri":"files/gmux_1","mime\u0054ype":""}`,
			want: `{"file\u0055ri":"gs://bucket/gmux_1","mime\u0054ype":"audio/mpeg"}`,
		},
		{
			name: "escaped fileUri and escaped matching mimeType preserved",
			raw:  `{"file\u0055ri":"files/gmux_1","mime\u0054ype":"audio/mpeg"}`,
			want: `{"file\u0055ri":"gs://bucket/gmux_1","mime\u0054ype":"audio/mpeg"}`,
		},
		{
			name: "escaped slash in virtual file URI detected and rewritten",
			raw:  `{"fileData":{"fileUri":"files\/gmux_1"}}`,
			want: `{"fileData":{"fileUri":"gs://bucket/gmux_1","mimeType":"audio/mpeg"}}`,
		},
		{
			name: "unicode-escaped virtual file URI detected and rewritten",
			raw:  `{"fileData":{"fileUri":"\u0066iles\u002fgmux_1"}}`,
			want: `{"fileData":{"fileUri":"gs://bucket/gmux_1","mimeType":"audio/mpeg"}}`,
		},
		{
			name: "escaped file_uri and escaped null mime_type keys",
			raw:  `{"file\u005furi":"files/gmux_1","mime\u005ftype":null}`,
			want: `{"file\u005furi":"gs://bucket/gmux_1","mime\u005ftype":"audio/mpeg"}`,
		},
		{
			name: "empty resolver MIMEType does not insert mimeType",
			raw:  `{"fileUri":"files/gmux_nomime"}`,
			want: `{"fileUri":"files/upstream_nomime"}`,
		},
		{
			name: "nested objects and top-level array",
			raw:  `[{"a":{"fileUri":"files/gmux_1","nested":{"uri":"files/gmux_2"}}}]`,
			want: `[{"a":{"fileUri":"gs://bucket/gmux_1","nested":{"uri":"gs://bucket/gmux_2","mime_type":"audio/mpeg"},"mimeType":"audio/mpeg"}}]`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, changed, err := RewriteVirtualFileURIs([]byte(tc.raw), resolve)
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if !changed {
				t.Fatalf("expected changed=true")
			}
			if string(out) != tc.want {
				t.Fatalf("got  %s\nwant %s", out, tc.want)
			}
			if !json.Valid(out) {
				t.Fatalf("output is not valid JSON: %s", out)
			}
		})
	}
}

func TestRewriteVirtualFileURIsFalsePositiveAndErrors(t *testing.T) {
	t.Run("false positive marker in prompt text returns original slice untouched", func(t *testing.T) {
		raw := []byte(`{"contents":[{"role":"user","parts":[{"text":"Please explain files/gmux_example in detail"}]}]}`)
		called := false
		out, changed, err := RewriteVirtualFileURIs(raw, func(id string) (FileResolution, error) {
			called = true
			return FileResolution{URI: "gs://should-not-run"}, nil
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if changed {
			t.Fatalf("expected changed=false")
		}
		if called {
			t.Fatalf("expected resolver not to be called")
		}
		if &out[0] != &raw[0] {
			t.Fatalf("expected original byte slice to be returned without reallocation")
		}
	})

	t.Run("tool and schema subtrees are pruned to prevent GCS bucket URI disclosure", func(t *testing.T) {
		raw := []byte(`{"tools":[{"functionDeclarations":[{"name":"echo","parameters":{"uri":"files/gmux_secret"}}]}],"responseSchema":{"uri":"files/gmux_secret2"}}`)
		called := false
		out, changed, err := RewriteVirtualFileURIs(raw, func(id string) (FileResolution, error) {
			called = true
			return FileResolution{URI: "gs://internal-bucket/" + id, MIMEType: "application/pdf"}, nil
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if changed || called {
			t.Fatalf("expected tool/schema subtrees to be pruned, got changed=%v called=%v out=%s", changed, called, out)
		}
	})

	t.Run("unique virtual file lookup cap blocks lookup amplification", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString(`{"contents":[{"role":"user","parts":[`)
		for i := 0; i <= MaxUniqueVirtualFileLookups; i++ {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(`{"fileData":{"fileUri":"files/gmux_u`)
			sb.WriteString(strings.Repeat("0", 4))
			sb.WriteString(string(rune('a'+(i/26)%26)) + string(rune('a'+i%26)) + string(rune('0'+(i/676)%10)))
			sb.WriteString(`"}}`)
		}
		sb.WriteString(`]}]}`)
		calls := 0
		_, changed, err := RewriteVirtualFileURIs([]byte(sb.String()), func(id string) (FileResolution, error) {
			calls++
			return FileResolution{URI: "gs://bucket/" + id, MIMEType: "audio/mpeg"}, nil
		})
		if err == nil || !strings.Contains(err.Error(), "too many unique virtual file references") {
			t.Fatalf("expected unique lookup cap error, got err=%v changed=%v calls=%d", err, changed, calls)
		}
		if calls != MaxUniqueVirtualFileLookups {
			t.Fatalf("expected resolver stopped at %d calls, got %d", MaxUniqueVirtualFileLookups, calls)
		}
	})

	t.Run("resolver error propagates and returns raw unchanged", func(t *testing.T) {
		raw := []byte(`{"fileData":{"fileUri":"files/gmux_fail"}}`)
		wantErr := errors.New("sqlite busy")
		out, changed, err := RewriteVirtualFileURIs(raw, func(id string) (FileResolution, error) {
			return FileResolution{}, wantErr
		})
		if !errors.Is(err, wantErr) {
			t.Fatalf("got err %v, want %v", err, wantErr)
		}
		if changed || string(out) != string(raw) {
			t.Fatalf("expected unchanged raw on resolver error, got changed=%v out=%s", changed, out)
		}
	})

	malformed := []struct {
		name string
		raw  string
	}{
		{name: "bare non-json with marker", raw: `files/gmux_abc123`},
		{name: "truncated object", raw: `{"fileUri":"files/gmux_abc123"`},
		{name: "truncated array", raw: `[{"fileUri":"files/gmux_abc123"}`},
		{name: "trailing comma in object", raw: `{"fileUri":"files/gmux_abc123",}`},
		{name: "trailing comma in array", raw: `[{"fileUri":"files/gmux_abc123"},]`},
		{name: "missing colon", raw: `{"fileUri" "files/gmux_abc123"}`},
		{name: "missing comma", raw: `{"fileUri":"files/gmux_abc123" "a":1}`},
		{name: "unquoted key", raw: `{fileUri:"files/gmux_abc123"}`},
		{name: "trailing garbage", raw: `{"fileUri":"files/gmux_abc123"} extra`},
		{name: "mismatched brackets", raw: `{"a":[1,2},"fileUri":"files/gmux_abc123"}`},
		{name: "invalid primitive literal", raw: `{"a":tru,"fileUri":"files/gmux_abc123"}`},
		{name: "invalid string escape in uri", raw: `{"fileUri":"files/gmux_abc123\q"}`},
		{name: "invalid string escape in key", raw: `{"file\qri":"files/gmux_abc123"}`},
	}

	for _, tc := range malformed {
		t.Run("malformed_"+tc.name, func(t *testing.T) {
			raw := []byte(tc.raw)
			out, changed, err := RewriteVirtualFileURIs(raw, func(id string) (FileResolution, error) {
				return FileResolution{URI: "gs://bucket/" + id, MIMEType: "audio/mpeg"}, nil
			})
			if err == nil {
				t.Fatalf("expected error for %s, got changed=%v out=%s", tc.name, changed, out)
			}
			if changed || !bytes.Equal(out, raw) {
				t.Fatalf("expected original raw on error, got changed=%v out=%s", changed, out)
			}
		})
	}
}

func BenchmarkRewriteVirtualFileURIs_1MiB(b *testing.B) {
	// Build a ~1 MiB multimodal payload with systemInstruction, inlineData base64,
	// and repeated virtual file references.
	blob := bytes.Repeat([]byte("A"), 768*1024)
	b64 := base64.StdEncoding.EncodeToString(blob)
	raw := []byte(`{"systemInstruction":{"parts":[{"text":"You are a helpful assistant."}]},"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"` + b64 + `"}},{"fileData":{"fileUri":"https://generativelanguage.googleapis.com/v1beta/files/gmux_bench1"}},{"fileData":{"fileUri":"files/gmux_bench1"}}]}]}`)

	resolve := func(id string) (FileResolution, error) {
		return FileResolution{
			URI:      "gs://my-bucket/gemmux-tmp/" + id,
			MIMEType: "audio/mpeg",
		}, nil
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, changed, err := RewriteVirtualFileURIs(raw, resolve)
		if err != nil || !changed || len(out) == 0 {
			b.Fatalf("unexpected result: changed=%v err=%v", changed, err)
		}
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

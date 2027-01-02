# Changelog

## [1.0.3] - 2027-01-02

### Performance & Cache Preservation

- `vertexnorm`: Replace full-tree JSON unmarshal/marshal in `EnsureVertexContentRoles` with depth-1 byte-span scanning and minimal in-place splicing, eliminating allocations on no-op payloads and preserving Gemini 4 implicit prefix caches (#10).
- `vertexnorm`: Replace full-tree JSON rewrite in `RewriteVirtualFileURIs` with a byte-span JSON splicer and per-call resolver memoization, preserving untouched JSON key order and Unicode escapes (#12).
- `live`: Tighten `TapServerFrame` fast-path guard so Live Interactions streaming media delta frames carrying only `interaction_id` bypass full `json.Unmarshal` (#11).

### Security & Correctness

- `vertexnorm`: Harden `RewriteVirtualFileURIs` & `HasVirtualFileURI` to detect JSON-escaped virtual file references (`files\/gmux_`, `\u0066iles/gmux_`), enforce authoritative resolved MIME types, cap unique virtual file lookups per payload (`MaxUniqueVirtualFileLookups = 128`), and prune tool/schema subtrees to prevent internal GCS bucket URI disclosure.
- `live`: Enforce strict path segment and `/ws/` method boundaries in `DetectMode`, trim whitespace-only IDs in `BuildCompleteFrame`, and add comprehensive unit test coverage (#9).

## [1.0.2] - 2026-12-31

### Security & Hardening

- `vertexnorm`: Enforce strict validation on `projectID`, `location` DNS labels, `aiStudioPath` traversal/control characters, and `rawQuery` parsing across `BuildVertexURL` and `BuildVertexExpressURL` (#4).
- `vertexnorm`: Scan all top-level JSON keys through closing `}` with last-key-wins extraction and rewrite every duplicate top-level span in `ReplaceTopLevelStringField` to prevent duplicate-key smuggling while preserving byte-order fast-path (#6).
- `resumable`: Add `ParseCommandStrict`, `Command.ValidateOffset`, `ErrInvalidCommand`, and `ErrInvalidContentLength` with strict validation of conflicting/negative/overflowing headers while preserving backward compatibility on `ParseCommand` (#1).
- `resumable`: Reject empty upload chunks, harden UTF-8 4KB boundary validation, block UTF-8 BOM HTML/SVG/XML+SVG smuggling and BZIP2 archives, and exclude scriptable `text/*` MIME types (#7).
- `live`: Validate mode, Vertex `location`, `projectID`, and `aiStudioBaseURL` scheme/host and strip both `key` and `auth_token` query credentials in `BuildUpstreamWSURL` (#3).

### Performance & Telemetry

- `audio`: Pre-size the JSON byte buffer once for inline audio base64 encoding in `BuildTranscribeInteractionRequest`, eliminating intermediate string allocations (#2).
- `live`: Unify `serverFrameUsage` handling in `TapServerFrame`, support `responseTokenCount`, top-level `status`, nested `interaction.usage` durations, and `session_duration_seconds` fast-path (#5).

## [1.0.1] - 2026-12-28

### Added

- `vertexnorm.BuildVertexURL`: Support official multi-regional `.rep.googleapis.com` endpoints (`https://aiplatform.{us|eu}.rep.googleapis.com`) for `/v1beta/decisions` requests.
- `vertexnorm.RegionForModel` & `IsDecisionV1Model`: Auto-map `gemini-decision-2` from `global` to `us` while preserving `eu`, and detect AI-Studio-only `gemini-decision-1`.

## [1.0.0] - 2026-12-28

### Added

- Extracted zero-dependency Google native wire codec packages (`vertexnorm`, `resumable`, `audio`, `live`) from `GemMux/GemMux` into standalone MIT-licensed module `github.com/gemmux/gemmux-sdk`.

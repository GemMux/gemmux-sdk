# Changelog

## [1.0.1] - 2026-12-28

### Added

- `vertexnorm.BuildVertexURL`: Support official multi-regional `.rep.googleapis.com` endpoints (`https://aiplatform.{us|eu}.rep.googleapis.com`) for `/v1beta/decisions` requests.
- `vertexnorm.RegionForModel` & `IsDecisionV1Model`: Auto-map `gemini-decision-2` from `global` to `us` while preserving `eu`, and detect AI-Studio-only `gemini-decision-1`.

## [1.0.0] - 2026-12-28

### Added

- Extracted zero-dependency Google native wire codec packages (`vertexnorm`, `resumable`, `audio`, `live`) from `GemMux/GemMux` into standalone MIT-licensed module `github.com/gemmux/gemmux-sdk`.

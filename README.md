# gemmux-sdk

**Zero-dependency, pure Go standard-library wire codecs** for official **Google AI Studio (Gemini Developer API)** and **Google Cloud Gemini platform (formerly Vertex AI)** protocols, extracted from [GemMux](https://github.com/GemMux/GemMux) under the **MIT License**.

[![Go Reference](https://pkg.go.dev/badge/github.com/gemmux/gemmux-sdk.svg)](https://pkg.go.dev/github.com/gemmux/gemmux-sdk)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)

## Packages

| Package | Description |
| :--- | :--- |
| `vertexnorm` | Google AI Studio ↔ Google Cloud Gemini platform (formerly Vertex AI) request/response normalization, regional endpoint builders (`global`, `us`, `eu`, and `aiplatform.{us\|eu}.rep.googleapis.com` for `/v1beta/decisions`), and GCS `mimeType` injection. |
| `resumable` | Google Resumable Upload protocol state machine (`X-Goog-Upload-*` headers, byte offset validation, 4 KB magic-byte + official Google MIME verification). |
| `audio` | Strictly locked `verbatim` Whisper (`gemini-transcribe-1`) request/response codecs, `srt`/`vtt` subtitle formatters, and 24 kHz PCM → RIFF WAV header encoding (`gemini-3.8-flash-tts`). |
| `live` | Dual-generation Live WebSocket frame & handshake helpers covering next-gen Live Interactions (`WSS /v1beta/interactions/live` for `gemini-live-duplex-1` / `genie-4`) and legacy `BidiGenerateContent`. |

## Installation

```bash
go get github.com/gemmux/gemmux-sdk@v1.0.1
```

## Design Guarantee

- **Zero External Dependencies**: `go.mod` contains zero third-party `require` entries—only the Go standard library.
- **Zero CGO**: Safe for static cross-compilation (`CGO_ENABLED=0`) and embedding inside servers, CLIs, or proxies.

## License

[MIT](./LICENSE)

> [!IMPORTANT]
> **Target the `develop` branch (not `main`)** — `main` is reserved exclusively for release merges from `develop`. All feature, bugfix, documentation, and dependency PRs must target `develop`.
> **请将目标分支设为 `develop`（而非 `main`）** — `main` 仅用于从 `develop` 合并发布正式版本。

## Summary

<!-- Describe what this PR changes and why. -->

## Verification Checklist

- [ ] Target branch is set to `develop` (not `main`)
- [ ] `go.mod` maintains zero external `require` dependencies
- [ ] `go vet ./...` passes
- [ ] `go test -race -count=1 ./...` passes
- [ ] `CGO_ENABLED=0 go build ./...` succeeds
- [ ] Verbatim audio lock and official `googleapis.com` endpoint invariants remain intact

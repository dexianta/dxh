# DXH Mobile & Web PWA Sources

`internal/remote/web/index.html` is generated from the files in this directory.

- Edit files under `internal/remote/web/src/` (not `web/index.html` directly), then run `make pwa-build` (`go generate ./internal/remote`).
- `js/20-workspace.js` through `js/99-events-boot.js` are concatenated fragments inside a single `startRemote(...)` closure, so validate JS syntax on the assembled `web/index.html` rather than individual fragments.
- `go test ./internal/remote -run TestWebIndexMatchesSources` verifies that `web/index.html` stays byte-for-byte in sync with `web/src/`.

# CLAUDE.md

Guidance for AI coding agents working in this repository.

## Project

- Go core `ssmt` (`cmd/ssmt`, `internal/`) plus the tray app (`ui`, a Go module of its own): the tray menu is
  native (NSMenu through cgo on macOS), the windows are drawn with Viva (`github.com/vivaui/viva`). Design doc 5.2.
- The UI spawns `ssmt serve --stdio` and talks JSON-RPC 2.0 (`docs/rpc-protocol.md`). The core is the only writer of the config file.
- Design: `docs/ssm-tunnel-design.md`. Code comments cite its section numbers (e.g. "4.4"); keep numbering stable.
- Module path is `ssm-tunnel` (do not change).

## Git

- Commit locally; **never push** unless explicitly asked.
- Commit messages are **English only** and follow **Conventional Commits** (`type(scope): description`, imperative,
  subject ≤ 72 chars, body wrapped at 72). Commitizen (`cz`, config in `.cz.toml`) reads them for version bumps and
  the changelog, so pick the type carefully:
  - `feat` user-visible feature (minor bump), `fix` bug fix (patch bump), `perf`, `refactor`, `docs`, `test`,
    `build`, `ci`, `chore`, `style`, `revert`. Breaking changes: `!` after the scope and a `BREAKING CHANGE:` footer.
  - Scopes: `core`, `cli`, `ui`, `rpc`, `config`, `auth`, `tunnel`, `discovery`, `rdp`, `i18n`, `docs`, `tools`,
    `build`, `ci`, `deps`; or a package name under `internal/`.
  - Commits before v0.1.0 predate this convention.
- Author: `SolardiaX <solardiax@icloud.com>`.
- `make hooks` installs `tools/git-hooks` (rejects non-English or non-conventional messages and subjects over 72
  characters; uses `cz check` when installed).

## Versioning and releases

- Semantic Versioning, `0.x` until 1.0 (breaking changes bump the minor version). The version exists only as an
  annotated git tag `vX.Y.Z`; `make build` and `make macos-app` derive everything from `git describe`.
- `make bump` runs `cz bump`: it computes the next version from the commits, updates `CHANGELOG.md` (English only,
  generated) and creates the release commit and tag. Ask before bumping, and never push tags without being asked.
- Pushing a `vX.Y.Z` tag runs `.github/workflows/release.yml`. It first runs the whole CI (`ci.yml`, called as a
  reusable workflow) on that commit and stops unless it passes, then builds CLI archives for Linux, Windows and
  macOS, the macOS app as a zip, `SHA256SUMS`, and a GitHub Release whose notes are that version's `CHANGELOG.md`
  section. So a pushed tag is a public release.

## Language and i18n

- All code, comments, identifiers, log lines, CLI output and error strings are **English**.
- The core never sends user-facing prose to the UI. It sends a stable message key plus arguments,
  e.g. `{"key":"tunnel.idle_closed","args":{"min":30}}` (catalog: `internal/msg`).
  - Add a key to `internal/msg` (English template) **and** to both UI catalogs.
  - Keys are part of the RPC protocol: never rename or repurpose one; add a new key instead. `internal/msg/catalog.go`
    is the list of keys; the format is documented in `docs/rpc-protocol.md` ("Messages").
  - `go test ./internal/msg` checks the UI catalogs against the core, and that Go sources contain no CJK text.
  - Free-form detail (AWS SDK errors etc.) goes into an arg such as `error` and is shown untranslated.
- The tray app ships English (development language, fallback) and Simplified Chinese
  (`ui/Resources/{en,zh-Hans}.lproj`). Language defaults to the system and can be overridden in Settings.
  Every user-visible string goes through `L()`; never hard-code UI text.
- Docs are bilingual: `name.md` (English, primary) and `name.zh-CN.md` (Simplified Chinese) with a language switch
  line at the top. Change both in the same commit; keep headings and section numbers 1:1.
- `README.md` / `README.zh-CN.md` screenshots come from `tools/readme-shots.sh` (made-up demo data, menu window only);
  rerun it after visible menu changes.
- `go run ./tools/genmockup` generates `docs/ssm-tunnel-mockup*.html`; keep the mockup in sync with the real UI and regenerate after UI changes.
- Use inclusive language (allowlist/denylist, primary/replica).

## License

- The project is Apache-2.0 (`LICENSE`, `NOTICE`, copyright "The ssm-tunnel contributors").
- New dependencies must have a license compatible with distributing under Apache-2.0: Apache-2.0, MIT, BSD, ISC
  are fine; ask before adding anything copyleft (GPL, LGPL, AGPL, MPL, EPL) or without a license.
- The session-manager-plugin source (Apache-2.0) is compiled into `ssmt`; sessions run in `ssmt session-worker`
  (design doc 5.1). go.mod pins it to a release tag's commit and `plugin.SourceVersion` names that release; update
  both together (the plugin-update workflow does). Its data-path dependencies (smux, gorilla/websocket) are pinned to
  the copies it vendors: keep `go run ./tools/plugindeps` passing. `third_party/twinj-uuid` replaces a deleted repo.
- Binary distributions ship the licenses of everything linked in: `tools/gennotices` (run by `make macos-app`)
  collects them for the Go modules, the plugin source included.

## Tools

- Tools under `tools/` are Go programs (`go run ./tools/<name>`) using the standard library only, or shell scripts.
  No Python. They live in the main module but are never linked into `ssmt`, so they don't affect its dependencies.

## Publishing hygiene

- Publishable files must not contain Amazon-internal references or real personal/account data
  (real usernames, AWS account IDs, instance IDs, profile names). Use obvious placeholders such as
  `123456789012`, `i-0123456789abcdef0`, `dev`, `prod`.

## Build and test

```sh
make build lint test        # gofmt + go vet, go test -race ./... (and the same for ui)
make macos-app              # build/SSM Tunnel.app (needs the Xcode command line tools)
make ui-demo                # the tray app with made-up demo data, no core or AWS
```

- Smoke tests of `ssmt` subcommands run with a temporary `HOME` so they never touch the real `~/.ssh` or config.
- UI self-tests (`ui/ui_test.go`; test builds with `-tags vivahead` and `SSMT_UI_OPEN`) must not trigger
  interactive sign-in (no browser SSO), and screenshots capture only the app's own windows, never the full screen.
- Never print secrets (plugin `TokenValue`, RDP passwords); use `pgrep -l`, not `pgrep -fl`.

## AWS safety

- Prefer read-only calls. Never modify or delete AWS resources unless the user explicitly asks; treat unknown accounts as production.

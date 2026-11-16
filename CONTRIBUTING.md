# Contributing to CloudFerry

Thanks for helping. CloudFerry moves people's files, so the rules about safety matter more than the rules about style.

## Build and test

You need Go (the version in `go.mod`), `rclone` 1.69 or newer, and for the desktop app node 22 with npm.

```
make build        # bin/cloudferry
make test         # Go unit tests and the Nautilus extension tests
make lint         # gofmt and go vet
make e2e          # end-to-end tests with the built binary (needs rclone)
make selftest     # sandboxed run: fake HOME, a local folder plays the cloud
make app-deps && make app   # the desktop app (separate Go module in app/)
```

Before you open a pull request, make sure these are clean:

```
gofmt -l .
go vet ./...
GOOS=windows go vet ./...      # the code outside platform packages must stay portable
go test ./...
```

## Safety rules

- **Never test against a real cloud account.** Tests and scripts use temporary directories, a local folder as the "remote", or a fake rclone. Do not put your own rclone remote names in tests, scripts or docs.
- Do not touch the real `~/.config/cloudferry`, `~/.local/state/cloudferry` or the trash in tests. Use a temporary `HOME` and `XDG_*` directories (see `scripts/selftest.sh`).
- The data-safety rules in [docs/PRD.md](docs/PRD.md) section 4.1 are not negotiable: the delete guard, the local trash, "the older version is kept", the journal, never starting a first sync by itself. A change that weakens one needs a design discussion in an issue first.
- A failure to read a side (network, sign-in, listing) must never be treated as "that side is empty".

## Code layout

Cloud-specific code lives in its provider package, OS-specific code in its platform package, and a test enforces the import rules between the layers. Read [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) first, then [docs/DECISIONS.md](docs/DECISIONS.md) for the why behind the big choices.

## Pull requests

- Keep a change small and about one thing. Standard library first; a new dependency needs a one-line reason in the pull request.
- Add or update tests for what you change: one test per rule or acceptance criterion is enough.
- Commit messages: a short imperative first line (for example `Fix delete guard for empty folders`), then a few lines of why if it is not obvious. Reference the issue if there is one.
- Update the docs (`README.md`, `docs/INSTALL.md`) when behaviour users see changes.

## Reporting problems

Bugs and ideas: open an issue and fill in the template. Security problems: see [SECURITY.md](SECURITY.md), not a public issue. Everyone taking part follows the [Code of Conduct](CODE_OF_CONDUCT.md).

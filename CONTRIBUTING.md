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
make app-dev      # the test app, next to your installed one
```

**Release app and test app.** `make app-dev` starts "CloudFerry TEST": its own daemon, settings and folders in `.dev-sandbox/`, with a TEST badge in the header. Your installed CloudFerry keeps running. Do not sign in to a real cloud account in the test app. `make app-dev-live` is the same window connected to your real daemon and folders (badge "TEST · REAL FOLDERS"). `make app` builds a release app, without any badge.

Before you open a pull request, make sure these are clean:

```
gofmt -l .
go vet ./...
GOOS=windows go vet ./...      # the code outside platform packages must stay portable
go test ./...
```

**Windows.** CI runs the tests of the daemon and the app on Windows for every push, with the real rclone and local folders as the cloud, and builds and tries the installer when packaging or the updater changes. Without a Windows PC, push your branch to your fork and read the result there. What to know:

- A test stands in for rclone or another program with the test binary itself (`testutil.SelfAs`, `cmd/cloudferry/fakeprog_test.go`), not with a shell script. `testutil.NeedsShell` is only for tests that are about a shell.
- The slow packages run in parts. `internal/archtest` fails if a package or a part has no Windows job.
- Words that differ on Windows live in `words_windows.go` and `words_other.go`, in the app in `platform.ts`. Two file names must not differ only in capital letters.
- To try the app itself, use a PC or a virtual machine with folders that can be lost.

## Safety rules

- **Never test against a real cloud account.** Tests and scripts use temporary directories, a local folder as the "remote", or a fake rclone. Do not put your own rclone remote names in tests, scripts or docs.
- Do not touch the real `~/.config/cloudferry`, `~/.local/state/cloudferry` or the trash in tests. Use a temporary `HOME` and `XDG_*` directories (see `scripts/selftest.sh`).
- The data-safety rules in [docs/PRD.md](docs/PRD.md) section 4.1 are not negotiable: the delete guard, the local trash, "the older version is kept", the journal, never starting a first sync by itself. A change that weakens one needs a design discussion in an issue first.
- A failure to read a side (network, sign-in, listing) must never be treated as "that side is empty".

## Code layout

Cloud-specific code lives in its provider package, OS-specific code in its platform package, and a test enforces the import rules between the layers. Read [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) first, then [docs/DECISIONS.md](docs/DECISIONS.md) for the why behind the big choices. The daemon API is in [docs/API.md](docs/API.md).

The data-safety code (`internal/engine`, `syncer`, `trash`, `journal`, `watcher`, `provider`) is listed in `.github/CODEOWNERS` and always gets a careful review.

## Branches

| Branch | What it is |
|---|---|
| `main` | Released code only. Every commit on it is a tagged version, and that is what users install. Nobody works on it directly. |
| `dev` | Where development happens (the default branch). It always builds and passes CI, but may hold features that are not released yet. |
| `feat/…`, `fix/…`, `docs/…` | One branch per change, made from `dev`, e.g. `fix/delete-guard-empty-folder`, `feat/cloud-tab-search`. |

## How a change gets in

1. **Issue first** for anything bigger than a small fix: open one (or comment on an existing one) so we agree on the approach before you write code. Anything that touches sync, delete, conflicts or sign-in always starts with an issue.
2. **Fork** the repo on GitHub, and in your fork make a **branch from `dev`** named after what it does.
3. **Pull request** from your branch into **`dev`** (not `main`). The PR title must follow the commit format below (a check enforces it). Put `Fixes #123` in the description to close the issue on merge.
4. CI must pass, and the maintainer reviews. PRs are **squash-merged**: the PR title becomes the one commit on `dev`, so the commits inside your branch can be messy.
5. Your change reaches `main` and users with the next release.

Keep a change small and about one thing. Standard library first; a new dependency needs a one-line reason in the pull request. Add or update tests for what you change: one test per rule or acceptance criterion is enough. Update the docs (`README.md`, `docs/INSTALL.md`, `docs/API.md`, `docs/ARCHITECTURE.md`) when what users or clients see changes.

## Commit messages

CloudFerry uses [Conventional Commits](https://www.conventionalcommits.org). The first line is `type(scope): summary`, lower case, imperative, no full stop:

```
fix(sync): keep the older version when both sides changed in the same second
feat(ui): search box on the Cloud tab
docs(install): Ubuntu steps
feat(api)!: rename /v1/status to /v1/state      <- "!" marks a breaking change
```

| Type | For | In the changelog |
|---|---|---|
| `feat` | something new users or API clients can do | Added |
| `fix` | a bug fix | Fixed |
| `perf` | faster or lighter, same behaviour | Faster |
| `refactor` | code change with no behaviour change | Changed inside |
| `docs` | documentation only | Documentation |
| `test`, `build`, `ci`, `chore` | tests, build/packaging, CI, housekeeping | not listed |

Scopes (optional, pick the closest): `sync`, `engine`, `rclone`, `trash`, `journal`, `watcher`, `daemon`, `api`, `cli`, `ui`, `nautilus`, `packaging`, `install`, `deps`.

After the first line, a blank line and a few lines of *why* if it is not obvious. Footers: `Fixes #123`, and `BREAKING CHANGE: what users must do` for a breaking change.

`make hooks` turns on a local check of the first line (`scripts/hooks/commit-msg`).

## Releases and versions

Versions follow [Semantic Versioning](https://semver.org): a release with only `fix` changes bumps the patch (1.0.1), any `feat` bumps the minor (1.1.0), and a breaking change bumps the major (2.0.0). `CHANGELOG.md` and the GitHub release notes are generated from the commit messages ([git-cliff](https://git-cliff.org), `cliff.toml`), which is why the format matters. The maintainer releases by merging `dev` into `main` and tagging it; see [docs/RELEASE.md](docs/RELEASE.md).

## Reporting problems

Bugs and ideas: open an issue and fill in the template. Security problems: see [SECURITY.md](SECURITY.md), not a public issue. Everyone taking part follows the [Code of Conduct](CODE_OF_CONDUCT.md).

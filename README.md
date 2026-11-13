# CloudFerry

Carries your files between your cloud and your desktop, both ways.

## Status

Early development. Not usable yet.

## Quickstart (v0.1, Linux)

Try it on a throwaway folder first, never on files you cannot lose.

Requirements: Fedora (or another systemd Linux), Go 1.27+, rclone 1.69 or newer with a working iCloud remote.

```
make build                       # produces ./bin/cloudferry
mkdir -p ~/.config/cloudferry
cat > ~/.config/cloudferry/config.toml <<'EOF'
[[pair]]
name        = "test"
local       = "~/CloudFerryTest"
provider    = "icloud"
remote      = "icloud"           # your rclone remote
remote_path = "CloudFerry-Test"  # a folder in iCloud Drive
EOF
./bin/cloudferry link test       # preview, then confirm
./bin/cloudferry run             # in a terminal, or: ./bin/cloudferry service install
./bin/cloudferry status
```

Full walkthrough: [docs/TESTING-v0.1.md](docs/TESTING-v0.1.md). End-to-end tests: `make e2e`.

## Documentation

- Product requirements: [docs/PRD.md](docs/PRD.md)
- Architecture: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)

## Build

Requires Go 1.27 or newer.

```
make build   # produces ./bin/cloudferry
make test
make lint
```

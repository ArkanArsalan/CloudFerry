<!-- Target branch: dev (not main). Title: Conventional Commits, e.g. "fix(sync): keep the older version on a tie". It becomes the commit on dev (squash merge). See CONTRIBUTING.md. -->

## What and why

<!-- A few lines. -->

Fixes #

## Checklist

- [ ] `gofmt -l .` is empty, `go vet ./...` and `GOOS=windows go vet ./...` pass
- [ ] `go test ./...` passes (tests use temporary folders or a fake rclone, never a real cloud account)
- [ ] Tests added or updated for the change
- [ ] Data safety is not weakened (delete guard, trash, journal, "older version kept"), or this PR says why and was discussed first
- [ ] Docs updated if users see a difference (`README.md`, `docs/INSTALL.md`)
- [ ] New dependency (if any) is justified here:

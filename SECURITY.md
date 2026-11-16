# Security policy

## Reporting a vulnerability

Please report security problems **privately**, not in a public issue.

Use GitHub's private reporting: open the repository's **Security** tab, then **Report a vulnerability** (https://github.com/ArkanArsalan/CloudFerry/security/advisories/new). Describe what you found, how to reproduce it and what it could do. Do not include real passwords, session cookies or personal files.

You will get an answer as soon as the maintainer can; this is a small open-source project, so please allow a few days. We will agree on a fix and on when to publish the details.

## What is in scope

- Anything that lets someone read, change or delete a user's files without the user asking: a path escape out of a synced folder, a way to bypass the delete guard or the trash, symlink tricks.
- Leaking secrets: Apple session data, the rclone configuration or its key appearing in logs, notifications, error messages or files readable by other users.
- The local API socket accepting requests from other users.
- Weaknesses in how the encrypted rclone configuration and its keyring entry are handled.
- The install and uninstall scripts and the packaging (wrong permissions, unsafe deletes).

## What is out of scope

- Problems in Apple's services or in rclone itself (report those to Apple or to the rclone project; tell us if CloudFerry can work around them).
- Attacks that need you to already have full control of the user's account or an unlocked session.
- Apple sign-in limits, rate limiting, or Advanced Data Protection not being supported.

## Supported versions

Only the latest release gets security fixes.

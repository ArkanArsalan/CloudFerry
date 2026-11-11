// Package rclone is the generic Provider for any remote configured in rclone. It must not contain provider-specific behaviour such as iCloud authentication, and must not know about sync scheduling or the operating system. It reaches rclone only through the Engine interface and never builds rclone arguments or reads exit codes.
package rclone

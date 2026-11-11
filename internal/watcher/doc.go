// Package watcher recursively watches local directories and emits change records, plus an overflow signal, on a channel. It does not write the journal itself. It knows only the file system and must not know about cloud providers, rclone, sync scheduling or configuration parsing.
package watcher

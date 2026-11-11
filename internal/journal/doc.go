// Package journal keeps the append-only log of local changes that a sync must cover. Entries carry sequence numbers so they are cleared only after a successful sync. It must not know about cloud providers, the sync engine or how changes are detected.
package journal

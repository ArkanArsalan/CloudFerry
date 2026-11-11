// Package status tracks per-file sync state, progress and the conflict registry for reporting to clients. It must not know about the sync engine internals, cloud providers, the CLI or file manager extensions; it only records and serves state.
package status

// Package syncer owns the per-pair state machine, sync units and scheduling, ensuring only one sync runs per pair at a time. It depends on the Engine interface (internal/engine), Journal and Status, never on a concrete engine. It never sees rclone flags, exit codes or log text, and it cannot construct a resync request (invariant I1).
package syncer

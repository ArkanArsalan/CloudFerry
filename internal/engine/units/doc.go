// Package units is the sync-units engine for folder toggles (FR-39, D-040).
// It wraps another engine.Engine. A pair in "whole" mode (the default, no
// state file) is passed through unchanged. A pair in "units" mode is synced as
// a root unit (the files directly in the pair folder) plus one unit per
// switched-on top-level folder, one at a time, each a full run of the inner
// engine with its own work dir and filters file. The unit results are merged
// into one engine.Result whose paths are relative to the pair root.
package units

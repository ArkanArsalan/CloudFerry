package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/history"
)

// reportLinkFailure records a failed first link or switch-on: a WARN in the
// daemon journal and an error entry in the history, both with the first lines
// rclone said. folder is "" for the files directly in the home folder. A nil
// sink does nothing.
func (s *eventSink) reportLinkFailure(pair, folder string, le *units.LinkError) {
	if s == nil || le == nil {
		return
	}
	what := folder
	if what == "" {
		what = "(files in the home folder)"
	}
	outcome := "error"
	if le.Err == nil {
		outcome = le.Result.Outcome.String()
	}
	reason, warning := le.Result.Reason(), "first link failed; no file was deleted"
	if reason == "" && le.Err != nil {
		reason = le.Err.Error()
	}
	// After two equal names the run may have moved files to the trash; the
	// reason is CloudFerry's own message.
	if le.Err == nil && le.Result.Outcome == engine.DuplicateNames {
		reason, warning = le.Result.Message, "first link failed"
	}
	s.log.Warn(warning, "pair", pair, "folder", what, "outcome", outcome,
		"rclone", reason, "log", le.LogFile())
	msg := fmt.Sprintf("switching on %s failed (%s)", what, outcome)
	if reason != "" {
		msg += ": " + reason
	}
	if f := le.LogFile(); f != "" {
		msg += " (rclone's log: " + f + ")"
	}
	s.store(history.Entry{Time: time.Now(), Pair: pair, Kind: history.KindError, Op: "link", Path: folder, Message: msg})
}

// noteLinkFailure reports err if it is a failed link (see reportLinkFailure).
func (b *daemonBackend) noteLinkFailure(pair, folder string, err error) {
	var le *units.LinkError
	if errors.As(err, &le) {
		b.sink.reportLinkFailure(pair, folder, le)
	}
}

// reportCheckFailure records a failed check: a WARN in the daemon journal and
// an error entry in the history, with what rclone said.
func (s *eventSink) reportCheckFailure(pair, folder string, err error) {
	if s == nil || err == nil {
		return
	}
	what := folder
	if what == "" {
		what = "(files in the home folder)"
	}
	s.log.Warn("check failed; nothing was changed", "pair", pair, "folder", what, "rclone", err.Error())
	s.store(history.Entry{Time: time.Now(), Pair: pair, Kind: history.KindError, Op: "check", Path: folder,
		Message: fmt.Sprintf("checking %s failed: %v", what, err)})
}

package filestatus

import "github.com/ArkanArsalan/CloudFerry/internal/journal"

// Journal is a *journal.Journal that keeps a Tracker up to date. It is what
// the syncer gets as its journal.
type Journal struct {
	*journal.Journal
	t *Tracker
}

// Wrap seeds t from the entries still pending in j and returns the wrapper.
func Wrap(j *journal.Journal, t *Tracker) *Journal {
	_, pending := j.Snapshot()
	for _, e := range pending {
		t.noteEntry(e.Seq, e)
	}
	return &Journal{Journal: j, t: t}
}

func (t *Tracker) noteEntry(seq uint64, e journal.Entry) {
	switch e.Op {
	case journal.OpOverflow:
		t.Note(seq, "")
	case journal.OpRename:
		t.Note(seq, e.Path, e.OldPath)
	default:
		t.Note(seq, e.Path)
	}
}

// Append writes the entry and, once it is durable, records it in the Tracker.
func (w *Journal) Append(e journal.Entry) (uint64, error) {
	seq, err := w.Journal.Append(e)
	if err == nil {
		w.t.noteEntry(seq, e)
	}
	return seq, err
}

// Ack acknowledges the entries up to upTo and, if that worked, clears them in the Tracker.
func (w *Journal) Ack(upTo uint64) error {
	err := w.Journal.Ack(upTo)
	if err == nil {
		w.t.Acked(upTo)
	}
	return err
}

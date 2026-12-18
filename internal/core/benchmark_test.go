package core

import (
	"encoding/gob"
	"io"
	"testing"
)

// Include encoding cost because net/rpc writes the snapshot to each client.
func BenchmarkSnapshotPoll(b *testing.B) {
	s := &Session{ID: "sample", Runs: make([]Run, 4000)}
	for i := range s.Runs {
		s.Runs[i].ID = i + 1
		s.Runs[i].Status = Succeeded
		s.Runs[i].Job.Target.Root = "/infra/region/network"
	}
	a := Client{core: &Core{generation: 12}, session: s}
	for _, name := range []string{"full", "unchanged"} {
		b.Run(name, func(b *testing.B) {
			known := Revision{}
			if name == "unchanged" {
				known = Revision{Session: s.ID, Generation: a.core.generation}
			}
			enc := gob.NewEncoder(io.Discard)
			b.ReportAllocs()
			for b.Loop() {
				snapshot, err := a.SnapshotSince("", known)
				if err != nil {
					b.Fatal(err)
				}
				if err = enc.Encode(snapshot); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

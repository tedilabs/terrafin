package tui

import (
	"fmt"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	"github.com/tedilabs/terrafin/internal/project"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func largeSession() *model {
	m := sample()
	m.view = runs
	s := &m.snap.Session
	s.Catalog.Projects = nil
	for i := range 250 {
		name := fmt.Sprintf("regions/zone-%03d", i)
		p := project.Project{Name: name, Path: "/infra/" + name, Kind: "s3"}
		s.Catalog.Projects = append(s.Catalog.Projects, p)
		for _, ws := range []string{"default", "dev", "prod", "stage"} {
			t := tf.Target{Root: p.Path, Workspace: ws, Key: "bucket/" + name + "/" + ws, Backend: "s3"}
			s.Workspaces[p.Path] = append(s.Workspaces[p.Path], t)
			for range 4 {
				id := len(s.Runs) + 1
				job := tf.Job{Action: tf.Plan, Target: t}
				s.Runs = append(s.Runs, core.Run{ID: id, Group: id, Job: job, Action: tf.Plan, Status: core.Clean, Started: m.now.Add(-3 * time.Second), Ended: m.now})
			}
		}
	}
	return m
}

func BenchmarkLargeSession(b *testing.B) {
	m := largeSession()
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		b.Fatal(err)
	}
	defer s.Fini()
	s.SetSize(118, 29)
	for _, filter := range []string{"", "prod"} {
		m.filter = filter
		b.Run("redraw/filter="+filter, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				m.draw(s)
			}
		})
		b.Run("replace/filter="+filter, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				m.setSnapshot(m.snap)
				m.draw(s)
			}
		})
	}
}

func BenchmarkSessionTimeline(b *testing.B) {
	m := largeSession()
	m.timeline = true
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		b.Fatal(err)
	}
	defer s.Fini()
	s.SetSize(118, 29)
	b.ReportAllocs()
	for b.Loop() {
		m.draw(s)
	}
}

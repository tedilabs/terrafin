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

func largeHistory() *model {
	m := sample()
	m.view = runs
	s := &m.snap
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

func BenchmarkLargeHistory(b *testing.B) {
	m := largeHistory()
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

func BenchmarkSharedTimeline(b *testing.B) {
	m := largeHistory()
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

func BenchmarkLargeState(b *testing.B) {
	for _, mode := range []string{"unmarked", "filtered", "marked", "targets"} {
		b.Run(mode, func(b *testing.B) {
			m := stateSample()
			regions := []string{"north", "south", "east", "west"}
			m.state.resources = make([]tf.Resource, 4000)
			for i := range m.state.resources {
				address := fmt.Sprintf(`module.cluster[%q].aws_instance.worker["db-%04d"]`, regions[i%len(regions)], i)
				m.state.resources[i] = tf.Resource{Address: address, Mode: "managed", Tainted: i%257 == 0, Details: "id: local only"}
			}
			m.cursor[stateView] = m.state.resources[len(m.state.resources)/2-1].Address
			switch mode {
			case "filtered":
				m.filter = "west"
			case "marked", "targets":
				press(m, tcell.KeyCtrlA)
			}
			s := tcell.NewSimulationScreen("UTF-8")
			if err := s.Init(); err != nil {
				b.Fatal(err)
			}
			defer s.Fini()
			s.SetSize(118, 29)
			m.draw(s)
			b.ReportAllocs()
			if mode == "targets" {
				for b.Loop() {
					typeText(m, "b")
					m.draw(s)
					press(m, tcell.KeyEsc)
				}
				return
			}
			i := 0
			for b.Loop() {
				typeText(m, []string{"j", "k"}[i%2])
				m.draw(s)
				i++
			}
		})
	}
}

func BenchmarkPlanReview(b *testing.B) {
	m := largeHistory()
	m.view = projects
	var jobs []tf.Job
	for _, p := range m.snap.Catalog.Projects {
		for _, target := range m.snap.Workspaces[p.Path] {
			jobs = append(jobs, tf.Job{Target: target, Action: tf.Plan})
		}
	}
	for _, mode := range []string{"new", "saved"} {
		b.Run(mode, func(b *testing.B) {
			if mode == "saved" {
				for i := range m.snap.Runs {
					r := &m.snap.Runs[i]
					r.Status, r.Expires = core.Pending, m.now.Add(time.Hour)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				m.dialog = nil
				m.plan(jobs, true, true)
			}
		})
	}
}

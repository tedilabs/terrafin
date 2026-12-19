// Package core owns durable sessions and the lifecycle of Terraform runs.
package core

import (
	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/project"
	tf "github.com/tedilabs/terrafin/internal/terraform"
	"time"
)

type Navigation struct {
	View, Project, Workspace string
	Run                      int
	Timeline                 bool `json:",omitempty"`
	RunGroup                 int  `json:",omitempty"`
}

type Session struct {
	ID               string
	Created, Updated time.Time
	All              bool
	Settings         config.Settings
	Catalog          project.Catalog
	Workspaces       map[string][]tf.Target
	Navigation       Navigation
	Runs             []Run
}

type Status string

const (
	Queued      Status = "queued"
	Running     Status = "running"
	Canceling   Status = "canceling"
	Canceled    Status = "canceled"
	Failed      Status = "failed"
	Succeeded   Status = "succeeded"
	Clean       Status = "clean"
	Pending     Status = "review"
	Used        Status = "used"
	Expired     Status = "expired"
	Stale       Status = "stale"
	Interrupted Status = "interrupted"
)

func (s Status) Active() bool { return s == Queued || s == Running || s == Canceling }

type Run struct {
	ID, Group, Parent                  int
	Request                            string
	Job                                tf.Job
	Action                             tf.Action
	Status                             Status
	Submitted, Started, Ended, Expires time.Time
	Counts                             tf.Counts
	StateCache                         string `json:",omitempty"`
	Result, Backup, Recovery           string
	Unresolved, Commit                 bool
	ReloadInputs                       bool   `json:",omitempty"`
	LockID                             string `json:",omitempty"`
}

func (s *Session) Run(id int) *Run {
	if id <= 0 || id > len(s.Runs) {
		return nil
	}
	return &s.Runs[id-1]
}

type Event struct {
	Sequence int64
	Run      int
	Time     time.Time
	Line     string
}

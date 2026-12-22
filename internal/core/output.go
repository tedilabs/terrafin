package core

import (
	"container/list"
	"errors"
	"slices"
	"sync"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

// Command output may contain secrets. It is read only on request and never
// attached to Run, a snapshot, an event or a durable approval record.
type Output struct {
	Skipped int64 // number of lines evicted from the beginning of this run
	Lines   []tf.OutputLine
}

type outputWindow struct {
	Output
	size   int
	recent *list.Element
}

// Separate this lock from the scheduler and SQLite. A provisioner can
// write many lines between two resource events.
type outputCache struct {
	mu     sync.Mutex
	runs   map[int]*outputWindow
	recent list.List
	size   int
}

// Include a per-line allowance so empty lines also consume the budget.
func outputSize(line tf.OutputLine) int { return len(line.Text) + 64 }

func (c *outputCache) add(id int, line tf.OutputLine) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.runs == nil {
		c.runs = make(map[int]*outputWindow)
	}
	b := c.runs[id]
	if b == nil {
		b = &outputWindow{}
		c.runs[id] = b
	}
	if b.recent == nil {
		b.recent = c.recent.PushBack(b)
	} else {
		c.recent.MoveToBack(b.recent)
	}
	c.size -= b.size
	b.Lines = append(b.Lines, line)
	b.size += outputSize(line)
	for b.size > 4<<20 {
		b.size -= outputSize(b.Lines[0])
		b.Lines[0] = tf.OutputLine{}
		b.Lines = b.Lines[1:]
		b.Skipped++
	}
	c.size += b.size
	for c.size > 64<<20 {
		// Preserve the offset in case this run produces more output.
		old := c.recent.Front().Value.(*outputWindow)
		c.release(old)
	}
}

func (c *outputCache) release(b *outputWindow) {
	c.size -= b.size
	c.recent.Remove(b.recent)
	b.Skipped += int64(len(b.Lines))
	b.size, b.Lines, b.recent = 0, nil, nil
}

func (c *outputCache) remove(id int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if b := c.runs[id]; b != nil && b.recent != nil {
		c.release(b)
	}
	delete(c.runs, id)
}

func (c *outputCache) read(id int, after int64) Output {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.runs[id]
	if b == nil {
		return Output{}
	}
	start := min(max(after, b.Skipped)-b.Skipped, int64(len(b.Lines)))
	return Output{Skipped: b.Skipped, Lines: slices.Clone(b.Lines[start:])}
}

func (a *Client) Output(id int, after int64) (Output, error) {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.scope == nil {
		return Output{}, errors.New("start a terminal first")
	}
	if c.run(id) == nil {
		return Output{}, errors.New("run no longer available")
	}
	return c.output.read(id, after), nil
}

package core

import (
	"compress/gzip"
	"container/list"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

const (
	outputBlockSize   = 64 << 10
	outputPageSize    = 256 << 10
	outputMemoryLimit = 4 << 20
	outputAge         = 24 * time.Hour
)

// Output is returned only on explicit request. Neither the lines nor their
// decrypted contents belong in a snapshot, event or approval record.
type Output struct {
	Skipped                      int64 // absolute line index of the page, or a gap before a live delta
	Lines                        []tf.OutputLine
	Before, Next                 int64 // file offsets for the adjacent pages, zero at either end
	Encrypted, Saving, PagedDiff bool
	Problem                      string
}

// The zero value reads the tail. Forward from offset zero reads the start.
type OutputPage struct {
	Offset       int64
	Forward, Raw bool
}

type outputWindow struct {
	id                      int
	ended                   time.Time
	stored, diff            int64
	memoryOnly, interrupted bool
	first                   int64
	lines                   []tf.OutputLine
	size                    int
	recent                  *list.Element
}

// Keep the scheduler lock out of keyring, compression and file operations.
type outputCache struct {
	mu     sync.Mutex
	runs   map[int]*outputWindow
	recent list.List
	size   int

	dir         string
	slot        keySlot
	ready       chan struct{}
	key         cacheKey
	seals       int
	zip         *gzip.Writer
	used, limit int64
}

// Ask the OS once, only on first use. Terraform can keep writing while the
// user responds to an unlock prompt. Hold at most the memory fallback then.
func (c *outputCache) unlock() {
	if c.slot.keys == nil || c.ready != nil {
		return
	}
	c.ready = make(chan struct{})
	create := c.used == 0
	go func() {
		key := c.slot.key(context.Background(), create)
		c.mu.Lock()
		defer c.mu.Unlock()
		defer close(c.ready)
		c.key = key
		if key.aead != nil {
			for _, b := range c.runs {
				if b.size != 0 {
					c.flush(b, !b.ended.IsZero())
				}
			}
		}
	}()
}

func (c *outputCache) waitKey() {
	c.mu.Lock()
	ready := c.ready
	c.mu.Unlock()
	if ready != nil {
		<-ready
	}
}

func (c *outputCache) close() {
	c.waitKey()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.key = cacheKey{}
	c.zip = nil
	c.runs = nil
	c.recent.Init()
}

// Include a per-line allowance so empty lines also consume the budget.
func outputSize(line tf.OutputLine) int { return len(line.Text) + 64 }

func (c *outputCache) add(id int, line tf.OutputLine) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unlock()
	if c.runs == nil {
		c.runs = make(map[int]*outputWindow)
	}
	b := c.runs[id]
	if b == nil {
		b = &outputWindow{id: id}
		c.runs[id] = b
	}
	if b.recent == nil {
		b.recent = c.recent.PushBack(b)
	} else {
		c.recent.MoveToBack(b.recent)
	}
	b.lines = append(b.lines, line)
	size := outputSize(line)
	b.size += size
	c.size += size
	if b.size >= outputBlockSize {
		c.flush(b, false)
	}
	// Keep a single long line intact. The Terraform reader caps it at 1 MiB.
	for b.size > outputPageSize && len(b.lines) > 1 {
		c.consume(b, 1, outputSize(b.lines[0]))
	}
	for c.size > outputMemoryLimit {
		old := c.recent.Front().Value.(*outputWindow)
		c.flush(old, true)
		if old.size != 0 {
			c.consume(old, len(old.lines), old.size)
		}
	}
}

func (c *outputCache) consume(b *outputWindow, n, size int) {
	c.size -= size
	b.size -= size
	b.first += int64(n)
	clear(b.lines[:n])
	b.lines = b.lines[n:]
	if len(b.lines) == 0 {
		b.lines = nil
		c.recent.Remove(b.recent)
		b.recent = nil
	}
}

func (c *outputCache) flush(b *outputWindow, force bool) {
	if b.memoryOnly || c.key.aead == nil {
		return
	}
	// A live run can already have flushed its last line. Seal an empty
	// final block in that case so a truncated file never looks complete.
	for b.size >= outputBlockSize || force && (b.size > 0 || b.stored > 0) {
		n, size := 0, 0
		for _, line := range b.lines {
			if n > 0 && size+outputSize(line) > outputBlockSize {
				break
			}
			size += outputSize(line)
			n++
		}
		last := n == len(b.lines)
		// The saved diff follows the command stream. Remember the first
		// diff-only block so Raw can seek past arbitrarily large diffs.
		if b.diff == 0 && n > 0 && b.lines[0].Command == "show" {
			b.diff = b.stored
		}
		block := outputBlock{First: b.first, Lines: b.lines[:n], Final: last && !b.ended.IsZero(), Diff: b.diff}
		if err := c.appendBlock(b, block); err != nil {
			// Never let a damaged cache or an unavailable disk fail a run.
			b.memoryOnly = true
			c.dropFile(b)
			return
		}
		if n > 0 {
			c.consume(b, n, size)
		}
		if last {
			return
		}
	}
}

func (c *outputCache) finish(id int, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if b := c.runs[id]; b != nil {
		b.ended = now
		c.flush(b, true)
	}
}

func (c *outputCache) remove(id int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if b := c.runs[id]; b != nil {
		c.forget(b)
	}
}

func (c *outputCache) expire(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, b := range c.runs {
		if !b.ended.IsZero() && now.Sub(b.ended) >= outputAge {
			c.forget(b)
		}
	}
}

func (c *outputCache) forget(b *outputWindow) bool {
	if b.size > 0 {
		c.consume(b, len(b.lines), b.size)
	}
	removed := c.dropFile(b)
	delete(c.runs, b.id)
	return removed
}

func (c *outputCache) page(id int, after int64, p OutputPage) Output {
	c.mu.Lock()
	if b := c.runs[id]; b != nil && b.stored > 0 && c.key.aead == nil {
		c.unlock()
		c.mu.Unlock()
		c.waitKey()
		c.mu.Lock()
	}
	defer c.mu.Unlock()
	b := c.runs[id]
	if b == nil {
		return Output{}
	}
	if b.stored > 0 && c.key.aead == nil {
		return Output{Problem: "Encrypted output unavailable · check OS keyring access"}
	}
	encrypted := c.key.aead != nil && !b.memoryOnly
	var out Output
	if encrypted && b.stored > 0 && (p.Forward || p.Offset != 0 || after == 0 || after < b.first || !b.ended.IsZero()) {
		var err error
		out, err = c.readPage(b, p, after)
		if err != nil {
			return Output{Problem: "Cannot verify encrypted output · file damaged or no longer available"}
		}
	} else {
		out = Output{Skipped: b.first, Lines: slices.Clone(b.lines)}
	}
	if after > 0 && after >= out.Skipped {
		n := min(after-out.Skipped, int64(len(out.Lines)))
		out.Lines = out.Lines[n:]
		if encrypted {
			out.Skipped = 0
			out.Before = 0
		}
	}
	out.Encrypted = encrypted
	if !encrypted && c.ready != nil {
		select {
		case <-c.ready:
		default:
			out.Saving = true
		}
	}
	out.PagedDiff = encrypted && b.diff != 0
	return out
}

func (a *Client) Output(id int, after int64, page OutputPage) (Output, error) {
	c := a.core
	c.mu.Lock()
	started, found := a.scope != nil, c.run(id) != nil
	c.mu.Unlock()
	if !started {
		return Output{}, errors.New("start a terminal first")
	}
	if !found {
		return Output{}, errors.New("run no longer available")
	}
	return c.output.page(id, after, page), nil
}

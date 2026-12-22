package core

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

const (
	outputKeyService = "io.tedilabs.terrafin.output"
	outputDiskLimit  = 256 << 20
	// A single long line may exceed the normal block size.
	maxOutputBlock = 2 << 20
)

var errOutputFile = errors.New("output file unavailable")

func (c *outputCache) path(id int) string {
	return filepath.Join(c.dir, fmt.Sprintf("run-%d.tfo", id))
}

// Recover just the file sizes and expiry times. Opening a terminal must
// neither decrypt output nor require a working desktop keyring.
func (c *outputCache) open(dir string, db *sql.DB, keys *keyStore, runs []Run) {
	c.dir = filepath.Join(dir, "output")
	c.limit = outputDiskLimit
	c.runs = make(map[int]*outputWindow)
	if keys == nil {
		if checkOwner(c.dir, os.ModeDir|0700) != nil {
			return
		}
	} else if PrivateDir(c.dir) != nil {
		return
	}
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		id, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(e.Name(), "run-"), ".tfo"))
		if err != nil || id <= 0 || filepath.Base(c.path(id)) != e.Name() || checkOwner(c.path(id), 0600) != nil {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		r := findRun(runs, id)
		if r == nil || info.Size() == 0 {
			_ = os.Remove(c.path(id))
			continue
		}
		c.runs[id] = &outputWindow{id: id, stored: info.Size(), ended: r.Ended, interrupted: r.Status == Interrupted}
		c.used += info.Size()
	}
	c.expire(time.Now())
	c.makeRoom(0, nil)
	if keys != nil {
		slot, err := newKeySlot(db, outputKeyService, keys)
		if err == nil {
			c.slot = slot
		}
	}
}

func (c *outputCache) dropFile(b *outputWindow) bool {
	if b.stored == 0 {
		return true
	}
	if checkOwner(c.dir, os.ModeDir|0700) != nil {
		return false
	}
	path := c.path(b.id)
	if err := checkOwner(path, 0600); err == nil {
		if os.Remove(path) != nil {
			return false
		}
	} else if !os.IsNotExist(err) {
		return false
	}
	c.used -= b.stored
	b.stored = 0
	return true
}

func (c *outputCache) makeRoom(n int64, writing *outputWindow) bool {
	for c.used+n > c.limit {
		var oldest *outputWindow
		for _, b := range c.runs {
			if b == writing || b.stored == 0 || b.ended.IsZero() {
				continue
			}
			if oldest == nil || b.ended.Before(oldest.ended) {
				oldest = b
			}
		}
		if oldest == nil || !c.forget(oldest) {
			return false
		}
	}
	return true
}

// Repeated lengths allow bounded reads in either direction. The enclosing
// run and physical offset are bound to every independently sealed block.
type outputBlock struct {
	First, Diff int64
	Lines       []tf.OutputLine
	Final       bool
}

func (c *outputCache) aad(id int, offset int64) []byte {
	return []byte(fmt.Sprintf("terrafin/output/v1/%s/%d/%d", c.key.id, id, offset))
}

func (c *outputCache) appendBlock(b *outputWindow, block outputBlock) error {
	if err := checkOwner(c.dir, os.ModeDir|0700); err != nil {
		return err
	}
	var buf bytes.Buffer
	if c.zip == nil {
		c.zip = gzip.NewWriter(&buf)
	} else {
		c.zip.Reset(&buf)
	}
	if err := gob.NewEncoder(c.zip).Encode(block); err != nil {
		return err
	}
	if err := c.zip.Close(); err != nil {
		return err
	}
	defer clear(buf.Bytes())
	if c.seals == 0 {
		// Amortize the durable counter update across blocks.
		if !c.slot.reserve(context.Background(), c.key.id, 256) {
			return errOutputFile
		}
		c.seals = 256
	}
	c.seals--
	size := buf.Len() + c.key.aead.Overhead()
	if size > maxOutputBlock || !c.makeRoom(int64(size+8), b) {
		return errOutputFile
	}
	frame := make([]byte, 4, size+8)
	binary.LittleEndian.PutUint32(frame, uint32(size))
	frame = c.key.aead.Seal(frame, nil, buf.Bytes(), c.aad(b.id, b.stored))
	frame = append(frame, frame[:4]...)
	path := c.path(b.id)
	flags := os.O_WRONLY | os.O_APPEND | syscall.O_NOFOLLOW
	if b.stored == 0 {
		flags |= os.O_CREATE | os.O_EXCL
	} else if err := checkOwner(path, 0600); err != nil {
		return err
	}
	f, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err == nil && info.Size() != b.stored {
		err = errOutputFile
	}
	if err == nil {
		var n int
		n, err = f.Write(frame)
		b.stored += int64(n)
		c.used += int64(n)
	}
	return errors.Join(err, f.Close())
}

func (c *outputCache) readBlock(f *os.File, b *outputWindow, pos int64, forward bool) (outputBlock, int64, error) {
	var block outputBlock
	at := pos
	if !forward {
		at -= 4
	}
	var header [4]byte
	if _, err := f.ReadAt(header[:], at); err != nil {
		return block, 0, err
	}
	n := int64(binary.LittleEndian.Uint32(header[:]))
	start := pos
	if !forward {
		start -= n + 8
	}
	end := start + n + 8
	if n > maxOutputBlock || n < int64(c.key.aead.Overhead()) || start < 0 || end > b.stored {
		return block, 0, errOutputFile
	}
	data := make([]byte, n+8)
	if _, err := f.ReadAt(data, start); err != nil {
		return block, 0, err
	}
	if !bytes.Equal(data[:4], header[:]) || !bytes.Equal(data[n+4:], header[:]) {
		return block, 0, errOutputFile
	}
	plain, err := c.key.aead.Open(nil, nil, data[4:n+4], c.aad(b.id, start))
	if err != nil {
		return block, 0, err
	}
	defer clear(plain)
	zip, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return block, 0, err
	}
	defer zip.Close()
	if err := gob.NewDecoder(io.LimitReader(zip, maxOutputBlock)).Decode(&block); err != nil {
		return block, 0, err
	}
	// A hard stop can leave a valid prefix without the final block.
	atEnd := end == b.stored && !b.ended.IsZero()
	if block.Final && !atEnd {
		return block, 0, errOutputFile
	}
	if !block.Final && (len(block.Lines) == 0 || atEnd && !b.interrupted) {
		return block, 0, errOutputFile
	}
	if forward {
		return block, end, nil
	}
	return block, start, nil
}

func (c *outputCache) readPage(b *outputWindow, p OutputPage, after int64) (Output, error) {
	var out Output
	if err := checkOwner(c.dir, os.ModeDir|0700); err != nil {
		return out, err
	}
	path := c.path(b.id)
	if err := checkOwner(path, 0600); err != nil {
		return out, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return out, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() != b.stored || p.Offset < 0 || p.Offset > b.stored {
		return out, errOutputFile
	}

	pos := p.Offset
	size := 0
	end := b.stored
	if (p.Forward || p.Raw) && !b.ended.IsZero() {
		last, start, err := c.readBlock(f, b, end, false)
		if err != nil {
			return out, err
		}
		b.diff = last.Diff
		if len(last.Lines) == 0 {
			end = start
		}
	}
	if p.Raw && b.diff > 0 {
		end = b.diff
	}
	if pos > end {
		return out, errOutputFile
	}
	if p.Forward {
		out.Before = pos
	} else if pos > 0 {
		out.Next = pos
	} else {
		pos = end
		out.Skipped = b.first
		out.Lines = slices.Clone(b.lines)
		size = b.size
	}
	for size < outputPageSize && (p.Forward && pos < end || !p.Forward && pos > 0) {
		block, next, err := c.readBlock(f, b, pos, p.Forward)
		if err != nil {
			return out, err
		}
		if block.Diff > 0 {
			b.diff = block.Diff
		}
		for _, line := range block.Lines {
			size += outputSize(line)
		}
		pos = next
		if p.Forward {
			if len(out.Lines) == 0 {
				out.Skipped = block.First
			}
			out.Lines = append(out.Lines, block.Lines...)
		} else {
			out.Skipped = block.First
			out.Lines = append(block.Lines, out.Lines...)
			if block.First <= after {
				break
			}
		}
	}
	if p.Forward {
		if pos < end {
			out.Next = pos
		} else {
			if len(out.Lines) == 0 {
				out.Skipped = b.first
			}
			out.Lines = append(out.Lines, b.lines...)
		}
	} else {
		out.Before = pos
	}
	return out, nil
}

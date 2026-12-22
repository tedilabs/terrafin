package core

import (
	"strings"
	"testing"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func (c *outputCache) read(id int, after int64) Output {
	return c.page(id, after, OutputPage{})
}

func TestOutputRetention(t *testing.T) {
	var cache outputCache
	add := func(id int, text string) {
		cache.add(id, tf.OutputLine{Command: "plan", Text: text})
	}
	add(1, "first")
	add(2, "other")
	add(1, "second")
	tail := cache.read(1, 1)
	if len(tail.Lines) != 1 || tail.Lines[0].Text != "second" || tail.Skipped != 0 {
		t.Fatal(tail)
	}
	tail.Lines[0].Text = "overwrite"
	if cache.read(1, 1).Lines[0].Text != "second" || len(cache.read(1, 2).Lines) != 0 {
		t.Fatal("read alias or repeated data")
	}
	large := strings.Repeat("x", 1<<20)
	for range 5 {
		add(1, large)
	}
	first := cache.read(1, 0)
	if first.Skipped < 3 || first.Skipped+int64(len(first.Lines)) != 7 {
		t.Fatal(first.Skipped, len(first.Lines))
	}
	add(1, "final")
	if last := cache.read(1, 7); len(last.Lines) != 1 || last.Lines[0].Text != "final" {
		t.Fatal("missed final line after trimming")
	}
	for id := 3; id < 90; id++ {
		add(id, large)
	}
	if len(cache.read(2, 0).Lines) != 0 || len(cache.read(89, 0).Lines) != 1 {
		t.Fatal("did not evict oldest inactive output first")
	}
	add(2, "resumed")
	if got := cache.read(2, 1); got.Skipped != 1 || len(got.Lines) != 1 || got.Lines[0].Text != "resumed" {
		t.Fatal("lost offset after eviction")
	}
	cache.remove(2)
	if got := cache.read(2, 0); len(got.Lines) != 0 || got.Skipped != 0 {
		t.Fatal("output outlived run")
	}
}

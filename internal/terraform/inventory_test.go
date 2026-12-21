package terraform

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const stateExample = `{"version":4,"serial":0,"lineage":"first","outputs":{"value":"OUTPUT_SECRET"},"resources":[
{"mode":"managed","module":"module.child[\"east\"]","type":"example","name":"app","instances":[{"index_key":0,"attributes":{"password":"ATTR_SECRET"}},{"index_key":0,"deposed":"deadbeef"},{"index_key":2}]},
{"mode":"managed","type":"example","name":"named","instances":[{"index_key":"a\"b"},{"index_key":"${dollar}"}]},
{"mode":"data","type":"example","name":"lookup","instances":[{}]}]}`

func TestStateInventory(t *testing.T) {
	idx, err := ParseInventory([]byte(stateExample))
	if err != nil {
		t.Fatal(err)
	}
	if idx.Managed != 4 || len(idx.Resources) != 5 || idx.Serial != 0 || idx.Lineage != "first" || len(idx.Hash) != 64 {
		t.Fatalf("%+v", idx)
	}
	for i, addr := range []string{`module.child["east"].example.app[0]`, `module.child["east"].example.app[2]`, `example.named["a\"b"]`, `example.named["$${dollar}"]`, "data.example.lookup"} {
		if idx.Resources[i].Address != addr || idx.Resources[i].Type != "example" {
			t.Errorf("%d: %#v", i, idx.Resources[i])
		}
	}
	b, _ := json.Marshal(idx)
	if strings.Contains(string(b), "SECRET") {
		t.Fatal("state inventory includes attribute or output")
	}
	for _, bad := range []string{`{}`, `{"version":4}`, `{"version":4,"serial":0,"lineage":"","resources":[]}`, strings.Replace(stateExample, `"index_key":0`, `"index_key":false`, 1), strings.Replace(stateExample, `"version":4`, `"version":5`, 1), stateExample + "x"} {
		if _, err := ParseInventory([]byte(bad)); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("bad state accepted or leaked: %v", err)
		}
	}
}

func TestLocalSourceChecksFileIdentityAndStableRead(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "terraform.tfstate")
	target := Target{Backend: "local", Key: "local:" + file, Location: file}
	probe := func() StateSource {
		s, err := (&Discovery{}).StateSource(ctx, target)
		if err != nil || s.Key != target.Key {
			t.Fatalf("%+v %v", s, err)
		}
		return s
	}
	if !probe().Empty {
		t.Fatal("missing file must be distinguishable from serial 0")
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(file, stateExample)
	s := probe()
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if s.Empty || s.Version == "" || s.Version != probe().Version {
		t.Fatalf("%+v", s)
	}
	inv, err := s.Read(ctx)
	if err != nil || inv.Managed != 4 {
		t.Fatalf("%+v %v", inv, err)
	}
	write(file+".new", strings.Replace(stateExample, "first", "other", 1))
	if err := os.Chtimes(file+".new", st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file+".new", file); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(ctx); err == nil {
		t.Fatal("read changed underfoot")
	}
	next := probe()
	changed, err := next.Read(ctx)
	if err != nil || next.Version == s.Version || inv.Hash == changed.Hash || changed.Serial != inv.Serial {
		t.Fatalf("%+v %v", changed, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := next.Read(canceled); err == nil {
		t.Fatal("read after cancellation")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Discovery{}).StateSource(ctx, target); err == nil {
		t.Fatal("non-regular file accepted")
	}
}

func TestLocalPlanStateDigest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "terraform.tfstate")
	absent, err := localStateHash(path)
	if err != nil || absent == "" {
		t.Fatal("new workspace", err)
	}
	write(t, dir, "terraform.tfstate", "")
	if empty, err := localStateHash(path); err != nil || empty != absent {
		t.Fatal("empty lock file", err)
	}
	write(t, dir, "terraform.tfstate", stateExample)
	first, err := localStateHash(path)
	if err != nil || first == absent {
		t.Fatal("populated workspace", err)
	}
	write(t, dir, "terraform.tfstate", strings.ReplaceAll(stateExample, "ATTR_SECRET", "ATTR_EDITED"))
	if changed, err := localStateHash(path); err != nil || first == changed {
		t.Fatal("equal size and serial masked a change", err)
	}
	link := path + ".link"
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{dir, link} {
		if _, err := localStateHash(bad); err == nil {
			t.Fatal("read non-regular state path")
		}
	}
}

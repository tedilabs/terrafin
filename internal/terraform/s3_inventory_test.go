package terraform

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

// Exercise the same isolated subprocess boundary as the packaged binary.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == S3InventoryCommand {
		if RunS3Inventory(os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestS3InventoryConditionalReads(t *testing.T) {
	r, root := cli(t)
	var mu sync.Mutex
	version, tag := "v1", `"opaque-5"`
	var heads, bodies int
	deny := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if req.URL.Path != "/test-bucket/prefix/dev/network.tfstate" || !strings.Contains(req.Header.Get("Authorization"), "Credential=terminalA/") {
			t.Errorf("wrong target or credentials %s", req.URL.Path)
			w.WriteHeader(403)
			return
		}
		if deny {
			w.WriteHeader(403)
			return
		}
		w.Header().Set("ETag", tag)
		w.Header().Set("x-amz-version-id", version)
		w.Header().Set("Content-Length", fmt.Sprint(len(stateExample)))
		switch req.Method {
		case "HEAD":
			heads++
		case "GET":
			bodies++
			if req.Header.Get("If-Match") != tag {
				w.WriteHeader(412)
				return
			}
			_, _ = io.WriteString(w, stateExample)
		default:
			t.Errorf("unexpected write %s", req.Method)
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	write(t, root, "backend.tf", fmt.Sprintf(`terraform {
 backend "s3" {
    region = "us-east-1"
    bucket = "test-bucket"
    workspace_key_prefix = "prefix"
    key = "network.tfstate"
    use_path_style = true
    use_lockfile = true
    endpoints = {s3 = %q}
    skip_metadata_api_check = true
 }
}`, srv.URL))
	r.Env = append(r.Env, "AWS_ACCESS_KEY_ID=terminalA", "AWS_SECRET_ACCESS_KEY=NEVER_DISPLAY", "AWS_EC2_METADATA_DISABLED=true", "GORACE=atexit_sleep_ms=0")
	ctx := t.Context()
	d := &Discovery{Runner: r}
	if err := d.setup(ctx, root); err != nil {
		t.Fatal(err)
	}
	target, err := targetFor(root, d.conf, "dev")
	if err != nil {
		t.Fatal(err)
	}
	probe := func() StateSource {
		t.Helper()
		s, e := d.StateSource(ctx, target)
		if e != nil || s.Empty || s.Version == "" || s.Key == "" || strings.Contains(s.Key+s.Version, "NEVER_DISPLAY") {
			t.Fatalf("bad source: %+v %v", s, e)
		}
		return s
	}
	a := probe()
	if inv, e := a.Read(ctx); e != nil || inv.Managed != 4 {
		t.Fatalf("%+v %v", inv, e)
	}
	b := probe()
	if a.Key != b.Key || a.Version != b.Version {
		t.Fatal("unchanged object missed cache")
	}
	mu.Lock()
	if heads != 2 || bodies != 1 {
		t.Errorf("%d heads %d downloads", heads, bodies)
	}
	version = "v2"
	mu.Unlock()
	next := probe()
	if next.Version == b.Version {
		t.Fatal("updated version reused")
	}
	if _, e := b.Read(ctx); e == nil {
		t.Fatal("changed version during read")
	}
	mu.Lock()
	tag = `"other-5"`
	mu.Unlock()
	if next.Version == probe().Version {
		t.Fatal("updated ETag reused")
	}
	if _, e := next.Read(ctx); e == nil {
		t.Fatal("changed ETag during read")
	}
	mu.Lock()
	deny = true
	mu.Unlock()
	if _, e := d.StateSource(ctx, target); e == nil || strings.Contains(e.Error(), "NEVER_DISPLAY") {
		t.Fatal("denied object read accepted")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := d.StateSource(canceled, target); e == nil {
		t.Fatal("read after cancellation")
	}
}

func TestS3InventoryEmptyAndBackendIsolation(t *testing.T) {
	var keys []string
	for range 2 {
		r, root, bucket := s3Runner(t)
		r.Env = append(r.Env, "GORACE=atexit_sleep_ms=0")
		d := &Discovery{Runner: r}
		ts, err := d.List(t.Context(), root)
		if err != nil || len(ts) == 0 {
			t.Fatal(err)
		}
		src, err := d.StateSource(t.Context(), ts[0])
		if err != nil || !src.Empty {
			t.Fatalf("%+v %v", src, err)
		}
		keys = append(keys, src.Key)
		bucket.Lock()
		if len(bucket.writes) > 0 {
			t.Errorf("unexpected write: %v", bucket.writes)
		}
		bucket.Unlock()
	}
	if keys[0] == keys[1] {
		t.Fatal("two endpoints shared a cache identity")
	}
}

func TestS3InventoryPagination(t *testing.T) {
	r, root := cli(t)
	r.Env = append(r.Env, "AWS_ACCESS_KEY_ID=fake", "AWS_SECRET_ACCESS_KEY=fake", "AWS_EC2_METADATA_DISABLED=true", "GORACE=atexit_sleep_ms=0")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		q := req.URL.Query()
		if q.Get("list-type") != "2" || q.Get("prefix") != "" || req.Method != "GET" {
			t.Error(req.Method, req.URL.Path)
		}
		if q.Get("continuation-token") == "" {
			_, _ = io.WriteString(w, "<ListBucketResult><Contents><Key>prod/net/a</Key></Contents><IsTruncated>true</IsTruncated><NextContinuationToken>page2</NextContinuationToken></ListBucketResult>")
			return
		}
		if q.Get("continuation-token") != "page2" {
			t.Error("wrong page")
		}
		_, _ = io.WriteString(w, "<ListBucketResult><Contents><Key>net/a</Key></Contents><Contents><Key>dev/net/a</Key></Contents><Contents><Key>bad/net/b</Key></Contents><IsTruncated>false</IsTruncated></ListBucketResult>")
	}))
	defer srv.Close()
	write(t, root, "backend.tf", fmt.Sprintf(`terraform {
 backend "s3" {
    region="us-east-1"
    bucket="test-bucket"
    key="net/a"
    workspace_key_prefix=""
    use_lockfile=true
    use_path_style=true
    endpoints = { s3 = %q }
 }
}`, srv.URL))
	ts, err := r.List(t.Context(), root)
	if err != nil || len(ts) != 3 || ts[0].Workspace != "default" || ts[1].Workspace != "dev" || ts[2].Workspace != "prod" {
		t.Fatalf("incomplete list: %+v %v", ts, err)
	}
}

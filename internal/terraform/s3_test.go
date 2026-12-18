package terraform

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type objects struct {
	sync.Mutex
	data map[string][]byte
}

func (s *objects) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Lock()
	defer s.Unlock()
	k := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/test-bucket"), "/")
	w.Header().Set("ETag", `"0123456789abcdef0123456789abcdef"`)
	if k == "" && r.Method == "GET" {
		var body strings.Builder
		for name, b := range s.data {
			if strings.HasPrefix(name, r.URL.Query().Get("prefix")) {
				fmt.Fprintf(&body, "<Contents><Key>%s</Key><Size>%d</Size></Contents>", name, len(b))
			}
		}
		fmt.Fprintf(w, "<ListBucketResult><Name>test-bucket</Name><IsTruncated>false</IsTruncated>%s</ListBucketResult>", body.String())
		return
	}
	b, exists := s.data[k]
	switch r.Method {
	case "GET", "HEAD":
		if !exists {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		if r.Method == "GET" {
			_, _ = w.Write(b)
		}
	case "PUT":
		if r.Header.Get("If-None-Match") == "*" && exists {
			w.WriteHeader(412)
			return
		}
		s.data[k], _ = io.ReadAll(r.Body)
	case "DELETE":
		delete(s.data, k)
		w.WriteHeader(204)
	default:
		w.WriteHeader(400)
	}
}

func (s *objects) lock(key, id string) {
	s.Lock()
	defer s.Unlock()
	s.data[key], _ = json.Marshal(map[string]any{"ID": id, "Who": "operator", "Operation": "OperationTypeApply", "Created": time.Now(), "Path": key, "Version": "1.16.3"})
}

func TestRemoteUnlock(t *testing.T) {
	r, root := cli(t)
	// A remote fixture must start without the local CLI workspace metadata.
	if err := os.RemoveAll(root + "/terraform.tfstate.d"); err != nil {
		t.Fatal(err)
	}
	s := &objects{data: map[string][]byte{}}
	server := httptest.NewServer(s)
	defer server.Close()
	r.Env = append(r.Env, "AWS_ACCESS_KEY_ID=fake", "AWS_SECRET_ACCESS_KEY=fake", "AWS_EC2_METADATA_DISABLED=true")
	write(t, root, "backend.tf", fmt.Sprintf(`terraform {
 backend "s3" {
  bucket = "test-bucket"
  key = "network.tfstate"
  region = "us-east-1"
  use_lockfile = true
  endpoints = { s3 = %q }
  skip_credentials_validation = true
  skip_region_validation = true
  skip_requesting_account_id = true
  skip_metadata_api_check = true
  skip_s3_checksum = true
  use_path_style = true
 }
}`, server.URL))
	ctx := context.Background()
	log := func(s string) { t.Log(s) }
	targets, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	target := targets[0]
	o, err := r.Prepare(ctx, Job{Action: Plan, Target: target}, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Commit(ctx, o.Review, "", log); err != nil {
		t.Fatal(err)
	}
	key := "network.tfstate.tflock"
	const old = "00000000-0000-4000-8000-000000000001"
	const updated = "00000000-0000-4000-8000-000000000002"
	s.lock(key, old)
	s.lock("other.tflock", updated)
	j := Job{Action: Unlock, Target: target, Destination: old}
	o, err = r.Prepare(ctx, j, log)
	if err != nil {
		t.Fatal(err)
	}
	if o.Review.Challenge == "" {
		t.Fatal("missing acknowledgement")
	}
	if _, err = r.Commit(ctx, o.Review, "", log); err == nil {
		t.Fatal("empty confirmation")
	}
	s.lock(key, updated)
	if _, err = r.Commit(ctx, o.Review, o.Review.Challenge, log); err == nil {
		t.Fatal("changed lock released")
	}
	j.Destination = updated
	o, err = r.Prepare(ctx, j, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Commit(ctx, o.Review, o.Review.Challenge, log); err != nil {
		t.Fatal(err)
	}
	s.Lock()
	defer s.Unlock()
	if s.data[key] != nil || s.data["other.tflock"] == nil || s.data["network.tfstate"] == nil {
		t.Fatal("wrong object removed")
	}
}

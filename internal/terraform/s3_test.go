package terraform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type objects struct {
	sync.Mutex
	data      map[string][]byte
	writes    []string
	downloads []string
	fail      bool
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
		_, _ = fmt.Fprintf(w, "<ListBucketResult><Name>test-bucket</Name><IsTruncated>false</IsTruncated>%s</ListBucketResult>", body.String())
		return
	}
	b, exists := s.data[k]
	if r.Method == "PUT" || r.Method == "DELETE" {
		s.writes = append(s.writes, r.Method+" "+k)
		if r.Method == "PUT" && s.fail && strings.HasSuffix(k, ".tfstate") {
			w.WriteHeader(403)
			_, _ = fmt.Fprint(w, "<Error><Code>AccessDenied</Code><Message>denied</Message></Error>")
			return
		}
	}
	switch r.Method {
	case "GET", "HEAD":
		if !exists {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		if r.Method == "GET" {
			s.downloads = append(s.downloads, k)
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

func s3Runner(t *testing.T) (Runner, string, *objects) {
	t.Helper()
	return s3Backend(t, true, "")
}

func s3Backend(t *testing.T, lockfile bool, dynamoURL string) (Runner, string, *objects) {
	t.Helper()
	r, root := cli(t)
	// A remote fixture must start without the local CLI workspace metadata.
	if err := os.RemoveAll(root + "/terraform.tfstate.d"); err != nil {
		t.Fatal(err)
	}
	s := &objects{data: map[string][]byte{}}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	r.Env = append(r.Env, "AWS_ACCESS_KEY_ID=fake", "AWS_SECRET_ACCESS_KEY=fake", "AWS_EC2_METADATA_DISABLED=true")
	table, endpoint := "", ""
	if dynamoURL != "" {
		table = `dynamodb_table = "locks"`
		endpoint = fmt.Sprintf(", dynamodb = %q", dynamoURL)
	}
	write(t, root, "backend.tf", fmt.Sprintf(`terraform {
 backend "s3" {
  bucket = "test-bucket"
  key = "network.tfstate"
  region = "us-east-1"
  use_lockfile = %t
  %s
  endpoints = { s3 = %q%s }
  skip_credentials_validation = true
  skip_region_validation = true
  skip_requesting_account_id = true
  skip_metadata_api_check = true
  skip_s3_checksum = true
  use_path_style = true
 }
}`, lockfile, table, server.URL, endpoint))
	return r, root, s
}

func TestRemoteUnlock(t *testing.T) {
	r, root, s := s3Runner(t)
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
func TestS3ReadOnlyDiscovery(t *testing.T) {
	r, root, s := s3Runner(t)
	s.data["network.tfstate"] = []byte(`{"version":4,"terraform_version":"1.16.3","serial":1,"lineage":"test","outputs":{},"resources":[]}`)
	s.data["env:/irrelevant/other.tfstate"] = []byte("unrelated")
	s.data["env:/dev/network.tfstate.tflock"] = []byte("lock")
	for _, ws := range []string{"dev", "prod"} {
		s.data["env:/"+ws+"/network.tfstate"] = []byte(`{"version":4,"terraform_version":"1.16.3","serial":1,"lineage":"test","outputs":{},"resources":[]}`)
	}
	targets, err := r.List(t.Context(), root)
	if err != nil || len(targets) != 3 {
		t.Fatal(targets, err)
	}
	names, err := r.ModuleWorkspaces(t.Context(), root)
	if err != nil || !slices.Equal(names, []string{"default", "dev", "prod"}) {
		t.Fatal(names, err)
	}
	s.Lock()
	defer s.Unlock()
	if len(s.writes) != 0 {
		t.Fatal("discovery wrote objects", s.writes)
	}
	if len(s.downloads) != 0 {
		t.Fatal("discovery downloaded state", s.downloads)
	}
}

func TestModuleWorkspacesListNamesWithoutExecutionLock(t *testing.T) {
	r, root, s := s3Backend(t, false, "")
	s.data["env:/dev/network.tfstate"] = []byte("unused")
	names, err := r.ModuleWorkspaces(t.Context(), root)
	if err != nil || !slices.Equal(names, []string{"default", "dev"}) {
		t.Fatal(names, err)
	}
	if _, err := r.List(t.Context(), root); err == nil || !strings.Contains(err.Error(), "locking is required") {
		t.Fatal("a name lookup must not relax execution requirements", err)
	}
	s.Lock()
	defer s.Unlock()
	if len(s.downloads)+len(s.writes) != 0 {
		t.Fatal("touched state objects", s.downloads, s.writes)
	}
}

func TestModuleWorkspacesNeverFallBackToInit(t *testing.T) {
	root := t.TempDir()
	write(t, root, "backend.tf", `terraform {
  backend "s3" {
    bucket = "test-bucket"
    key = "infra.tfstate"
    allowed_account_ids = ["000000000000"]
    use_lockfile = true
  }
}`)
	r := Runner{Data: t.TempDir(), Env: []string{"HOME=" + t.TempDir(), "PATH="}}
	if _, err := r.ModuleWorkspaces(t.Context(), root); err == nil || !strings.Contains(err.Error(), "open Workspaces first") {
		t.Fatalf("expected an explicit lookup through Workspaces, got %v", err)
	}
}

func TestS3ParallelFailureRecovery(t *testing.T) {
	r, root, s := s3Runner(t)
	for _, ws := range []string{"dev", "prod"} {
		s.data["env:/"+ws+"/network.tfstate"] = []byte(`{"version":4,"terraform_version":"1.16.3","serial":1,"lineage":"test","outputs":{},"resources":[]}`)
	}
	targets, err := r.List(t.Context(), root)
	if err != nil || len(targets) != 3 {
		t.Fatal(targets, err)
	}
	s.Lock()
	s.fail = true
	s.Unlock()
	var wg sync.WaitGroup
	for _, target := range targets[1:] {
		wg.Go(func() {
			var log []string
			emit := func(line string) { log = append(log, line) }
			runner := r
			runner.Slot = "test-" + target.Workspace
			plan, err := runner.Prepare(t.Context(), Job{Action: Plan, Target: target}, emit)
			if err != nil || plan.Review == nil {
				t.Error(log, err)
				return
			}
			result, err := runner.Commit(t.Context(), plan.Review, "", emit)
			if err == nil || result.Recovery == "" {
				t.Error(result, err, log)
				return
			}
			raw, e := os.ReadFile(result.Recovery)
			if e != nil || !strings.Contains(string(raw), target.Workspace+"/label-"+target.Workspace) || !strings.Contains(string(raw), "DO-NOT-LOG") {
				t.Error("missing recovery state", target.Workspace, e)
			}
			if strings.Contains(strings.Join(log, "\n"), "DO-NOT-LOG") {
				t.Error("sensitive recovery output leaked")
			}
			if st, e := os.Stat(result.Recovery); e != nil || st.Mode().Perm() != 0600 {
				t.Error("unprotected recovery file", e)
			}
			if !inside(filepath.Join(r.Data, "recovery"), result.Recovery) {
				t.Error("recovery data is still in transient working directory")
			}
			s.Lock()
			defer s.Unlock()
			if !slices.Contains(s.writes, "PUT env:/"+target.Workspace+"/network.tfstate") {
				t.Error("wrong state destination")
			}
		})
	}
	wg.Wait()
	if _, err = os.Stat(filepath.Join(root, "errored.tfstate")); !os.IsNotExist(err) {
		t.Fatal("recovery file in original directory")
	}
}
func TestRemoteStaleTargetMustNotCreateState(t *testing.T) {
	r, root, s := s3Runner(t)
	key := "env:/dev/network.tfstate"
	s.data[key] = []byte(`{"version":4,"terraform_version":"1.16.3","serial":1,"lineage":"test","outputs":{},"resources":[]}`)
	targets, err := r.List(t.Context(), root)
	if err != nil || len(targets) != 2 {
		t.Fatal(targets, err)
	}
	s.Lock()
	delete(s.data, key)
	s.Unlock()
	out, err := r.Prepare(t.Context(), Job{Action: Plan, Target: targets[1]}, func(string) {})
	if out.Review != nil {
		if err := out.Review.Discard(); err != nil {
			t.Fatal(err)
		}
	}
	s.Lock()
	defer s.Unlock()
	if err == nil || s.data[key] != nil || len(s.writes) != 0 {
		t.Fatalf("recreated missing state %v %v", err, s.writes)
	}
}

func TestRemoteLockDiagnostics(t *testing.T) {
	r, root, s := s3Runner(t)
	r.Timeout = 0
	key := "env:/dev/network.tfstate"
	s.data[key] = []byte(`{"version":4,"terraform_version":"1.16.3","serial":1,"lineage":"test","outputs":{},"resources":[]}`)
	const lock = "11111111-1111-4111-a111-111111111111"
	s.lock(key+".tflock", lock)
	targets, err := r.List(t.Context(), root)
	if err != nil || len(targets) != 2 {
		t.Fatal(targets, err)
	}
	var logs []string
	_, err = r.Prepare(t.Context(), Job{Action: Plan, Target: targets[1]}, func(line string) { logs = append(logs, line) })
	var conflict *LockError
	if !errors.As(err, &conflict) || conflict.ID != lock || !strings.Contains(err.Error(), lock) || !strings.Contains(err.Error(), "owner") {
		t.Fatal(err, logs)
	}
	s.Lock()
	defer s.Unlock()
	if s.data[key+".tflock"] == nil {
		t.Fatal("lock removed")
	}
}

func TestRecoveryFallback(t *testing.T) {
	r, root := cli(t)
	dir := filepath.Join(r.Data, "work", "test")
	w := work{dir: dir, root: root, source: filepath.Join(dir, "source")}
	write(t, w.source, "errored.tfstate", "recovery")
	write(t, r.Data, "recovery", "unavailable directory")
	var out Outcome
	var err error
	r.finish(w, &out, &err)
	if err == nil {
		t.Fatal("lost recovery marker")
	}
	b, e := os.ReadFile(out.Recovery)
	if e != nil || string(b) != "recovery" || !inside(dir, out.Recovery) {
		t.Fatal("lost original state", e)
	}
}
func TestS3EmptyDefaultRead(t *testing.T) {
	r, root, s := s3Runner(t)
	targets, err := r.List(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Prepare(t.Context(), Job{Action: State, Target: targets[0]}, func(string) {}); err != nil {
		t.Fatal(err)
	}
	s.Lock()
	defer s.Unlock()
	if len(s.writes) > 0 {
		t.Fatal(s.writes)
	}
}
func TestS3ParallelApplyAndBindingChange(t *testing.T) {
	r, root, s := s3Runner(t)
	for _, ws := range []string{"dev", "prod"} {
		s.data["env:/"+ws+"/network.tfstate"] = []byte(`{"version":4,"terraform_version":"1.16.3","serial":1,"lineage":"test","outputs":{},"resources":[]}`)
	}
	targets, err := r.List(t.Context(), root)
	if err != nil || len(targets) != 3 {
		t.Fatal(targets, err)
	}
	log := func(string) {}
	var wg sync.WaitGroup
	for _, target := range targets[1:] {
		wg.Go(func() {
			o, err := r.Prepare(t.Context(), Job{Action: Plan, Target: target}, log)
			if err != nil || o.Review == nil {
				t.Error(err)
				return
			}
			if _, err = r.Commit(t.Context(), o.Review, "", log); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	j := Job{Action: Move, Target: targets[1], Addresses: []string{"terraform_data.first"}, Destination: "terraform_data.second"}
	if j.Target.Workspace != "dev" {
		t.Fatal("unexpected workspace", j.Target)
	}
	read, err := r.Prepare(t.Context(), Job{Action: State, Target: j.Target}, log)
	if err != nil {
		t.Fatal(err)
	}
	j, err = read.Bind(j)
	if err != nil {
		t.Fatal(err)
	}
	review, err := r.Prepare(t.Context(), j, log)
	if err != nil {
		t.Fatal(err)
	}
	result, err := r.Commit(t.Context(), review.Review, review.Review.Challenge, log)
	if err != nil || result.Backup == "" {
		t.Fatal(err, result.Backup)
	}
	s.Lock()
	defer s.Unlock()
	for _, ws := range []string{"dev", "prod"} {
		key := "env:/" + ws + "/network.tfstate"
		data := string(s.data[key])
		if !strings.Contains(data, ws+"/label-"+ws) || strings.Contains(data, "second") != (ws == "dev") || s.data[key+".tflock"] != nil {
			t.Errorf("unexpected data for %s", key)
		}
	}
}

package terraform

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/tedilabs/terrafin/internal/project"
)

// Both our preflight and the real CLI talk only to this loopback service.
type fakeCloud struct {
	sync.Mutex
	url                string
	t                  *testing.T
	mode, owner, id    string
	paginate, deny     bool
	states             map[string][]byte
	unlocks, deletions int
}

func (s *fakeCloud) RoundTrip(req *http.Request) (*http.Response, error) {
	u, _ := url.Parse(s.url)
	clone := req.Clone(req.Context())
	clone.URL.Scheme, clone.URL.Host = u.Scheme, u.Host
	return http.DefaultTransport.RoundTrip(clone)
}
func (s *fakeCloud) workspace(name string) any {
	type attrs = map[string]any
	return attrs{"type": "workspaces", "id": s.id + name, "attributes": attrs{
		"name": name, "execution-mode": s.mode, "terraform-version": "1.16.3", "operations": false, "tag-names": []string{"network"},
		"permissions": attrs{"can-lock": true, "can-unlock": true, "can-force-unlock": true, "can-read-state-versions": !s.deny, "can-create-state-versions": true}, "locked": s.owner != ""}, "relationships": attrs{
		"locked-by": attrs{"data": attrs{"type": "users", "id": s.owner}},
		"project":   attrs{"data": attrs{"type": "projects", "id": "prj-1"}}}}
}
func (s *fakeCloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Lock()
	defer s.Unlock()
	type attrs = map[string]any
	w.Header().Set("TFP-API-Version", "2.72")
	w.Header().Set("TFP-AppName", "Terraform Enterprise")
	w.Header().Set("Content-Type", "application/vnd.api+json")
	enc := json.NewEncoder(w)
	reply := func(v any) { _ = enc.Encode(attrs{"data": v}) }
	path := strings.TrimPrefix(r.URL.Path, "/api/v2/")
	if strings.HasPrefix(path, "/raw/") {
		key := strings.TrimPrefix(path, "/raw/")
		switch r.Method {
		case "PUT":
			s.states[key], _ = io.ReadAll(r.Body)
		case "GET":
			_, _ = w.Write(s.states[key])
		}
		return
	}
	if strings.HasPrefix(path, "/json/") && r.Method == "PUT" {
		return
	}
	if path == "ping" {
		_, _ = w.Write([]byte("{}"))
		return
	}
	if r.Header.Get("Authorization") != "Bearer mock" {
		w.WriteHeader(401)
		return
	}
	const org = "organizations/example/"
	switch {
	case path == org+"entitlement-set":
		reply(attrs{"type": "entitlement-sets", "id": "example", "attributes": attrs{"operations": true}})
	case path == org+"projects":
		reply([]any{attrs{"type": "projects", "id": "prj-1", "attributes": attrs{"name": "Demo"}}})
	case path == org+"workspaces" && r.Method == "GET":
		if s.paginate {
			page := r.URL.Query().Get("page[number]")
			name := "network-prod"
			var next any
			switch page {
			case "1":
				next = 2
			case "2":
				name = "network-dev"
			default:
				s.t.Errorf("bad page %q", page)
			}
			_ = enc.Encode(attrs{"data": []any{s.workspace(name)}, "meta": attrs{"pagination": attrs{"next-page": next}}})
			return
		}
		_ = enc.Encode(attrs{"data": []any{s.workspace("network-dev"), s.workspace("network-prod")}, "meta": attrs{"pagination": attrs{"current-page": 1, "next-page": nil, "total-pages": 1, "total-count": 2}}})
	case strings.HasPrefix(path, org+"workspaces/") && r.Method == "GET":
		reply(s.workspace(strings.TrimPrefix(path, org+"workspaces/")))
	case strings.HasPrefix(path, "workspaces/") || strings.HasPrefix(path, "state-versions/"):
		parts := strings.Split(path, "/")
		id := strings.TrimPrefix(parts[1], "sv-")
		action := parts[len(parts)-1]
		switch action {
		case "tag-bindings":
			reply([]any{attrs{"type": "tag-bindings", "id": "tb-1", "attributes": attrs{"key": "network", "value": ""}}, attrs{"type": "tag-bindings", "id": "tb-2", "attributes": attrs{"key": "tier", "value": "core"}}})
		case "lock", "unlock":
			reply(s.workspace(strings.TrimPrefix(id, s.id)))
		case "force-unlock", "safe-delete":
			if r.Method != "POST" || id != "ws-network-dev" {
				s.t.Errorf("wrong mutation %s %s", r.Method, path)
			}
			if action == "force-unlock" {
				s.unlocks++
				s.owner = ""
			} else {
				s.deletions++
			}
			w.WriteHeader(204)
		default:
			if action == "current-state-version" && len(s.states[id]) == 0 {
				w.WriteHeader(404)
				_ = enc.Encode(attrs{"errors": []any{attrs{"status": "404", "title": "Not found"}}})
				return
			}
			if action == "state-versions" && r.Method == "POST" {
				w.WriteHeader(201)
			} else if action != "current-state-version" && parts[0] != "state-versions" {
				s.t.Errorf("unexpected operation %s %s", r.Method, path)
				w.WriteHeader(400)
				return
			}
			reply(attrs{"type": "state-versions", "id": "sv-" + id, "attributes": attrs{"serial": 1, "hosted-state-download-url": s.url + "/raw/" + id, "hosted-state-upload-url": s.url + "/raw/" + id, "hosted-json-state-upload-url": s.url + "/json/" + id, "status": "finalized"}})
		}
	default:
		s.t.Errorf("unexpected operation %s %s", r.Method, path)
		w.WriteHeader(400)
	}
}

func hostedFixture(t *testing.T, mode, selector string) (Runner, string, *fakeCloud) {
	t.Helper()
	r, root := cli(t)
	s := &fakeCloud{t: t, id: "ws-", mode: "local", states: map[string][]byte{}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	r.transport = s
	cfg := filepath.Join(r.Data, "test.tfrc")
	write(t, r.Data, "test.tfrc", fmt.Sprintf(`host "example.invalid" {
 services = {
   "tfe.v2"="%[1]s/api/v2/"
   "tfe.v2.1"="%[1]s/api/v2/"
   "state.v2"="%[1]s/api/v2/"
 }
}
credentials "example.invalid" { token="mock" }
`, srv.URL))
	r.Env = append(r.Env, "TF_CLI_CONFIG_FILE="+cfg)
	if mode == "remote" {
		mode = `backend "remote"`
	}
	write(t, root, "cloud.tf", fmt.Sprintf(`terraform {
 %s {
  hostname="example.invalid"
  organization="example"
  workspaces { %s }
 }
}`, mode, selector))
	write(t, root, "network-dev.tfvars", `label="label-network-dev"`)
	return r, root, s
}
func TestHostedModuleWorkspaceLabels(t *testing.T) {
	for _, tc := range []struct{ selector, labels string }{
		{`prefix="network-"`, "dev prod"},
		{`name="network-dev"`, "default → network-dev"},
	} {
		r, root, _ := hostedFixture(t, "remote", tc.selector)
		names, err := r.ModuleWorkspaces(t.Context(), root)
		if err != nil || strings.Join(names, " ") != tc.labels {
			t.Fatal(names, err)
		}
	}
}

func TestHostedLocalExecution(t *testing.T) {
	for _, tc := range []struct {
		mode, selector, name string
		count                int
	}{
		{"remote", `prefix="network-"`, "dev", 2},
		{"cloud", `tags=["network"]`, "network-dev", 2},
		{"remote", `name="network-dev"`, "default", 1},
		{"cloud", `name="network-dev"`, "network-dev", 1},
	} {
		t.Run(tc.mode+"-"+tc.name, func(t *testing.T) {
			r, root, s := hostedFixture(t, tc.mode, tc.selector)
			ctx := t.Context()
			targets, err := r.List(ctx, root)
			if err != nil || len(targets) != tc.count || targets[0].Workspace != tc.name {
				t.Fatal(targets, err)
			}
			job := Job{Target: targets[0], Action: Plan}
			log := func(m string) { t.Log(m) }
			out, err := r.Prepare(ctx, job, log)
			if err != nil || out.Review == nil {
				t.Fatal(out, err)
			}
			if !strings.Contains(out.Review.Body, tc.name+"/label-") {
				t.Fatal("unexpected workspace in plan", out.Review.Body)
			}
			if _, err = r.Commit(ctx, out.Review, "", log); err != nil {
				t.Fatal(err)
			}
			s.Lock()
			defer s.Unlock()
			if len(s.states) != 1 || len(s.states["ws-network-dev"]) == 0 {
				t.Fatalf("expected one state upload for %s", tc.name)
			}
		})
	}
}

func TestHostedPreflight(t *testing.T) {
	r, root, s := hostedFixture(t, "cloud", `tags=["network"]`)
	ctx := context.Background()
	targets, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	j := Job{Target: targets[0], Action: Unlock, Destination: "example/network-dev"}
	log := func(string) {}
	cfg, err := project.Inspect(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Project = "Demo"
	cfg.Tags = map[string]string{"tier": "core"}
	h, err := r.hosted(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.verify(ctx, j.Target); err != nil {
		t.Fatal(err)
	}
	set := func(mode, id, owner string) { s.Lock(); s.mode, s.id, s.owner = mode, id, owner; s.Unlock() }
	for _, mode := range []string{"", "agent", "remote"} {
		set(mode, "ws-", "u1")
		if _, err := r.Prepare(ctx, j, log); err == nil {
			t.Fatal("unsafe execution", mode)
		}
	}
	set("local", "new-", "u1")
	if _, err = r.Prepare(ctx, j, log); err == nil {
		t.Fatal("server ID replaced")
	}
	set("local", "ws-", "u1")
	preview, err := r.Prepare(ctx, j, log)
	if err != nil {
		t.Fatal(err)
	}
	set("local", "ws-", "u2")
	if _, err = r.Commit(ctx, preview.Review, preview.Review.Challenge, log); err == nil {
		t.Fatal("owner changed")
	}
	preview, err = r.Prepare(ctx, j, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Commit(ctx, preview.Review, preview.Review.Challenge, log); err != nil {
		t.Fatal(err)
	}
	j.Action = Delete
	preview, err = r.Prepare(ctx, j, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Commit(ctx, preview.Review, preview.Review.Challenge, log); err != nil {
		t.Fatal(err)
	}
	s.Lock()
	defer s.Unlock()
	if s.unlocks != 1 || s.deletions != 1 {
		t.Fatal(s.unlocks, s.deletions)
	}
}
func TestHostedPaginationAndPermissions(t *testing.T) {
	r, root, s := hostedFixture(t, "remote", `prefix="network-"`)
	s.Lock()
	s.paginate, s.deny = true, true
	s.Unlock()
	targets, err := r.List(t.Context(), root)
	if err != nil || len(targets) != 2 || targets[0].Workspace != "dev" || targets[1].Workspace != "prod" {
		t.Fatal(targets, err)
	}
	if _, err = r.Prepare(t.Context(), Job{Target: targets[0], Action: Delete}, func(string) {}); err == nil || !strings.Contains(err.Error(), "read-state") {
		t.Fatal(err)
	}
}
func TestCredentialsFromTerminal(t *testing.T) {
	home := t.TempDir()
	r := Runner{Env: []string{"HOME=" + home}}
	const host = "test-tfe.example.com"
	token := func(r Runner, name string) string {
		t.Helper()
		value, err := r.token(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	write(t, home, ".terraformrc", `credentials "test-tfe.example.com" { token = "native" }`)
	if token(r, host) != "native" {
		t.Error("failed to load native configuration")
	}
	write(t, home, "custom.tfrc", `credentials "test-tfe.example.com" { token = "override" }
credentials "other.example.com" { token = "other" }`)
	r.Env = append(r.Env, "TF_CLI_CONFIG_FILE="+filepath.Join(home, "custom.tfrc"))
	if token(r, host) != "override" || token(r, "absent.example.com") != "" {
		t.Error("incorrect host or config selection")
	}
	r.Env = append(r.Env, "TF_TOKEN_test-tfe_example_com=first", "TF_TOKEN_test__tfe_example_com=second")
	if token(r, host) != "second" {
		t.Error("wrong environment override")
	}
	login := Runner{Env: []string{"HOME=" + home}}
	write(t, home, ".terraform.d/credentials.tfrc.json", `{"credentials":{"app.terraform.io":{"token":"logged-in"}}}`)
	if token(login, "app.terraform.io") != "logged-in" {
		t.Error("login storage not found")
	}
}

func TestHostedCredentialChangeRequiresNewReview(t *testing.T) {
	r, root, s := hostedFixture(t, "cloud", `tags=["network"]`)
	s.Lock()
	s.owner = "holder"
	s.Unlock()
	targets, err := r.List(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	j := Job{Target: targets[0], Action: Unlock, Destination: "example/network-dev"}
	out, err := r.Prepare(t.Context(), j, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	write(t, r.Data, "test.tfrc", "credentials \"example.invalid\" { token=\"new-value\" }\n")
	if _, err = r.Commit(t.Context(), out.Review, out.Review.Challenge, func(string) {}); err == nil {
		t.Fatal("configuration changed after review")
	}
}

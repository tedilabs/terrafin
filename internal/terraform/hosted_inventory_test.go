package terraform

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type inventoryHost struct {
	t                              *testing.T
	serial                         int
	id, lineage, digest, raw, link string
	denied, empty, missing         bool
	versions, downloads            int
}

func (s *inventoryHost) RoundTrip(req *http.Request) (*http.Response, error) {
	s.t.Helper()
	reply := func(status int, b string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(b)), Request: req}, nil
	}
	if req.Method != "GET" {
		s.t.Fatal("unexpected write")
	}
	if strings.HasPrefix(req.URL.Path, "/api/state-versions/") {
		if req.URL.Host != "example.invalid" || req.URL.Path != "/api/state-versions/"+s.id+"/hosted_state" {
			if req.Header.Get("Authorization") != "" {
				s.t.Fatal("sent a credential to an unrelated state URL")
			}
			return reply(403, "")
		}
		if req.Header.Get("Authorization") != "Bearer mock" {
			return reply(401, "")
		}
		resp, _ := reply(302, "")
		resp.Header.Set("Location", "https://storage.example.invalid/state?secret=PRIVATE")
		return resp, nil
	}
	if req.URL.Host == "download.example.invalid" {
		resp, _ := reply(302, "")
		resp.Header.Set("Location", req.URL.Query().Get("to"))
		return resp, nil
	}
	if req.URL.Host == "storage.example.invalid" {
		if req.Header.Get("Authorization") != "" || req.Header.Get("Referer") != "" {
			s.t.Fatal("sent a Terraform credential or signed URL to storage")
		}
		s.downloads++
		return reply(200, s.raw)
	}
	if req.URL.Host != "example.invalid" || req.Header.Get("Authorization") != "Bearer mock" {
		s.t.Fatalf("bad API request %s", req.URL.Path)
	}
	if strings.HasSuffix(req.URL.Path, "/current-state-version") {
		s.versions++
		if s.missing {
			return reply(404, "PRIVATE_DIAGNOSTIC")
		}
		b, _ := json.Marshal(map[string]any{"data": map[string]any{"id": s.id, "type": "state-versions", "attributes": map[string]any{"serial": s.serial, "lineage": s.lineage, "md5": s.digest, "hosted-state-download-url": s.link}}})
		return reply(200, string(b))
	}
	if strings.HasSuffix(req.URL.Path, "/workspaces") {
		state := `{}`
		if s.empty {
			state = `{"data":null}`
		}
		row := func(name string) string {
			return fmt.Sprintf(`{"id":"ws-%[1]s","attributes":{"name":"network-%[1]s","execution-mode":"local","permissions":{"can-read-state-versions":%[2]t}},"relationships":{"current-state-version":%[3]s}}`, name, !s.denied, state)
		}
		return reply(200, `{"data":[`+row("dev")+","+row("prod")+`]}`)
	}
	s.t.Fatalf("unknown request %s", req.URL.Path)
	return nil, nil
}

func TestHostedStateDownloadAuthorization(t *testing.T) {
	r, root, _ := hostedFixture(t, "remote", `prefix="network-"`)
	s := &inventoryHost{t: t, id: "sv-1", raw: stateExample, link: "https://example.invalid/api/state-versions/sv-1/hosted_state"}
	r.transport = s
	d := &Discovery{Runner: r}
	ctx := t.Context()
	ts, err := d.List(ctx, root)
	if err != nil || len(ts) == 0 {
		t.Fatalf("workspace lookup: %v", err)
	}
	src, err := d.StateSource(ctx, ts[0])
	if err != nil {
		t.Fatal(err)
	}
	if idx, err := src.Read(ctx); err != nil || idx.Managed != 4 || s.downloads != 1 {
		t.Fatalf("authenticated state download: managed=%d downloads=%d err=%v", idx.Managed, s.downloads, err)
	}
	for _, link := range []string{
		"https://storage.example.invalid/api/state-versions/sv-1/hosted_state",
		"https://example.invalid:8443/api/state-versions/sv-1/hosted_state",
		"https://example.invalid/api/state-versions/sv-2/hosted_state",
		"https://example.invalid/api/state-versions/sv-1/other",
	} {
		s.link = link
		src, err := d.StateSource(ctx, ts[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := src.Read(ctx); err == nil {
			t.Fatal("unexpected access to an unrelated state URL")
		}
	}
}

func TestHostedInventoryVersionAndCredentialScope(t *testing.T) {
	r, root, _ := hostedFixture(t, "remote", `prefix="network-"`)
	s := &inventoryHost{t: t, id: "sv-1", lineage: "first", raw: stateExample, link: "https://storage.example.invalid/state?secret=PRIVATE_URL"}
	r.transport = s
	home := r.get("HOME")
	write(t, home, "helper.tfrc", `credentials_helper "tfvault" {}`)
	r.Env = []string{"HOME=" + home, "TF_CLI_CONFIG_FILE=" + filepath.Join(home, "helper.tfrc"), "PATH=/usr/bin:/bin"}
	installHelper(t, home, testHelper, `echo x >> "$HOME/calls"
echo '{"token":"mock"}'`)
	ctx := t.Context()
	list := func() (*Discovery, []Target) {
		t.Helper()
		d := &Discovery{Runner: r}
		ts, err := d.List(ctx, root)
		if err != nil || len(ts) != 2 {
			t.Fatalf("%+v %v", ts, err)
		}
		return d, ts
	}
	probe := func(d *Discovery, tgt Target) StateSource {
		t.Helper()
		src, err := d.StateSource(ctx, tgt)
		if err != nil || src.Key != tgt.Key || strings.Contains(src.Version, "PRIVATE") {
			t.Fatalf("%+v %v", src, err)
		}
		return src
	}
	d, ts := list()
	a, b := probe(d, ts[0]), probe(d, ts[1])
	if a.Key == b.Key || a.Version == "" || a.Empty || s.downloads != 0 || s.versions != 2 {
		t.Fatal("expected metadata only")
	}
	calls, err := os.ReadFile(filepath.Join(home, "calls"))
	if err != nil || string(calls) != "x\n" {
		t.Fatalf("unexpected helper calls %q %v", calls, err)
	}
	if idx, e := a.Read(ctx); e != nil || idx.Managed != 4 || idx.Serial != 0 {
		t.Fatal(idx, e)
	}
	s.link += "&rotated=true"
	if probe(d, ts[0]).Version != a.Version || s.downloads != 1 {
		t.Fatal("rotated URL caused a miss")
	}
	s.id = "sv-2"
	next := probe(d, ts[0])
	if next.Version == a.Version {
		t.Fatal("same serial replacement accepted")
	}
	s.digest = fmt.Sprintf("%x", md5.Sum([]byte(s.raw)))
	withHash := probe(d, ts[0])
	if withHash.Version == next.Version {
		t.Fatal("missing digest in validator")
	}
	if _, e := withHash.Read(ctx); e != nil {
		t.Fatal(e)
	}
	s.digest = strings.Repeat("f", 32)
	badDigest := probe(d, ts[0])
	if badDigest.Version == withHash.Version {
		t.Fatal("same version different hash accepted")
	}
	if _, e := badDigest.Read(ctx); e == nil {
		t.Fatal("corrupt state accepted")
	}
	s.digest = ""
	s.serial++
	changed := probe(d, ts[0])
	if changed.Version == next.Version {
		t.Fatal("same version different serial accepted")
	}
	if _, e := changed.Read(ctx); e == nil {
		t.Fatal("metadata and body disagree")
	}
	s.serial = 0
	s.lineage = "other"
	if _, e := probe(d, ts[0]).Read(ctx); e == nil {
		t.Fatal("lineage mismatch")
	}
	s.lineage = "first"
	s.link = "https://download.example.invalid/?to=https://storage.example.invalid/state&secret=PRIVATE"
	if _, e := probe(d, ts[0]).Read(ctx); e != nil {
		t.Fatal(e)
	}
	s.link = "https://download.example.invalid/?to=http://storage.example.invalid/state&secret=PRIVATE"
	if _, e := probe(d, ts[0]).Read(ctx); e == nil || strings.Contains(e.Error(), "PRIVATE") {
		t.Fatal("unsafe redirect")
	}
	s.link = "http://storage.example.invalid/PRIVATE_URL"
	if _, e := d.StateSource(ctx, ts[0]); e == nil || strings.Contains(e.Error(), "PRIVATE") {
		t.Fatal("unsafe state URL")
	}
	s.missing = true
	if _, e := d.StateSource(ctx, ts[0]); e == nil || strings.Contains(e.Error(), "PRIVATE") {
		t.Fatal("404 does not imply empty")
	}
	s.empty = true
	d, ts = list()
	if !probe(d, ts[0]).Empty {
		t.Fatal("explicitly empty state")
	}
	s.denied = true
	d, ts = list()
	if _, e := d.StateSource(ctx, ts[0]); e == nil {
		t.Fatal("denied state read")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := a.Read(canceled); e == nil {
		t.Fatal("read after cancellation")
	}
}

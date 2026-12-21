package terraform

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type registryTransport func(*http.Request) (int, string)

func (f registryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	status, data := f(req)
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(data)), Header: make(http.Header)}, nil
}

func TestRegistryPackage(t *testing.T) {
	for source, want := range map[string]string{
		"example/vpc/aws": "registry.terraform.io/example/vpc/aws",
		"registry.terraform.io/example/vpc/aws//modules/net": "registry.terraform.io/example/vpc/aws",
		"modules.example.org:8443/team/my_vpc/aws//nested":   "modules.example.org:8443/team/my_vpc/aws",
		"/tmp/team/network/aws":                              "",
		"../team/vpc":                                        "",
		"github.com/team/repo":                               "",
		"bitbucket.org/team/repo//path":                      "",
		"git::ssh://example.org/repo.git":                    "",
		"https://example.org/vpc/aws":                        "",
		"git::git@github.com:team/infra.git":                 "",
		"host/team/vpc/aws":                                  "",
		"user@example.org/team/vpc/aws":                      "",
		"example.org/team/../aws":                            "",
		"team/network/aws?token=secret":                      "",
		"team/network/aws.git":                               "",
	} {
		if got := RegistryPackage(source); got != want {
			t.Errorf("RegistryPackage(%q) = %q, want %q", source, got, want)
		}
	}
}

func TestProviderRegistry(t *testing.T) {
	for source, want := range map[string]string{
		"hashicorp/aws":                       "registry.terraform.io/hashicorp/aws",
		"registry.terraform.io/HashiCorp/aws": "registry.terraform.io/hashicorp/aws",
		"private.example.org/org/tool":        "private.example.org/org/tool",
		"terraform.io/builtin/terraform":      "",
		"https://secret@example.org/org/tool": "",
		"../local":                            "", "team/name?token=x": "", "org/name/aws": "",
		"registry.terraform.io/example.org/org/wrong": "",
	} {
		if got := ProviderPackage(source); got != want {
			t.Errorf("%q got %q want %q", source, got, want)
		}
	}
	r := Runner{Env: []string{"TF_TOKEN_private_example_org=private"}, transport: registryTransport(func(req *http.Request) (int, string) {
		want := ""
		switch req.URL.Host + req.URL.Path {
		case "private.example.org/.well-known/terraform.json":
			if req.Header.Get("Authorization") != "" {
				t.Error("credentials sent during discovery")
			}
			return 200, `{"modules.v1":"/wrong/","providers.v1":"/tf/providers/"}`
		case "private.example.org/tf/providers/org/tool/versions":
			want = "Bearer private"
		case "registry.terraform.io/v1/providers/hashicorp/aws/versions":
		default:
			t.Errorf("unexpected URL %v", req.URL)
		}
		if req.Header.Get("Authorization") != want {
			t.Error("wrong registry authorization")
		}
		return 200, `{"versions":[{"version":"2.0.0-rc1"},{"version":"1.10.0"},{"version":"1.9.0"}]}`
	})}
	for _, pkg := range []string{"registry.terraform.io/hashicorp/aws", "private.example.org/org/tool"} {
		var version string
		r.LatestProviders(t.Context(), []string{pkg}, func(name, v string, err error) {
			if name != pkg || err != nil {
				t.Error(name, err)
			}
			version = v
		})
		if version != "1.10.0" {
			t.Error(pkg, version)
		}
	}
}

func TestRegistryStableVersions(t *testing.T) {
	home := t.TempDir()
	write(t, home, ".terraformrc", `credentials_helper "tfvault" {}`)
	installHelper(t, home, testHelper, `
echo "$*" >> "$HOME/called"
echo '{"token":"test-credential"}'
`)
	var mu sync.Mutex
	requests := map[string]int{}
	r := Runner{Env: []string{"HOME=" + home}, transport: registryTransport(func(req *http.Request) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		if req.Method != "GET" || req.URL.Scheme != "https" || req.URL.RawQuery != "" {
			t.Errorf("unexpected request %v", req.URL)
		}
		path := req.URL.Host + req.URL.Path
		requests[path]++
		auth := req.Header.Get("Authorization")
		switch path {
		case "registry.terraform.io/v1/modules/org/vpc/aws/versions":
			if auth != "" {
				t.Error("public registry received credentials")
			}
		case "private.example.org/.well-known/terraform.json":
			if auth != "" {
				t.Error("credentials sent before discovery")
			}
			return 200, `{"modules.v1":"/custom/modules/"}`
		case "private.example.org/custom/modules/org/one/aws/versions", "private.example.org/custom/modules/org/two/aws/versions":
			if auth != "Bearer test-credential" {
				t.Error("missing registry credential")
			}
		default:
			t.Errorf("unexpected route %s", path)
		}
		return 200, `{"modules":[{"versions":[{"version":"99.0.0-rc.1"},{"version":"1.10.2"},{"version":"1.9.9"},{"version":"2"},{"version":"not-a-version"}]},{"versions":[{"version":"42.0.0"}]}]}`
	})}
	packages := []string{"registry.terraform.io/org/vpc/aws", "private.example.org/org/one/aws", "private.example.org/org/two/aws"}
	results := map[string]string{}
	r.LatestModules(t.Context(), packages, func(pkg, version string, err error) {
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			t.Error(err)
		}
		results[pkg] = version
	})
	for _, pkg := range packages {
		if results[pkg] != "1.10.2" {
			t.Error(pkg, results[pkg])
		}
	}
	if len(requests) != 4 || requests["private.example.org/.well-known/terraform.json"] != 1 {
		t.Fatal(requests)
	}
	if b, err := os.ReadFile(filepath.Join(home, "called")); err != nil || string(b) != "get private.example.org\n" {
		t.Fatalf("helper calls %q %v", b, err)
	}
}

func TestRegistryFailures(t *testing.T) {
	for _, tc := range []struct {
		body string
		code int
		want string
	}{
		{`{"modules":[{"versions":[{"version":"2.0.0-beta"}]}]}`, 200, "stable"},
		{`{"modules":[]}`, 200, "invalid"},
		{`secret`, 200, "invalid"},
		{`secret`, 404, "404"},
		{`secret`, 429, "429"},
	} {
		r := Runner{transport: registryTransport(func(*http.Request) (int, string) { return tc.code, tc.body })}
		var failure error
		r.LatestModules(t.Context(), []string{"registry.terraform.io/team/net/aws"}, func(_ string, v string, e error) {
			failure = e
			if v != "" {
				t.Error("unexpected version", v)
			}
		})
		if failure == nil || !strings.Contains(failure.Error(), tc.want) || strings.Contains(failure.Error(), "secret") {
			t.Error(failure, tc.want)
		}
	}
}

func TestRegistryNoCredentialForwarding(t *testing.T) {
	for _, addr := range []string{"https://other.example.com/m/", "http://private.example.org/m/", "https://user:secret@private.example.org/api/", "//other.example.com/modules/"} {
		r := Runner{Env: []string{"TF_TOKEN_private_example_org=private"}, transport: registryTransport(func(req *http.Request) (int, string) {
			if req.URL.Path != "/.well-known/terraform.json" || req.Header.Get("Authorization") != "" {
				t.Error("unsafe endpoint contacted")
			}
			return 200, `{"modules.v1":"` + addr + `"}`
		})}
		var failure error
		r.LatestModules(t.Context(), []string{"private.example.org/demo/example/aws"}, func(_, _ string, err error) { failure = err })
		if failure == nil || strings.Contains(failure.Error(), "secret") {
			t.Error(failure)
		}
	}
}

func TestRegistryCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{}, 1)
	r := Runner{transport: registryTransport(func(req *http.Request) (int, string) {
		started <- struct{}{}
		<-req.Context().Done()
		return 503, ""
	})}
	done := make(chan struct{})
	go func() {
		r.LatestModules(ctx, []string{"registry.terraform.io/team/network/aws"}, func(_, _ string, _ error) {})
		close(done)
	}()
	<-started
	cancel()
	<-done
}

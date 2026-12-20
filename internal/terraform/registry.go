package terraform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

const publicRegistry = "registry.terraform.io"

var registryPart = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

// RegistryPackage removes the subdirectory only for the version request.
// Keep local paths, VCS shorthands and arbitrary URLs out of discovery.
func RegistryPackage(source string) string {
	base, _, _ := strings.Cut(source, "//")
	parts := strings.Split(base, "/")
	host := publicRegistry
	if len(parts) == 4 {
		host, parts = strings.ToLower(parts[0]), parts[1:]
		if !strings.Contains(host, ".") || !hostPattern.MatchString(host) || host == "github.com" || host == "bitbucket.org" {
			return ""
		}
	}
	if len(parts) != 3 {
		return ""
	}
	for _, part := range parts {
		if !registryPart.MatchString(part) {
			return ""
		}
	}
	return host + "/" + strings.Join(parts, "/")
}

// LatestModules reports results independently. Share discovery and helper
// calls within this batch only, never between terminals or across rescans.
func (r Runner) LatestModules(ctx context.Context, packages []string, report func(string, string, error)) {
	client := &http.Client{Timeout: 10 * time.Second, Transport: r.transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	registries := map[string]func() (registry, error){}
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, 4)
	for _, pkg := range packages {
		host, name, _ := strings.Cut(pkg, "/")
		load := registries[host]
		if load == nil {
			load = sync.OnceValues(func() (registry, error) {
				return r.registry(ctx, client, host)
			})
			registries[host] = load
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		wg.Go(func() {
			defer func() { <-slots }()
			reg, err := load()
			var version string
			if err == nil {
				version, err = reg.latest(ctx, name)
			}
			report(pkg, version, err)
		})
	}
}

type registry struct {
	client      *http.Client
	base, token string
}

func (r Runner) registry(ctx context.Context, client *http.Client, host string) (registry, error) {
	reg := registry{client: client}
	if host == publicRegistry {
		reg.base = "https://registry.terraform.io/v1/modules/"
		return reg, nil
	}
	discovery := &url.URL{Scheme: "https", Host: host, Path: "/.well-known/terraform.json"}
	var doc struct {
		Modules string `json:"modules.v1"`
	}
	if err := reg.get(ctx, discovery.String(), &doc); err != nil {
		return registry{}, err
	}
	base, err := discovery.Parse(doc.Modules)
	if doc.Modules == "" || err != nil || base.Scheme != "https" || !strings.EqualFold(base.Host, host) || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return registry{}, errors.New("expected a same-host HTTPS modules.v1 endpoint")
	}
	reg.base = strings.TrimSuffix(base.String(), "/") + "/"
	reg.token, err = r.token(ctx, host)
	return reg, err
}

func (reg registry) get(ctx context.Context, endpoint string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errors.New("invalid registry endpoint")
	}
	if reg.token != "" {
		req.Header.Set("Authorization", "Bearer "+reg.token)
	}
	req.Header.Set("Accept", "application/json")
	res, err := reg.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("registry unavailable. Check the network and TLS settings")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("registry returned HTTP %d", res.StatusCode)
	}
	if json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out) != nil {
		return errors.New("invalid registry response")
	}
	return nil
}

func (reg registry) latest(ctx context.Context, name string) (string, error) {
	var data struct {
		Modules []struct{ Versions []struct{ Version string } }
	}
	if err := reg.get(ctx, reg.base+name+"/versions", &data); err != nil {
		return "", err
	}
	// The first entry is the requested module. Other entries describe
	// dependencies and their versions do not belong to this package.
	if len(data.Modules) == 0 || data.Modules[0].Versions == nil {
		return "", errors.New("invalid registry response")
	}
	var latest string
	for _, v := range data.Modules[0].Versions {
		number := strings.TrimPrefix(v.Version, "v")
		version := "v" + number
		if !semver.IsValid(version) || semver.Prerelease(version) != "" || strings.Count(strings.TrimSuffix(number, semver.Build(version)), ".") != 2 {
			continue
		}
		if semver.Compare(version, "v"+latest) > 0 {
			latest = number
		}
	}
	if latest == "" {
		return "", errors.New("no stable release")
	}
	return latest, nil
}

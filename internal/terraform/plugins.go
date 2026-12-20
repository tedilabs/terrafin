package terraform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"

	"github.com/tedilabs/terrafin/internal/project"
)

// Return whether init may write a shared cache. An unknown location still
// needs the writer lock. A credentials helper alone does not.
func (r Runner) pluginCache() (path string, shared bool) {
	if dir := r.get("TF_PLUGIN_CACHE_DIR"); dir != "" {
		return dir, true
	}
	if r.get("TF_CLI_CONFIG_FILE") == "" && r.get("TERRAFORM_CONFIG") != "" {
		return "", true
	}
	files, err := r.cliConfig()
	if err != nil {
		return "", true
	}
	for _, body := range files {
		content, _, d := body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "plugin_cache_dir"}}})
		if d.HasErrors() {
			return "", true
		}
		if a := content.Attributes["plugin_cache_dir"]; a != nil {
			value, err := literalString(a.Expr)
			if err != nil || path != "" {
				return "", true
			}
			path = os.Expand(value, r.get)
		}
	}
	return path, path != ""
}

// Check every package before creating links. Terraform verifies the contents
// against the lock file and installs any replacement in a private cache.
func (w work) seedProviders(cache string) (bool, error) {
	if w.dir == "" || !filepath.IsAbs(cache) {
		return false, nil
	}
	lock := filepath.Join(w.source, ".terraform.lock.hcl")
	if _, err := os.Lstat(lock); os.IsNotExist(err) {
		return true, nil
	}
	f, d := hclparse.NewParser().ParseHCLFile(lock)
	if d.HasErrors() {
		return false, nil
	}
	content, d := f.Body.Content(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "provider", LabelNames: []string{"address"}}}})
	if d.HasErrors() {
		return false, nil
	}
	var packages []string
	for _, b := range content.Blocks {
		addr := b.Labels[0]
		if strings.Count(addr, "/") != 2 || !filepath.IsLocal(addr) || filepath.Clean(addr) != addr {
			return false, nil
		}
		attrs, d := b.Body.JustAttributes()
		if d.HasErrors() || attrs["version"] == nil || attrs["hashes"] == nil {
			return false, nil
		}
		version, err := literalString(attrs["version"].Expr)
		if err != nil || !project.ValidName(version) {
			return false, nil
		}
		rel := filepath.Join(addr, version, runtime.GOOS+"_"+runtime.GOARCH)
		if info, err := os.Stat(filepath.Join(cache, rel)); err != nil || !info.IsDir() {
			return false, nil
		}
		packages = append(packages, rel)
	}
	for _, rel := range packages {
		link := filepath.Join(w.dir, "data", "providers", rel)
		if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
			return false, err
		}
		if err := os.Symlink(filepath.Join(cache, rel), link); err != nil {
			return false, err
		}
	}
	return true, nil
}

var installing = make(chan struct{}, 1)

func lockProviderCache(ctx context.Context, log Log) error {
	wait := time.After(250 * time.Millisecond)
	for {
		select {
		case installing <- struct{}{}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-wait:
			if log != nil {
				log("Waiting for the shared provider cache")
			}
			wait = nil
		}
	}
}

func (r Runner) install(ctx context.Context, w work, ws string, log Log, args ...string) error {
	if cache, shared := r.pluginCache(); shared {
		// Recheck under the lock. A preceding init may have populated the
		// cache for every workspace waiting behind it.
		if err := lockProviderCache(ctx, log); err != nil {
			return err
		}
		private, err := w.seedProviders(cache)
		switch {
		case err != nil:
			<-installing
			return errors.New("cannot stage providers in the isolated working directory")
		case private:
			<-installing
			dir := filepath.Join(w.dir, "plugin-cache")
			if err := os.Mkdir(dir, 0700); err != nil {
				return err
			}
			r.Env = append(slices.Clip(r.Env), "TF_PLUGIN_CACHE_DIR="+dir)
			if log != nil {
				log("Using a private cache for new provider installs")
			}
		default:
			defer func() { <-installing }()
			if log != nil {
				log("Initializing with exclusive access to the shared provider cache")
			}
		}
	}
	_, err := r.capture(ctx, w, ws, append([]string{"init", "-no-color", "-input=false"}, args...)...)
	return err
}

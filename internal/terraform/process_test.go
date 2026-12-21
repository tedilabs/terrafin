package terraform

import (
	"path/filepath"
	"testing"

	"github.com/tedilabs/terrafin/internal/project"
)

// A shim can choose a CLI from the original project even though Terraform
// will read its inputs from an isolated copy. No version manager is needed.
func TestTerraformSelectionPerProject(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shims, fixed := filepath.Join(base, "shims"), filepath.Join(base, "fixed")
	installHelper(t, shims, "terraform", `
set -eu
[ "$(pwd -P)" = "$PWD" ]
[ "$1" = "-chdir=$STAGED" ]
[ "$2" = version ]
[ "$3" = -json ]
read -r version < ../.terraform-version
printf '{"terraform_version":"%s"}\n' "$version"
`)
	installHelper(t, fixed, "terraform", `echo '{"terraform_version":"1.16.3"}'`)

	for _, version := range []string{"1.16.3", "1.17.0"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			parent := filepath.Join(base, "checkout", version)
			root := filepath.Join(parent, "project with spaces")
			write(t, parent, ".terraform-version", version+"\n")
			write(t, root, "main.tf", "terraform {}\n")
			conf, err := project.Inspect(root)
			if err != nil {
				t.Fatal(err)
			}
			r := Runner{Data: filepath.Join(base, "private")}
			w, err := r.stage(t.Context(), root, conf)
			if err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct{ first, second, want string }{
				{shims, fixed, version},
				{fixed, shims, "1.16.3"},
			} {
				r.Env = []string{"PATH=" + tc.first + ":" + tc.second, "PWD=" + base, "STAGED=" + w.source}
				got, err := r.version(t.Context(), w)
				if err != nil || got != tc.want {
					t.Errorf("first %s: got %q, %v, want %q", tc.first, got, err, tc.want)
				}
			}
		})
	}
}

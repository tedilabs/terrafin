package terraform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMaintenance(t *testing.T) {
	r, root := cli(t)
	write(t, root, "other.tf", `locals{other="x"}`)
	var lines []string
	run := func(a Action) error {
		_, err := r.Prepare(t.Context(), Job{Action: a, Target: Target{Root: root}}, func(s string) { lines = append(lines, s) })
		return err
	}
	for _, a := range []Action{Validate, Init, Upgrade, Format, Validate} {
		if err := run(a); err != nil {
			t.Fatal(a, err, lines)
		}
	}
	b, _ := os.ReadFile(filepath.Join(root, "other.tf"))
	if !strings.Contains(string(b), `other = "x"`) {
		t.Fatal(string(b))
	}
	b, _ = os.ReadFile(filepath.Join(root, ".terraform", "environment"))
	if string(b) != "prod" {
		t.Fatal("changed workspace")
	}
	if _, err := os.Stat(filepath.Join(root, ".terraform", "modules", "modules.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "terraform.tfstate")); !os.IsNotExist(err) {
		t.Fatal("wrote state")
	}
	write(t, root, "bad.tf", `resource "terraform_data" "bad" { nonexistent = "DO-NOT-LOG" }`)
	if err := run(Validate); err == nil {
		t.Fatal("invalid input")
	}
	if got := strings.Join(lines, "\n"); !strings.Contains(got, "bad.tf:1") || strings.Contains(got, "DO-NOT-LOG") {
		t.Fatal(got)
	}
}

package core

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

// A provider may have created an object before the interrupt. A canceled
// apply must never become a fresh approval or unblock another writer.
func TestCancelRealApply(t *testing.T) {
	bin, err := exec.LookPath("terraform")
	if err != nil {
		t.Skip("Terraform CLI not installed")
	}
	z := setup(t)
	home := filepath.Dir(z.root)
	marker := filepath.Join(home, "started")
	config := fmt.Sprintf(`terraform {
 backend "local" {}
}
resource "terraform_data" "fixture" {
 provisioner "local-exec" {
   command = "echo started > '%s' && sleep 3"
 }
}
`, marker)
	if err = os.WriteFile(filepath.Join(z.root, "backend.tf"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	z.makeExecutor = func(env []string, timeout time.Duration, slot string) executor {
		return tf.Runner{Data: z.dir, Slot: slot, Timeout: timeout, Env: []string{"HOME=" + home, "PATH=" + filepath.Dir(bin) + ":/usr/bin:/bin", "CHECKPOINT_DISABLE=1"}}
	}
	a, b := z.client("FIRST", 1), z.client("SECOND", 1)
	snap, _ := a.Snapshot()
	j := tf.Job{Action: tf.Plan, Target: snap.Workspaces[z.root][0]}
	z.send(a, "plan", j)
	// Real plans run several CLI commands before review, including on a cold CI runner.
	const planTimeout = 15 * time.Second
	z.waitWithin(a, 1, Pending, planTimeout)
	if _, err = a.Inspect(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Approve(t.Context(), Approval{Request: "apply", Items: []Choice{{ID: 1, Revision: z.wait(a, 1, Pending).Revision}}, Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Now().Add(5 * time.Second)
	for {
		if _, err = os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(cutoff) {
			t.Fatal("provider did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	z.send(b, "waiting", j)
	z.wait(b, 3, Queued)
	if err = a.Cancel(2, Running, z.wait(a, 2, Running).Revision); err != nil {
		t.Fatal(err)
	}
	_ = a.Cancel(2, Running, 0)
	until := time.Now().Add(8 * time.Second)
	for {
		snapshot, e := a.Snapshot()
		if e != nil {
			t.Fatal(e)
		}
		r := snapshot.Run(2)
		if !r.Status.Active() || time.Now().After(until) {
			if r.Status != Canceled || !r.Unresolved {
				t.Fatalf("unexpected status %s %v %s", r.Status, r.Unresolved, r.Result)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	z.wait(b, 3, Canceled)
	if _, err := b.Submit(t.Context(), Batch{Request: "new try", Jobs: []tf.Job{j}}); err == nil {
		t.Fatal("premature retry")
	}
	ev, err := a.Events(2, 0)
	if err != nil || strings.Count(fmt.Sprint(ev), "Cancellation requested") != 1 {
		t.Fatal(ev, err)
	}
	output, err := a.Output(2, 0, OutputPage{})
	if err != nil || !strings.Contains(fmt.Sprint(output.Lines), `"apply_start"`) {
		t.Fatal("missing Terraform output after cancellation", err)
	}
	if _, err = os.Stat(filepath.Join(z.root, ".terraform.tfstate.lock.info")); !os.IsNotExist(err) {
		t.Fatal("lock still held")
	}
	if err = a.Resolve(2, z.wait(a, 2, Canceled).Revision, "checked 2"); err != nil {
		t.Fatal(err)
	}
	z.send(b, "replan", j)
	z.waitWithin(b, 4, Pending, planTimeout)
}

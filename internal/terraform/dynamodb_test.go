package terraform

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Implement just the DynamoDB operations Terraform uses to inspect and
// release an existing lock. No production code contacts DynamoDB directly.
type lockTable struct {
	sync.Mutex
	ids map[string]string
}

func (d *lockTable) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TableName string
		Key       struct{ LockID struct{ S string } }
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.TableName != "locks" || req.Key.LockID.S == "" {
		w.WriteHeader(400)
		return
	}
	d.Lock()
	defer d.Unlock()
	key := req.Key.LockID.S
	w.Header().Set("Content-Type", "application/x-amz-json-1.0")
	switch r.Header.Get("X-Amz-Target") {
	case "DynamoDB_20120810.GetItem":
		if id, ok := d.ids[key]; ok {
			info := fmt.Sprintf(`{"ID":%q,"Path":%q,"Who":"tester"}`, id, key)
			_, _ = fmt.Fprintf(w, `{"Item":{"LockID":{"S":%q},"Info":{"S":%q}}}`, key, info)
			return
		}
	case "DynamoDB_20120810.DeleteItem":
		delete(d.ids, key)
	default:
		w.WriteHeader(400)
		return
	}
	_, _ = fmt.Fprint(w, "{}")
}

func TestDynamoDBUnlock(t *testing.T) {
	const key = "env:/dev/network.tfstate"
	const id = "00000000-0000-4000-8000-000000000001"
	const other = "00000000-0000-4000-8000-000000000002"
	const tableKey = "test-bucket/" + key
	for _, tc := range []struct {
		name, nativeID, tableID string
	}{
		{"table", "", id},
		{"changed", "", other},
		{"both", id, id},
		{"changed-table", id, other},
		{"changed-file", other, id},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := &lockTable{ids: map[string]string{tableKey: tc.tableID, "test-bucket/elsewhere": other}}
			server := httptest.NewServer(table)
			defer server.Close()
			dual := tc.nativeID != ""
			r, root, store := s3Backend(t, dual, server.URL)
			const state = `{"version":4,"terraform_version":"1.16.3","serial":1,"lineage":"test","outputs":{},"resources":[]}`
			store.data[key] = []byte(state)
			if dual {
				store.lock(key+".tflock", tc.nativeID)
			}
			targets, err := r.List(t.Context(), root)
			if err != nil || len(targets) != 2 {
				t.Fatal("lookup", err)
			}
			log := func(line string) { t.Log(line) }
			j := Job{Target: targets[1], Action: Unlock, Destination: id}
			pre, err := r.Prepare(t.Context(), j, log)
			if err != nil || pre.Review == nil {
				t.Fatal("preview", err)
			}
			if !strings.Contains(pre.Review.Body, "DynamoDB table: locks") || strings.Contains(pre.Review.Body, "both locks") != dual {
				t.Error("operator cannot see the lock backend")
			}
			_, err = r.Commit(t.Context(), pre.Review, pre.Review.Challenge, log)
			table.Lock()
			defer table.Unlock()
			store.Lock()
			defer store.Unlock()
			t.Logf("result=%v native=%t table=%t", err, store.data[key+".tflock"] != nil, table.ids[tableKey] != "")
			if string(store.data[key]) != state || table.ids["test-bucket/elsewhere"] != other {
				t.Fatal("unrelated data changed")
			}
			if tc.tableID == other || tc.nativeID == other {
				if err == nil || dual != errors.Is(err, ErrUnlockUncertain) {
					t.Fatal("unexpected recovery instructions", err)
				}
				if tc.tableID == other && table.ids[tableKey] != other {
					t.Fatal("changed table lock removed")
				}
				if tc.nativeID == other && !strings.Contains(string(store.data[key+".tflock"]), other) {
					t.Fatal("changed S3 lock removed")
				}
			} else if err != nil || table.ids[tableKey] != "" || store.data[key+".tflock"] != nil {
				t.Fatal("lock still held", err)
			}
		})
	}
}

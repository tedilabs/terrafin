package terraform

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestGraphProjectsOnlyChangeMetadata(t *testing.T) {
	g := projectRunGraph([]byte(`{
	 "resource_changes":[
	  {"address":"terraform_data.network","change":{"actions":["update"],
	   "before":{"input":{"private_key":"old secret"},"id":1},
	   "after":{"input":{"private_key":"new secret"},"id":1,"missing":null},
	   "after_unknown":{"output":true,"id":false}}},
	  {"address":"module.web[\"a.b[1]\"].terraform_data.node[1]","change":{"actions":["create","delete"]}},
	  {"address":"terraform_data.gateway","change":{"actions":["delete","create"]}},
	  {"address":"terraform_data.skip","change":{"actions":["no-op"]}},
	  {"address":"terraform_data.moved","previous_address":"terraform_data.old","change":{"actions":["no-op"]}},
	  {"address":"terraform_data.add","change":{"importing":{"id":"secret"},"actions":["no-op"]}}
	 ],
	 "configuration":{"root_module":{
	  "resources":[{"address":"terraform_data.gateway","expressions":{
	   "nested":[{"input":{"references":["module.web[\"a.b[1]\"].result"]}}],
	   "other":{"constant_value":{"references":["terraform_data.network"]}}
	  }}],
	  "module_calls":{"web":{"expressions":{"net":{"references":["terraform_data.network"]}},"module":{
	   "resources":[{"address":"terraform_data.node","expressions":{"input":{"references":["var.net"]}}}],
	   "outputs":{"result":{"expression":{"references":["terraform_data.node"]}}}
	  }}}
	 }}
	}`))
	if g == nil || len(g.Changes) != 5 || len(g.Edges) != 2 ||
		!slices.Equal(g.Changes[0].Fields, []string{"input", "output"}) ||
		g.Changes[1].Action != "create/delete" || g.Changes[2].Action != "delete/create" ||
		g.Changes[3].Action != "move" || g.Changes[3].PreviousAddress != "terraform_data.old" || g.Changes[4].Action != "import" ||
		!slices.Contains(g.Edges, GraphEdge{From: "terraform_data.network", To: "module.web.terraform_data.node"}) ||
		!slices.Contains(g.Edges, GraphEdge{From: "module.web.terraform_data.node", To: "terraform_data.gateway"}) {
		t.Fatal(g)
	}
	raw, _ := json.Marshal(g)
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "private_key") {
		t.Fatal("persisted a value or nested map key")
	}
	if BlockAddress(`module.web["한.국[1]\"x"].terraform_data.node[3]`) != "module.web.terraform_data.node" {
		t.Fatal("incorrect instance address")
	}
}

func TestGraphResourceEvents(t *testing.T) {
	raw := `{"type":"version","ui":"1.2"}
{"type":"resource_drift","change":{"action":"update","resource":{"addr":"test.x"}}}
{"type":"planned_change","change":{"action":"replace","resource":{"addr":"test.x"}}}
{"type":"apply_complete","hook":{"action":"delete","resource":{"addr":"test.x"},"id_value":"secret"}}
{"type":"apply_progress","hook":{"action":"create","resource":{"addr":"test.x"}}}
{"type":"apply_complete","hook":{"action":"create","resource":{"addr":"test.x"}}}
{"type":"apply_errored","hook":{"action":"secret","resource":{"addr":"test.y\u001b\n"}}}
{"type":"change_summary","changes":{"add":1,"change":0,"remove":1}}`
	var got []ResourceEvent
	ok, err := readEvents(strings.NewReader(raw), func(string) {}, &Outcome{}, func(e ResourceEvent) { got = append(got, e) })
	if err != nil || !ok || !slices.Equal(got, []ResourceEvent{
		{"resource_drift", "test.x", "update"}, {"planned_change", "test.x", "replace"},
		{"apply_complete", "test.x", "delete"}, {"apply_progress", "test.x", "create"},
		{"apply_complete", "test.x", "create"}, {"apply_errored", "test.y  ", "unknown"},
	}) || got[1].Line() != "replace  test.x" {
		t.Fatal(got, ok, err)
	}
}

func TestGraphKeepsCheckedBlockReferencesOutOfApplyChanges(t *testing.T) {
	g := projectRunGraph([]byte(`{
	 "resource_changes":[
	  {"address":"test.base","change":{"actions":["no-op"]}},
	  {"address":"test.worker","change":{"actions":["create"],"after":{"test":null,"other":1}}}
	 ],
	 "configuration":{"root_module":{"resources":[{"address":"test.worker","depends_on":["test.base"]}]}}
	}`))
	if g == nil || len(g.Changes) != 1 || !slices.Equal(g.Changes[0].Fields, []string{"other"}) ||
		!slices.Equal(g.Edges, []GraphEdge{{From: "test.base", To: "test.worker"}}) {
		t.Fatal(g)
	}
}

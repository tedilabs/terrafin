package terraform

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// RunGraph is the projection that can outlive a saved plan. Edges describe
// references between configuration blocks, never inferred execution times.
type RunGraph struct {
	Changes []ResourceChange
	Edges   []GraphEdge
}

type ResourceChange struct {
	Address, Action string
	Fields          []string
	PreviousAddress string `json:",omitempty"`
}

var instanceKey = regexp.MustCompile(`\[(?:"(?:\\.|[^"\\])*"|[0-9]+)\]`)

// BlockAddress removes indexes without splitting dots or brackets in a key.
func BlockAddress(address string) string {
	return instanceKey.ReplaceAllString(address, "")
}

// Only the runner that produced the plan can project it. Reading the plan
// file needs no graph command against the production backend. A replacement
// review needs the projected actions even when the graph is never opened.
func (r Runner) runGraph(ctx context.Context, v *Review, file string) *RunGraph {
	if v.Job.Action != Replace {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	data, err := r.capture(ctx, v.work, v.Job.Target.Workspace, "show", "-json", file)
	if err != nil {
		return nil
	}
	defer clear(data)
	return projectRunGraph(data)
}

type resourceDelta struct {
	Address         string
	PreviousAddress string `json:"previous_address"`
	Change          struct {
		Actions       []string
		Importing     *struct{}
		Before, After map[string]json.RawMessage
		Unknown       json.RawMessage `json:"after_unknown"`
	}
}

func (d resourceDelta) action() string {
	if d.Change.Importing != nil {
		return "import"
	}
	action := strings.Join(d.Change.Actions, "/")
	if d.PreviousAddress != "" && action == "no-op" {
		return "move"
	}
	switch action {
	case "no-op", "create", "read", "update", "delete", "forget", "delete/create", "create/delete", "create/forget":
		return action
	}
	return "unknown"
}

// Keep top-level schema names only. Nested map keys, replacement paths,
// before/after values and arbitrary provider data must not reach history.
func (d resourceDelta) fields() []string {
	delta := d.Change
	changed := map[string]bool{}
	for name, before := range delta.Before {
		if after := delta.After[name]; after == nil && string(before) != "null" {
			changed[name] = true
		}
	}
	for name, after := range delta.After {
		if before := delta.Before[name]; !bytes.Equal(after, before) && (before != nil || string(after) != "null") {
			changed[name] = true
		}
	}
	var unknown map[string]json.RawMessage
	if json.Unmarshal(delta.Unknown, &unknown) == nil {
		for name, flag := range unknown {
			if !bytes.Equal(flag, []byte("false")) {
				changed[name] = true
			}
		}
	}
	for key := range changed {
		if !hclsyntax.ValidIdentifier(key) {
			delete(changed, key)
		}
	}
	return slices.Sorted(maps.Keys(changed))
}

type planExpression struct{ References []string }

type planModule struct {
	Resources []struct {
		Address     string
		Expressions map[string]any
		Depends     []string       `json:"depends_on"`
		Count       planExpression `json:"count_expression"`
		Each        planExpression `json:"for_each_expression"`
	}
	Calls map[string]struct {
		Module      *planModule
		Expressions map[string]planExpression
	} `json:"module_calls"`
	Outputs map[string]struct{ Expression planExpression }
}

// Nested provider blocks can be single objects, maps or lists. Never
// interpret a key named "references" inside a literal value.
func expressionRefs(expr any) []string {
	var refs []string
	switch e := expr.(type) {
	case map[string]any:
		for k, v := range e {
			if k == "constant_value" {
				continue
			}
			if k == "references" {
				items, _ := v.([]any)
				for _, item := range items {
					if ref, ok := item.(string); ok {
						refs = append(refs, ref)
					}
				}
			} else {
				refs = append(refs, expressionRefs(v)...)
			}
		}
	case []any:
		for _, v := range e {
			refs = append(refs, expressionRefs(v)...)
		}
	}
	return refs
}

// Follow only paths present in the plan's configuration. Local expressions
// or provider-internal ordering can be absent. A saved operation graph
// remains available separately for a pending review.
func (m planModule) references(prefix string, deps map[string][]string) {
	link := func(to string, refs []string) {
		for _, ref := range refs {
			deps[to] = append(deps[to], prefix+BlockAddress(ref))
		}
	}
	for _, res := range m.Resources {
		id := prefix + res.Address
		link(id, res.Depends)
		link(id, res.Count.References)
		link(id, res.Each.References)
		link(id, expressionRefs(res.Expressions))
	}
	for name, output := range m.Outputs {
		link(prefix+name, output.Expression.References)
	}
	for name, call := range m.Calls {
		child := prefix + "module." + name + "."
		for input, value := range call.Expressions {
			link(child+"var."+input, value.References)
		}
		if call.Module != nil {
			call.Module.references(child, deps)
		}
	}
}

func projectRunGraph(data []byte) *RunGraph {
	var plan struct {
		Changes []resourceDelta `json:"resource_changes"`
		Config  struct {
			Root planModule `json:"root_module"`
		} `json:"configuration"`
	}
	if json.Unmarshal(data, &plan) != nil {
		return nil
	}
	g := &RunGraph{}
	visible := map[string]string{}
	for _, d := range plan.Changes {
		if d.Address == "" {
			continue
		}
		// Refreshed but unchanged blocks can connect two reported steps.
		block := BlockAddress(d.Address)
		visible[block] = block
		if action := d.action(); action != "no-op" {
			g.Changes = append(g.Changes, ResourceChange{Address: d.Address, Action: action, Fields: d.fields(), PreviousAddress: d.PreviousAddress})
		}
	}
	deps := map[string][]string{}
	plan.Config.Root.references("", deps)
	for _, refs := range deps {
		slices.Sort(refs)
	}
	g.Edges = projectedEdges(deps, visible)
	return g
}

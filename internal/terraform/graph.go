package terraform

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"gonum.org/v1/gonum/graph/formats/dot"
	"gonum.org/v1/gonum/graph/formats/dot/ast"
)

// Graph contains display metadata only. Keep full identifiers separate from
// labels, which may repeat across modules, projects or workspace aliases.
type Graph struct {
	Nodes         []GraphNode
	Edges         []GraphEdge
	Focus, Notice string
}

type GraphNode struct {
	ID, Label, Kind, Detail string
}

// From is the prerequisite (or parent), To the consumer (or child).
type GraphEdge struct {
	From, To, Detail string
}

var errGraph = errors.New("cannot read Terraform graph output")

// Terraform emits both subgraphs and nodes that appear only in an edge.
// Never use a label as an ID. Plan labels omit instance keys.
func graphDependencies(raw []byte) (map[string][]string, error) {
	f, err := dot.ParseBytes(raw)
	if err != nil || len(f.Graphs) != 1 || !f.Graphs[0].Directed {
		return nil, errGraph
	}
	deps := map[string][]string{}
	node := func(v ast.Vertex) string {
		n, ok := v.(*ast.Node)
		if !ok {
			return ""
		}
		id := n.ID
		if strings.HasPrefix(id, `"`) {
			var err error
			if id, err = strconv.Unquote(id); err != nil {
				return ""
			}
		}
		id = strings.TrimPrefix(id, "[root] ")
		if _, ok := deps[id]; !ok {
			deps[id] = nil
		}
		return id
	}
	var walk func([]ast.Stmt) error
	walk = func(stmts []ast.Stmt) error {
		for _, s := range stmts {
			switch part := s.(type) {
			case *ast.Subgraph:
				if err := walk(part.Stmts); err != nil {
					return err
				}
			case *ast.NodeStmt:
				if node(part.Node) == "" {
					return errGraph
				}
			case *ast.EdgeStmt:
				from := node(part.From)
				for e := part.To; e != nil; e = e.To {
					to := node(e.Vertex)
					if from == "" || to == "" || !e.Directed {
						return errGraph
					}
					deps[from] = append(deps[from], to)
					from = to
				}
			}
		}
		return nil
	}
	return deps, walk(f.Graphs[0].Stmts)
}

// With a saved plan, follow the evaluation graph through expansion, variable
// and output nodes to the next changed instance. Terraform draws edges in
// the opposite direction from the prerequisite-first terminal view.
func dependencyGraph(raw []byte, changes map[string]string) (Graph, error) {
	deps, err := graphDependencies(raw)
	if err != nil {
		return Graph{}, err
	}
	var g Graph
	visible := map[string]string{}
	nodes := map[string]string{}
	if changes == nil {
		for id := range deps {
			visible[id] = id
			nodes[id] = ""
		}
	} else {
		for id, action := range changes {
			if action != "no-op" {
				nodes[id] = action
			}
		}
		for id := range deps {
			addr := strings.TrimSuffix(id, " (destroy)")
			if _, ok := nodes[addr]; ok {
				visible[id] = addr
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(nodes)) {
		g.Nodes = append(g.Nodes, GraphNode{ID: id, Label: id, Kind: nodes[id]})
	}
	g.Edges = projectedEdges(deps, visible)
	return g, nil
}

func projectedEdges(deps map[string][]string, visible map[string]string) []GraphEdge {
	var result []GraphEdge
	edges := map[GraphEdge]bool{}
	for _, start := range slices.Sorted(maps.Keys(visible)) {
		seen := map[string]bool{}
		stack := slices.Clone(deps[start])
		for len(stack) > 0 {
			id := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if seen[id] {
				continue
			}
			seen[id] = true
			if addr := visible[id]; addr != "" {
				e := GraphEdge{From: addr, To: visible[start]}
				if e.From != e.To && !edges[e] {
					result = append(result, e)
					edges[e] = true
				}
				continue
			}
			stack = append(stack, deps[id]...)
		}
	}
	return result
}

package main

import (
	"cmp"
	"slices"
)

// Dependency types used by bd. See `bd dep --help`.
const (
	depParentChild = "parent-child"
	depBlocks      = "blocks"
	depRelatesTo   = "relates-to"
)

// graphNodeData is the "data" object of a Cytoscape.js node.
type graphNodeData struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Status    string `json:"status"`
	Priority  int    `json:"priority"`
	IssueType string `json:"issue_type"`
	Assignee  string `json:"assignee,omitempty"`
	// Parent makes the node a child of a compound (epic) node.
	Parent string   `json:"parent,omitempty"`
	Labels []string `json:"labels,omitempty"`
}

// graphEdgeData is the "data" object of a Cytoscape.js edge.
type graphEdgeData struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Target string `json:"target"`
	Type   string `json:"type"`
}

type graphNode struct {
	Data graphNodeData `json:"data"`
}

type graphEdge struct {
	Data graphEdgeData `json:"data"`
}

// issueGraph is the Cytoscape.js "elements" document served by /graph.
type issueGraph struct {
	Nodes []graphNode `json:"nodes"`
	Edges []graphEdge `json:"edges"`
}

// buildIssueGraph converts bd issues into Cytoscape elements.
//
// Parent-child links become compound-node nesting rather than edges. A
// "blocks" dependency (issue depends on blocker) becomes an edge from the
// blocker to the blocked issue, so arrows point in execution order.
// Symmetric "relates-to" links are emitted once. Links to issues outside the
// input set are dropped, since Cytoscape rejects dangling edges.
func buildIssueGraph(issues []issue) issueGraph {
	present := make(map[string]bool, len(issues))
	for _, is := range issues {
		present[is.ID] = true
	}

	g := issueGraph{Nodes: []graphNode{}, Edges: []graphEdge{}}
	seenEdges := make(map[string]bool)
	for _, is := range issues {
		node := graphNodeData{
			ID:        is.ID,
			Label:     is.Title,
			Status:    is.Status,
			Priority:  is.Priority,
			IssueType: is.IssueType,
			Assignee:  is.Assignee,
			Labels:    slices.Clone(is.Labels),
		}
		if present[is.Parent] {
			node.Parent = is.Parent
		}
		g.Nodes = append(g.Nodes, graphNode{Data: node})

		for _, dep := range is.Dependencies {
			if dep.Type == depParentChild || !present[dep.DependsOnID] || dep.DependsOnID == is.ID {
				continue
			}
			// The issue depends on DependsOnID, so work flows from it.
			source, target := dep.DependsOnID, is.ID
			if dep.Type == depRelatesTo && source > target {
				source, target = target, source // Canonical order for dedup.
			}
			id := dep.Type + ":" + source + "->" + target
			if seenEdges[id] {
				continue
			}
			seenEdges[id] = true
			g.Edges = append(g.Edges, graphEdge{Data: graphEdgeData{
				ID:     id,
				Source: source,
				Target: target,
				Type:   dep.Type,
			}})
		}
	}

	slices.SortFunc(g.Nodes, func(a, b graphNode) int { return cmp.Compare(a.Data.ID, b.Data.ID) })
	slices.SortFunc(g.Edges, func(a, b graphEdge) int { return cmp.Compare(a.Data.ID, b.Data.ID) })
	return g
}

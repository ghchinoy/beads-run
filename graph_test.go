package main

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestBuildIssueGraph(t *testing.T) {
	// Mirrors real `bd list --all --json` output (bd v1.3.1): parent-child is
	// stored on the child, "blocks" on the blocked issue, and relates-to on
	// both sides.
	issues := []issue{
		{ID: "demo-1", Title: "Epic", Status: "open", Priority: 1, IssueType: "epic"},
		{
			ID: "demo-1.1", Title: "A", Status: "in_progress", Priority: 2, IssueType: "task",
			Assignee: "ada", Parent: "demo-1",
			Labels: []string{"surface:local-only", "verify:cloud-gated"},
			Dependencies: []issueDependency{
				{IssueID: "demo-1.1", DependsOnID: "demo-1", Type: depParentChild},
				{IssueID: "demo-1.1", DependsOnID: "demo-9", Type: depRelatesTo},
			},
		},
		{
			ID: "demo-1.2", Title: "B", Status: "open", Priority: 0, IssueType: "task", Parent: "demo-1",
			Dependencies: []issueDependency{
				{IssueID: "demo-1.2", DependsOnID: "demo-1", Type: depParentChild},
				{IssueID: "demo-1.2", DependsOnID: "demo-1.1", Type: depBlocks},
				{IssueID: "demo-1.2", DependsOnID: "missing-1", Type: depBlocks},
			},
		},
		{
			ID: "demo-9", Title: "Bug", Status: "closed", Priority: 3, IssueType: "bug",
			Parent: "filtered-out-epic",
			Dependencies: []issueDependency{
				{IssueID: "demo-9", DependsOnID: "demo-1.1", Type: depRelatesTo},
			},
		},
	}

	want := issueGraph{
		Nodes: []graphNode{
			{Data: graphNodeData{ID: "demo-1", Label: "Epic", Status: "open", Priority: 1, IssueType: "epic"}},
			{Data: graphNodeData{ID: "demo-1.1", Label: "A", Status: "in_progress", Priority: 2, IssueType: "task", Assignee: "ada", Parent: "demo-1", Labels: []string{"surface:local-only", "verify:cloud-gated"}}},
			{Data: graphNodeData{ID: "demo-1.2", Label: "B", Status: "open", Priority: 0, IssueType: "task", Parent: "demo-1"}},
			{Data: graphNodeData{ID: "demo-9", Label: "Bug", Status: "closed", Priority: 3, IssueType: "bug"}},
		},
		Edges: []graphEdge{
			{Data: graphEdgeData{ID: "blocks:demo-1.1->demo-1.2", Source: "demo-1.1", Target: "demo-1.2", Type: depBlocks}},
			{Data: graphEdgeData{ID: "relates-to:demo-1.1->demo-9", Source: "demo-1.1", Target: "demo-9", Type: depRelatesTo}},
		},
	}
	got := buildIssueGraph(issues)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("buildIssueGraph(%d issues) mismatch (-want +got):\n%s", len(issues), diff)
	}
}

func TestBuildIssueGraph_Empty(t *testing.T) {
	got := buildIssueGraph(nil)
	// Non-nil slices so the JSON is [] rather than null, which Cytoscape needs.
	if got.Nodes == nil || got.Edges == nil {
		t.Errorf("buildIssueGraph(nil) = %+v, want non-nil empty slices", got)
	}
}

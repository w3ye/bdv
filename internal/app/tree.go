package app

import (
	"slices"
	"sort"

	"bdv/internal/beads"
)

// treeRow is one issue in preorder. AncestorHasNext[d] indicates that the
// ancestor at depth d has another sibling below this row; IsLast describes
// this row's own sibling branch. Roots have depth zero and no ancestors.
type treeRow struct {
	Issue           beads.Issue
	Depth           int
	AncestorHasNext []bool
	IsLast          bool
	HasChildren     bool
}

// buildTree uses only the explicit parent field, never blocking dependencies.
// Siblings (including roots) are ordered by ID, independently of load order.
// A missing parent makes an issue a root; for each cycle, the smallest-ID
// member becomes a root by dropping just its cyclic parent edge.
func buildTree(issues []beads.Issue) []treeRow {
	return buildTreeWithParents(issues, nil)
}

// buildTreeWithParents changes only the visible edges. The Issue values keep
// their original Parent, so details and @ always describe the real hierarchy.
func buildTreeWithParents(issues []beads.Issue, visibleParents map[string]string) []treeRow {
	order := make([]int, len(issues))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool { return issues[order[i]].ID < issues[order[j]].ID })

	byID := make(map[string]int, len(issues))
	for _, i := range order {
		byID[issues[i].ID] = i
	}
	parents := make([]int, len(issues))
	for i, issue := range issues {
		parents[i] = -1
		parentID := issue.Parent
		if visibleParents != nil {
			parentID = visibleParents[issue.ID]
		}
		if parentID != "" {
			if parent, exists := byID[parentID]; exists {
				parents[i] = parent
			}
		}
	}

	// Every node has at most one parent. Walk those chains once, cutting the
	// lexically smallest edge in each cycle before building child lists.
	done := make([]bool, len(issues))
	seen := make([]int, len(issues))
	position := make([]int, len(issues))
	for step, start := range order {
		if done[start] {
			continue
		}
		path := make([]int, 0)
		for node := start; node >= 0 && !done[node]; node = parents[node] {
			if seen[node] == step+1 {
				cycle := path[position[node]:]
				root := cycle[0]
				for _, member := range cycle[1:] {
					if issues[member].ID < issues[root].ID {
						root = member
					}
				}
				parents[root] = -1
				break
			}
			seen[node] = step + 1
			position[node] = len(path)
			path = append(path, node)
		}
		for _, node := range path {
			done[node] = true
		}
	}

	children := make([][]int, len(issues))
	roots := make([]int, 0)
	for _, i := range order {
		if parents[i] < 0 {
			roots = append(roots, i)
		} else {
			parent := parents[i]
			children[parent] = append(children[parent], i)
		}
	}

	type frame struct {
		index     int
		ancestors []bool
		last      bool
	}
	stack := make([]frame, 0, len(issues))
	for i := len(roots) - 1; i >= 0; i-- {
		stack = append(stack, frame{index: roots[i], last: i == len(roots)-1})
	}
	rows := make([]treeRow, 0, len(issues))
	for len(stack) > 0 {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		rows = append(rows, treeRow{
			Issue: issues[item.index], Depth: len(item.ancestors),
			AncestorHasNext: item.ancestors, IsLast: item.last,
			HasChildren: len(children[item.index]) != 0,
		})
		childNodes := children[item.index]
		for i := len(childNodes) - 1; i >= 0; i-- {
			ancestors := append(slices.Clone(item.ancestors), !item.last)
			stack = append(stack, frame{index: childNodes[i], ancestors: ancestors, last: i == len(childNodes)-1})
		}
	}
	return rows
}

// filterTree promotes a match past hidden ancestors to its nearest matching
// ancestor (or a root), without changing any source issue or its raw Parent.
func filterTree(source []treeRow, match func(beads.Issue) bool) []treeRow {
	issues := make([]beads.Issue, 0, len(source))
	parents := make(map[string]string)
	ancestors := make([]string, 0)
	for _, row := range source {
		ancestors = ancestors[:row.Depth]
		parent := ""
		if len(ancestors) != 0 {
			parent = ancestors[len(ancestors)-1]
		}
		if match(row.Issue) {
			issues = append(issues, row.Issue)
			parents[row.Issue.ID] = parent
			ancestors = append(ancestors, row.Issue.ID)
		} else {
			ancestors = append(ancestors, parent)
		}
	}
	return buildTreeWithParents(issues, parents)
}

// projectTree retains the original preorder and guides while omitting only
// descendants of collapsed branches. A leaf cannot hide anything, even if
// its ID remains in the collapsed set after a reparenting.
func projectTree(full []treeRow, collapsed map[string]bool) []treeRow {
	if len(collapsed) == 0 {
		return full
	}
	visible := make([]treeRow, 0, len(full))
	for i := 0; i < len(full); {
		visible = append(visible, full[i])
		if collapsed[full[i].Issue.ID] && i+1 < len(full) && full[i+1].Depth > full[i].Depth {
			depth := full[i].Depth
			i++
			for i < len(full) && full[i].Depth > depth {
				i++
			}
		} else {
			i++
		}
	}
	return visible
}

// visibleTreeIndex returns the row for id, or its nearest visible ancestor
// when a collapsed branch hides it. Missing/out-of-scope IDs return -1.
func visibleTreeIndex(full, visible []treeRow, id string) int {
	if id == "" {
		return -1
	}
	visibleAt, ancestor := 0, -1
	for i := range full {
		if visibleAt < len(visible) && full[i].Issue.ID == visible[visibleAt].Issue.ID {
			ancestor = visibleAt
			visibleAt++
		}
		if full[i].Issue.ID == id {
			return ancestor
		}
	}
	return -1
}

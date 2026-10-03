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
}

// buildTree uses only the explicit parent field, never blocking dependencies.
// Siblings (including roots) are ordered by ID, independently of load order.
// A missing parent makes an issue a root; for each cycle, the smallest-ID
// member becomes a root by dropping just its cyclic parent edge.
func buildTree(issues []beads.Issue) []treeRow {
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
		if issue.Parent != "" {
			if parent, exists := byID[issue.Parent]; exists {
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
		})
		childNodes := children[item.index]
		for i := len(childNodes) - 1; i >= 0; i-- {
			ancestors := append(slices.Clone(item.ancestors), !item.last)
			stack = append(stack, frame{index: childNodes[i], ancestors: ancestors, last: i == len(childNodes)-1})
		}
	}
	return rows
}

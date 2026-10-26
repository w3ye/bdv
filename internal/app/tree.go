package app

import (
	"cmp"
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
// Siblings (including roots) follow compareSiblings, independently of load
// order. A missing parent makes an issue a root; for each cycle, the
// smallest-ID member becomes a root by dropping just its cyclic parent edge.
func buildTree(issues []beads.Issue) []treeRow {
	return buildTreeWithParents(issues, nil)
}

// compareSiblings orders visible siblings by priority ascending (missing
// priority after every known priority), then creation instant descending
// (missing time after every known time; equal instants tie across zones),
// then ID ascending so remaining ties stay deterministic.
func compareSiblings(a, b beads.Issue) int {
	if (a.Priority == nil) != (b.Priority == nil) {
		if a.Priority == nil {
			return 1
		}
		return -1
	}
	if a.Priority != nil && b.Priority != nil {
		if c := cmp.Compare(*a.Priority, *b.Priority); c != 0 {
			return c
		}
	}
	if (a.CreatedAt == nil) != (b.CreatedAt == nil) {
		if a.CreatedAt == nil {
			return 1
		}
		return -1
	}
	if a.CreatedAt != nil && b.CreatedAt != nil {
		if c := b.CreatedAt.Compare(*a.CreatedAt); c != 0 {
			return c
		}
	}
	return cmp.Compare(a.ID, b.ID)
}

// buildTreeWithParents changes only the visible edges. The Issue values keep
// their original Parent, so details and @ always describe the real hierarchy.
func buildTreeWithParents(issues []beads.Issue, visibleParents map[string]string) []treeRow {
	// Cycle normalization walks parent chains in ID order so each cycle keeps
	// its smallest-ID member as root regardless of priority or timestamps.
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
	siblingOrder := func(i, j int) int { return compareSiblings(issues[i], issues[j]) }
	slices.SortFunc(roots, siblingOrder)
	for _, list := range children {
		slices.SortFunc(list, siblingOrder)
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

// normalizedTree returns the depth-zero root and its contiguous preorder
// range containing id. It uses buildTree's normalized edges, not raw parents.
func normalizedTree(source []treeRow, id string) (string, []treeRow) {
	root := 0
	for i, row := range source {
		if row.Depth == 0 {
			root = i
		}
		if row.Issue.ID == id {
			end := i + 1
			for end < len(source) && source[end].Depth != 0 {
				end++
			}
			return source[root].Issue.ID, source[root:end]
		}
	}
	return "", nil
}

// revealedTreeScope rebuilds guides for a whole normalized tree while keeping
// each source issue's raw parent and the standard sibling ordering.
func revealedTreeScope(full, members []treeRow) []treeRow {
	eligible := make(map[string]bool, len(members))
	for _, row := range members {
		eligible[row.Issue.ID] = true
	}
	return filterTree(full, func(issue beads.Issue) bool { return eligible[issue.ID] })
}

// matchingTreeMembership retains complete normalized top-level trees when any
// member matches. Missing parents and cycles use buildTree's normalized edges.
func matchingTreeMembership(source []treeRow, match func(beads.Issue) bool) map[string]bool {
	eligible := make(map[string]bool, len(source))
	for start := 0; start < len(source); {
		end := start + 1
		matched := match(source[start].Issue)
		for end < len(source) && source[end].Depth != 0 {
			matched = matched || match(source[end].Issue)
			end++
		}
		if matched {
			for _, row := range source[start:end] {
				eligible[row.Issue.ID] = true
			}
		}
		start = end
	}
	return eligible
}

// openTreeMembership marks every issue whose depth-zero root has raw status
// open. Each qualifying root's contiguous descendant range is eligible at
// every depth, whatever its own status; other trees contribute nothing.
// Roots already follow buildTree normalization for missing parents and
// cycles, so ancestry never comes from ID prefixes or dependencies.
func openTreeMembership(source []treeRow) map[string]bool {
	eligible := make(map[string]bool, len(source))
	open := false
	for _, row := range source {
		if row.Depth == 0 {
			open = row.Issue.Status == "open"
		}
		if open {
			eligible[row.Issue.ID] = true
		}
	}
	return eligible
}

// openTreeScope intersects the open-rooted trees of the complete tree with
// the (possibly focused) source, rebuilding valid guides for the surviving
// roots. Issue values keep their raw Parent and the complete source data.
func openTreeScope(full, source []treeRow) []treeRow {
	eligible := openTreeMembership(full)
	return filterTree(source, func(issue beads.Issue) bool { return eligible[issue.ID] })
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

package app

import (
	"container/heap"
	"slices"

	"bdv/internal/beads"
)

type dependencyRow struct {
	Issue          beads.Issue
	Prerequisites  []string
	InCycle        bool
	BlockedByCycle bool
}

// dependencyOrder orders blocking prerequisites before consumers, independent
// of hierarchy and input order. Missing endpoints remain in row metadata but
// do not constrain scheduling. Issue values and their edge slices are untouched.
//
// Schedulable issues come first. The residual graph is emitted in component
// prerequisite order, with cycle members contiguous and marked separately from
// downstream blocked issues. Ready components and members use compareSiblings;
// a component's first member is its tie-breaking representative.
func dependencyOrder(visible []beads.Issue) []dependencyRow {
	n := len(visible)
	byID := make(map[string]int, n)
	for i, issue := range visible {
		byID[issue.ID] = i
	}
	rows := make([]dependencyRow, n)
	prerequisites := make([][]int, n)
	for i, issue := range visible {
		rows[i].Issue = issue
		unique := make(map[string]bool)
		for _, edge := range issue.Dependencies {
			if edge.Type == "blocks" {
				unique[edge.DependsOnID] = true
			}
		}
		for id := range unique {
			rows[i].Prerequisites = append(rows[i].Prerequisites, id)
		}
		slices.Sort(rows[i].Prerequisites)
		for _, id := range rows[i].Prerequisites {
			if target, exists := byID[id]; exists {
				prerequisites[i] = append(prerequisites[i], target)
			}
		}
	}

	// Tarjan's components distinguish real cycles from nodes merely waiting
	// on one. Collapsing them also preserves edges between residual cycles.
	indices := make([]int, n)
	low := make([]int, n)
	onStack := make([]bool, n)
	componentOf := make([]int, n)
	var stack []int
	var components [][]int
	nextIndex := 0
	var visit func(int)
	visit = func(node int) {
		nextIndex++
		indices[node], low[node] = nextIndex, nextIndex
		stack = append(stack, node)
		onStack[node] = true
		for _, target := range prerequisites[node] {
			if indices[target] == 0 {
				visit(target)
				low[node] = min(low[node], low[target])
			} else if onStack[target] {
				low[node] = min(low[node], indices[target])
			}
		}
		if low[node] != indices[node] {
			return
		}
		var members []int
		for {
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[last] = false
			componentOf[last] = len(components)
			members = append(members, last)
			if last == node {
				break
			}
		}
		slices.SortFunc(members, func(a, b int) int {
			return compareSiblings(visible[a], visible[b])
		})
		components = append(components, members)
	}
	for i := range visible {
		if indices[i] == 0 {
			visit(i)
		}
	}

	cyclic := make([]bool, len(components))
	pending := make([]int, len(components))
	consumers := make([][]int, len(components))
	for component, members := range components {
		cyclic[component] = len(members) > 1
	}
	edges := make(map[[2]int]bool)
	for node, targets := range prerequisites {
		consumer := componentOf[node]
		for _, target := range targets {
			prerequisite := componentOf[target]
			if consumer == prerequisite {
				cyclic[consumer] = cyclic[consumer] || node == target
				continue
			}
			edge := [2]int{consumer, prerequisite}
			if !edges[edge] {
				edges[edge] = true
				pending[consumer]++
				consumers[prerequisite] = append(consumers[prerequisite], consumer)
			}
		}
	}

	ready := &dependencyReadyHeap{less: func(a, b int) bool {
		return compareSiblings(visible[components[a][0]], visible[components[b][0]]) < 0
	}}
	emitted := make([]bool, len(components))
	result := make([]dependencyRow, 0, n)
	// The first pass excludes cycles, so all ordinarily schedulable issues
	// precede even a higher-priority cycle. The second drains the residual DAG.
	for _, residual := range []bool{false, true} {
		for component := range components {
			if !emitted[component] && pending[component] == 0 && (residual || !cyclic[component]) {
				heap.Push(ready, component)
			}
		}
		for ready.Len() > 0 {
			component := heap.Pop(ready).(int)
			emitted[component] = true
			for _, member := range components[component] {
				row := rows[member]
				row.InCycle = cyclic[component]
				row.BlockedByCycle = residual && !row.InCycle
				result = append(result, row)
			}
			for _, consumer := range consumers[component] {
				pending[consumer]--
				if pending[consumer] == 0 && (residual || !cyclic[consumer]) {
					heap.Push(ready, consumer)
				}
			}
		}
	}
	return result
}

// dependencyReadyHeap keeps choosing the best currently ready component,
// including those made ready by the immediately preceding emission.
type dependencyReadyHeap struct {
	values []int
	less   func(int, int) bool
}

func (h dependencyReadyHeap) Len() int           { return len(h.values) }
func (h dependencyReadyHeap) Less(i, j int) bool { return h.less(h.values[i], h.values[j]) }
func (h dependencyReadyHeap) Swap(i, j int)      { h.values[i], h.values[j] = h.values[j], h.values[i] }
func (h *dependencyReadyHeap) Push(value any)    { h.values = append(h.values, value.(int)) }
func (h *dependencyReadyHeap) Pop() any {
	last := h.values[len(h.values)-1]
	h.values = h.values[:len(h.values)-1]
	return last
}

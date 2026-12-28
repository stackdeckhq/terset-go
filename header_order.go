package terset

import "container/heap"

type intHeap []int

func (h intHeap) Len() int           { return len(h) }
func (h intHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h intHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *intHeap) Push(x any)        { *h = append(*h, x.(int)) }
func (h *intHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// headerOrder returns one header that every row's own key order fits, or nil.
// When several fields may come next, the one seen first wins.
func headerOrder(rows []*Object) []string {
	if len(rows) < 2 {
		return nil
	}
	var fields []string
	positions := map[string]int{}
	var followers [][]int
	var waiting []int
	for _, row := range rows {
		previous := -1
		for _, m := range row.ordered() {
			index, ok := positions[m.Key]
			if !ok {
				index = len(fields)
				fields = append(fields, m.Key)
				positions[m.Key] = index
				followers = append(followers, nil)
				waiting = append(waiting, 0)
			}
			if previous >= 0 {
				followers[previous] = append(followers[previous], index)
				waiting[index]++
			}
			previous = index
		}
	}
	if len(fields) == 0 {
		return nil
	}
	ready := &intHeap{}
	for index, w := range waiting {
		if w == 0 {
			*ready = append(*ready, index) // ascending, so already a heap
		}
	}
	order := make([]string, 0, len(fields))
	for ready.Len() > 0 {
		index := heap.Pop(ready).(int)
		order = append(order, fields[index])
		for _, next := range followers[index] {
			waiting[next]--
			if waiting[next] == 0 {
				heap.Push(ready, next)
			}
		}
	}
	if len(order) != len(fields) {
		return nil
	}
	return order
}

package server

import "sort"

// legacySort reproduces the pre-1.19 Go quicksort used by the original
// acServer for result ordering. Go's pdqsort is not wire-compatible when many
// results have the same no-lap sentinel.
func legacySort(data sort.Interface) {
	n := data.Len()
	if n <= 1 {
		return
	}
	legacyQuickSort(data, 0, n, legacyMaxDepth(n))
}

func legacyInsertionSort(data sort.Interface, a, b int) {
	for i := a + 1; i < b; i++ {
		for j := i; j > a && data.Less(j, j-1); j-- {
			data.Swap(j, j-1)
		}
	}
}

func legacySiftDown(data sort.Interface, lo, hi, first int) {
	root := lo
	for {
		child := 2*root + 1
		if child >= hi {
			break
		}
		if child+1 < hi && data.Less(first+child, first+child+1) {
			child++
		}
		if !data.Less(first+root, first+child) {
			return
		}
		data.Swap(first+root, first+child)
		root = child
	}
}

func legacyHeapSort(data sort.Interface, a, b int) {
	first := a
	lo := 0
	hi := b - a
	for i := (hi - 1) / 2; i >= 0; i-- {
		legacySiftDown(data, i, hi, first)
	}
	for i := hi - 1; i >= 0; i-- {
		data.Swap(first, first+i)
		legacySiftDown(data, lo, i, first)
	}
}

func legacyMedianOfThree(data sort.Interface, m1, m0, m2 int) {
	if data.Less(m1, m0) {
		data.Swap(m1, m0)
	}
	if data.Less(m2, m1) {
		data.Swap(m2, m1)
		if data.Less(m1, m0) {
			data.Swap(m1, m0)
		}
	}
}

func legacySwapRange(data sort.Interface, a, b, n int) {
	for i := 0; i < n; i++ {
		data.Swap(a+i, b+i)
	}
}

func legacyDoPivot(data sort.Interface, lo, hi int) (int, int) {
	m := int(uint(lo+hi) >> 1)
	if hi-lo > 40 {
		s := (hi - lo) / 8
		legacyMedianOfThree(data, lo, lo+s, lo+2*s)
		legacyMedianOfThree(data, m, m-s, m+s)
		legacyMedianOfThree(data, hi-1, hi-1-s, hi-1-2*s)
	}
	legacyMedianOfThree(data, lo, m, hi-1)

	pivot := lo
	a, c := lo+1, hi-1
	for ; a < c && data.Less(a, pivot); a++ {
	}
	b := a
	for {
		for ; b < c && !data.Less(pivot, b); b++ {
		}
		for ; b < c && data.Less(pivot, c-1); c-- {
		}
		if b >= c {
			break
		}
		data.Swap(b, c-1)
		b++
		c--
	}

	protect := hi-c < 5
	if !protect && hi-c < (hi-lo)/4 {
		dups := 0
		if !data.Less(pivot, hi-1) {
			data.Swap(c, hi-1)
			c++
			dups++
		}
		if !data.Less(b-1, pivot) {
			b--
			dups++
		}
		if !data.Less(m, pivot) {
			data.Swap(m, b-1)
			b--
			dups++
		}
		protect = dups > 1
	}
	if protect {
		for {
			for ; a < b && !data.Less(b-1, pivot); b-- {
			}
			for ; a < b && data.Less(a, pivot); a++ {
			}
			if a >= b {
				break
			}
			data.Swap(a, b-1)
			a++
			b--
		}
	}
	data.Swap(pivot, b-1)
	return b - 1, c
}

func legacyQuickSort(data sort.Interface, a, b, maxDepth int) {
	for b-a > 12 {
		if maxDepth == 0 {
			legacyHeapSort(data, a, b)
			return
		}
		maxDepth--
		mlo, mhi := legacyDoPivot(data, a, b)
		if mlo-a < b-mhi {
			legacyQuickSort(data, a, mlo, maxDepth)
			a = mhi
		} else {
			legacyQuickSort(data, mhi, b, maxDepth)
			b = mlo
		}
	}
	if b-a > 1 {
		for i := a + 6; i < b; i++ {
			if data.Less(i, i-6) {
				data.Swap(i, i-6)
			}
		}
		legacyInsertionSort(data, a, b)
	}
}

func legacyMaxDepth(n int) int {
	depth := 0
	for i := n; i > 0; i >>= 1 {
		depth++
	}
	return depth * 2
}

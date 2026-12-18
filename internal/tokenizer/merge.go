package tokenizer

import "math"

// Use the library for small pieces. For long pieces a linear scan and splice
// per merge can take quadratic time. The switch never changes how text splits.
const longPieceBytes = 256

// MaxInputBytes and every embedded vocabulary rank fit comfortably in int32.
type mergePair struct {
	rank, start int32
}

const noMerge = math.MaxInt32

// The reference scans from left to right and takes the first minimum.
func bestPair(a, b mergePair) mergePair {
	if a.rank < b.rank || a.rank == b.rank && a.start < b.start {
		return a
	}
	return b
}

// The last n entries are leaves indexed by original byte offset. Each parent
// holds the best of its children. Equal ranks need the offset tie-break even
// when the leaves are at different depths.
type mergeTree []mergePair

func (tree mergeTree) update(start, rank int32) {
	pair := mergePair{rank, start}
	for i := len(tree)/2 + int(start); tree[i] != pair; i /= 2 {
		tree[i] = pair
		if i == 1 {
			break
		}
		pair = bestPair(pair, tree[i^1])
	}
}

// mergeLongPiece merges one complete pre-tokenizer match. The links start
// one byte apart, even within a UTF-8 character. Merging removes one boundary
// and changes at most two adjacent pairs, each in O(log n) time.
func (e *textEncoding) mergeLongPiece(piece string, yield func(int) bool) bool {
	type boundary struct{ prev, next int32 }
	n := int32(len(piece))
	links := make([]boundary, n+1)
	for i := range links {
		links[i] = boundary{int32(i) - 1, int32(i) + 1}
	}
	rank := func(start int32) int32 {
		if middle := links[start].next; middle < n {
			if id, ok := e.ranks[piece[start:links[middle].next]]; ok {
				return int32(id)
			}
		}
		return noMerge
	}

	tree := make(mergeTree, 2*n)
	for i := range n {
		tree[n+i] = mergePair{rank(i), i}
	}
	for i := n - 1; i > 0; i-- {
		tree[i] = bestPair(tree[2*i], tree[2*i+1])
	}
	for tree[1].rank != noMerge {
		left := tree[1].start
		middle := links[left].next
		right := links[middle].next
		links[left].next, links[right].prev = right, left
		tree.update(middle, noMerge)
		tree.update(left, rank(left))
		if prev := links[left].prev; prev >= 0 {
			tree.update(prev, rank(prev))
		}
	}
	for i := int32(0); i < n; i = links[i].next {
		id, ok := e.ranks[piece[i:links[i].next]]
		if !ok || !yield(id) {
			return false
		}
	}
	return true
}

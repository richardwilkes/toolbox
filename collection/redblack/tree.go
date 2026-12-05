// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package redblack

// Tree implements a red-black tree: https://en.wikipedia.org/wiki/Red–black_tree
type Tree[K, V any] struct {
	root    *node[K, V]
	compare func(a, b K) int
	count   int
}

// New creates a new red-black tree.
func New[K, V any](compareFunc func(a, b K) int) *Tree[K, V] {
	return &Tree[K, V]{compare: compareFunc}
}

// Empty returns true if the tree is empty.
func (t *Tree[K, V]) Empty() bool {
	return t.count == 0
}

// Count returns the number of nodes in the tree.
func (t *Tree[K, V]) Count() int {
	return t.count
}

// Get returns the first value that matches the given key.
func (t *Tree[K, V]) Get(key K) (value V, exists bool) {
	if n := t.root.find(t.compare, key); n != nil {
		return n.value, true
	}
	return value, false
}

// First returns the first value in the tree.
func (t *Tree[K, V]) First() (value V, exists bool) {
	n := t.root
	if n == nil {
		return value, false
	}
	for n.left != nil {
		n = n.left
	}
	return n.value, true
}

// Last returns the last value in the tree.
func (t *Tree[K, V]) Last() (value V, exists bool) {
	n := t.root
	if n == nil {
		return value, false
	}
	for n.right != nil {
		n = n.right
	}
	return n.value, true
}

// Dump prints a text version of the tree to stdout for debugging.
func (t *Tree[K, V]) Dump() {
	t.root.dump(0, "")
}

// Traverse the tree in order, calling visitorFunc for each node. Traversal stops if visitorFunc returns false.
// visitorFunc may modify the tree: nodes removed before they are reached are not visited, while inserted nodes may or
// may not be.
func (t *Tree[K, V]) Traverse(visitorFunc func(key K, value V) bool) {
	t.walk(t.root.leftmost(), false, visitorFunc)
}

// TraverseStartingAt calls visitorFunc, in order, for each node whose key is equal to or greater than key. Traversal
// stops if visitorFunc returns false. visitorFunc may modify the tree: nodes removed before they are reached are not
// visited, while inserted nodes may or may not be.
func (t *Tree[K, V]) TraverseStartingAt(key K, visitorFunc func(key K, value V) bool) {
	t.walk(t.root.ceiling(t.compare, key), false, visitorFunc)
}

// ReverseTraverse traverses the tree in reverse order, calling visitorFunc for each node. Traversal stops if
// visitorFunc returns false. visitorFunc may modify the tree: nodes removed before they are reached are not visited,
// while inserted nodes may or may not be.
func (t *Tree[K, V]) ReverseTraverse(visitorFunc func(key K, value V) bool) {
	t.walk(t.root.rightmost(), true, visitorFunc)
}

// ReverseTraverseStartingAt calls visitorFunc, in reverse order, for each node whose key is equal to or less than
// key. Traversal stops if visitorFunc returns false. visitorFunc may modify the tree: nodes removed before they are
// reached are not visited, while inserted nodes may or may not be.
func (t *Tree[K, V]) ReverseTraverseStartingAt(key K, visitorFunc func(key K, value V) bool) {
	t.walk(t.root.floor(t.compare, key, true), true, visitorFunc)
}

// walk calls visitorFunc for n and each node after it, in reverse order if reverse is true, until visitorFunc returns
// false.
func (t *Tree[K, V]) walk(n *node[K, V], reverse bool, visitorFunc func(key K, value V) bool) {
	for n != nil {
		next := n.step(reverse)
		if !visitorFunc(n.key, n.value) {
			return
		}
		if next != nil && !t.contains(next) {
			// visitorFunc removed next, so find what now follows n.
			switch {
			case t.contains(n):
				next = n.step(reverse)
			case reverse:
				// Remove takes the first node with a matching key, so any others with n's key follow it and have been
				// passed.
				next = t.root.floor(t.compare, n.key, false)
			default:
				// Remove takes the first node with a matching key, so any others with n's key follow it and have yet
				// to be reached.
				next = t.root.ceiling(t.compare, n.key)
			}
		}
		n = next
	}
}

// contains returns true if n has not been removed from the tree.
func (t *Tree[K, V]) contains(n *node[K, V]) bool {
	return n.parent != nil || t.root == n
}

// Insert a node into the tree.
func (t *Tree[K, V]) Insert(key K, value V) {
	n := &node[K, V]{key: key, value: value}
	cur := t.root
	for cur != nil {
		n.parent = cur
		if t.compare(key, cur.key) < 0 {
			cur = cur.left
		} else {
			cur = cur.right
		}
	}
	if n.parent == nil {
		t.root = n
	} else {
		if t.compare(key, n.parent.key) < 0 {
			n.parent.left = n
		} else {
			n.parent.right = n
		}
	}
	if n.parent != nil {
		parent := n.parent
		grandParent := parent.parent
		for grandParent != nil && parent.isRed() {
			if parent == grandParent.left {
				uncle := grandParent.right
				switch {
				case uncle.isRed():
					parent.black = true
					uncle.black = true
					grandParent.black = false
					n = grandParent
					parent = n.parent
					if parent != nil {
						grandParent = parent.parent
					} else {
						grandParent = nil
					}
				case n == parent.right:
					n, parent = parent, n
					t.rotateLeft(n)
				default:
					parent.black = true
					grandParent.black = false
					t.rotateRight(grandParent)
				}
			} else {
				uncle := grandParent.left
				switch {
				case uncle.isRed():
					parent.black = true
					uncle.black = true
					grandParent.black = false
					n = grandParent
					parent = n.parent
					if parent != nil {
						grandParent = parent.parent
					} else {
						grandParent = nil
					}
				case n == parent.left:
					n, parent = parent, n
					t.rotateRight(n)
				default:
					parent.black = true
					grandParent.black = false
					t.rotateLeft(grandParent)
				}
			}
		}
	}
	t.root.black = true
	t.count++
}

func (t *Tree[K, V]) rotateLeft(n *node[K, V]) {
	right := n.right
	n.right = right.left
	if right.left != nil {
		n.right.parent = n
	}
	right.parent = n.parent
	if n.parent != nil {
		if n.parent.left == n {
			n.parent.left = right
		} else {
			n.parent.right = right
		}
	} else {
		t.root = right
	}
	right.left = n
	n.parent = right
}

func (t *Tree[K, V]) rotateRight(n *node[K, V]) {
	left := n.left
	n.left = left.right
	if left.right != nil {
		n.left.parent = n
	}
	left.parent = n.parent
	if n.parent != nil {
		if n.parent.right == n {
			n.parent.right = left
		} else {
			n.parent.left = left
		}
	} else {
		t.root = left
	}
	left.right = n
	n.parent = left
}

// Remove a node from the tree. If the key is not unique, the first matching node in traversal order is removed.
func (t *Tree[K, V]) Remove(key K) {
	n := t.root.find(t.compare, key)
	if n == nil {
		return
	}
	if n.left != nil && n.right != nil {
		// Swap places with the successor, rather than swapping keys and values, so that a traversal holding either node
		// still holds the same key and value.
		t.swapWithSuccessor(n)
	}
	child := n.left
	if child == nil {
		child = n.right
	}
	if child == nil && n.black {
		// Rebalance with n standing in for the empty leaf it leaves behind.
		t.recolor(n)
	}
	parent := n.parent
	if child != nil {
		child.parent = parent
		if n.black {
			child.black = true
		}
	}
	switch {
	case parent == nil:
		t.root = child
	case parent.left == n:
		parent.left = child
	default:
		parent.right = child
	}
	n.parent = nil
	n.left = nil
	n.right = nil
	if t.root != nil {
		t.root.black = true
	}
	t.count--
}

// swapWithSuccessor exchanges the positions and colors of n, which must have two children, and its successor.
func (t *Tree[K, V]) swapWithSuccessor(n *node[K, V]) {
	s := n.right.leftmost()
	parent, left, right, sParent, sRight := n.parent, n.left, n.right, s.parent, s.right
	switch {
	case parent == nil:
		t.root = s
	case parent.left == n:
		parent.left = s
	default:
		parent.right = s
	}
	s.parent = parent
	s.left = left
	left.parent = s
	if sParent == n {
		s.right = n
		n.parent = s
	} else {
		s.right = right
		right.parent = s
		sParent.left = n
		n.parent = sParent
	}
	n.left = nil
	n.right = sRight
	if sRight != nil {
		sRight.parent = n
	}
	n.black, s.black = s.black, n.black
}

func (t *Tree[K, V]) recolor(n *node[K, V]) {
	for n != t.root && n.isBlack() {
		parent := n.parent
		if parent.left == n {
			sibling := parent.right
			if sibling.isRed() {
				sibling.black = true
				parent.black = false
				t.rotateLeft(parent)
				parent = n.parent
				sibling = parent.right
			}
			if sibling.left.isBlack() && sibling.right.isBlack() {
				sibling.black = false
				n = n.parent
			} else {
				if sibling.right.isBlack() {
					sibling.left.black = true
					sibling.black = false
					t.rotateRight(sibling)
					sibling = parent.right
				}
				sibling.black = parent.black
				parent.black = true
				sibling.right.black = true
				t.rotateLeft(parent)
				n = t.root
			}
		} else {
			sibling := parent.left
			if sibling.isRed() {
				sibling.black = true
				parent.black = false
				t.rotateRight(parent)
				parent = n.parent
				sibling = parent.left
			}
			if sibling.right.isBlack() && sibling.left.isBlack() {
				sibling.black = false
				n = n.parent
			} else {
				if sibling.left.isBlack() {
					sibling.right.black = true
					sibling.black = false
					t.rotateLeft(sibling)
					sibling = parent.left
				}
				sibling.black = parent.black
				parent.black = true
				sibling.left.black = true
				t.rotateRight(parent)
				n = t.root
			}
		}
	}
	n.black = true
}

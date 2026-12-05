// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package redblack

import (
	"fmt"
	"strings"
)

type node[K, V any] struct {
	key    K
	value  V
	parent *node[K, V]
	left   *node[K, V]
	right  *node[K, V]
	black  bool
}

func (n *node[K, V]) isBlack() bool {
	return n == nil || n.black
}

func (n *node[K, V]) isRed() bool {
	return n != nil && !n.black
}

func (n *node[K, V]) find(compareFunc func(a, b K) int, key K) *node[K, V] {
	if n == nil {
		return nil
	}
	result := compareFunc(key, n.key)
	switch {
	case result < 0:
		return n.left.find(compareFunc, key)
	case result > 0:
		return n.right.find(compareFunc, key)
	default:
		// Always return the left-most one in the case of multiple matches. Duplicates may be anywhere within the left
		// subtree, not just along the left-child chain, so search it recursively.
		if leftMost := n.left.find(compareFunc, key); leftMost != nil {
			return leftMost
		}
		return n
	}
}

func (n *node[K, V]) leftmost() *node[K, V] {
	if n != nil {
		for n.left != nil {
			n = n.left
		}
	}
	return n
}

func (n *node[K, V]) rightmost() *node[K, V] {
	if n != nil {
		for n.right != nil {
			n = n.right
		}
	}
	return n
}

// step returns the node that follows n in traversal order, or in reverse traversal order if reverse is true.
func (n *node[K, V]) step(reverse bool) *node[K, V] {
	if reverse {
		if n.left != nil {
			return n.left.rightmost()
		}
		for n.parent != nil && n.parent.left == n {
			n = n.parent
		}
		return n.parent
	}
	if n.right != nil {
		return n.right.leftmost()
	}
	for n.parent != nil && n.parent.right == n {
		n = n.parent
	}
	return n.parent
}

// ceiling returns the first node in traversal order whose key is equal to or greater than key.
func (n *node[K, V]) ceiling(compareFunc func(a, b K) int, key K) *node[K, V] {
	var found *node[K, V]
	for n != nil {
		if compareFunc(key, n.key) <= 0 {
			found = n
			n = n.left
		} else {
			n = n.right
		}
	}
	return found
}

// floor returns the last node in traversal order whose key is less than key, or equal to it if inclusive is true.
func (n *node[K, V]) floor(compareFunc func(a, b K) int, key K, inclusive bool) *node[K, V] {
	var found *node[K, V]
	for n != nil {
		if result := compareFunc(key, n.key); result > 0 || (inclusive && result == 0) {
			found = n
			n = n.right
		} else {
			n = n.left
		}
	}
	return found
}

func (n *node[K, V]) dump(depth int, side string) {
	if n == nil {
		return
	}
	br := "r"
	if n.black {
		br = "b"
	}
	fmt.Printf("%s%s%s%v\n", strings.Repeat("  ", depth), br, side, n.key)
	n.left.dump(depth+1, "L ")
	n.right.dump(depth+1, "R ")
}

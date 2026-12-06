// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

// Package rate provides rate limiting which supports a hierarchy of limiters, each capped by their parent.
package rate

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/richardwilkes/toolbox/v2/errs"
)

// Limiter provides a rate limiter.
type Limiter interface {
	// New returns a child limiter whose effective capacity is also capped by this limiter's. A capacity less than 1 is
	// treated as 1. If this limiter is closed, it returns itself so that chained calls report the closed state rather
	// than panicking on a nil interface.
	New(capacity int) Limiter

	// Cap returns the capacity per time period. If applyParentCaps is true, the result is also capped by every
	// ancestor's capacity.
	Cap(applyParentCaps bool) int

	// SetCap sets the capacity. A capacity less than 1 is treated as 1.
	SetCap(capacity int)

	// LastUsed returns the capacity used in the last time period.
	LastUsed() int

	// Use returns a channel that receives nil once the request is granted, or an error if it cannot be fulfilled.
	Use(amount int) <-chan error

	// UseContext is like Use, but if ctx is done before the request is granted, including before the call, the request
	// is withdrawn without consuming capacity and the channel receives ctx.Err() instead.
	UseContext(ctx context.Context, amount int) <-chan error

	// Closed returns true if the limiter is closed.
	Closed() bool

	// Close this limiter and any children it may have, failing their waiting requests.
	Close()
}

type limiter struct {
	controller *controller
	parent     *limiter
	children   []*limiter
	last       int
	capacity   int
	used       int
	held       int // Largest amount grant has held back on this limiter or a descendant; 0 outside grant.
	closed     bool
}

type controller struct {
	start     time.Time // Start of the current period.
	root      *limiter
	waiting   []*request
	period    time.Duration
	lock      sync.RWMutex
	scheduled bool // A call to tick is pending.
}

type request struct {
	limiter *limiter
	done    chan error
	stop    func() bool // Unregisters the withdrawal from the request's context; nil if that context is never done.
	amount  int
}

// settle sends the request's outcome and unregisters its withdrawal. The controller lock must be held, and the request
// must be removed from the waiting list before it is released.
func (r *request) settle(err error) {
	if r.stop != nil {
		r.stop()
	}
	r.done <- err
}

// New creates a top-level rate limiter that allows 'capacity' units (bytes, for example) per 'period'. A capacity less
// than 1 is treated as 1 and a period less than 1ns is treated as 1ns. A limiter schedules work only while requests are
// waiting, so it need not be closed to release resources.
func New(capacity int, period time.Duration) Limiter {
	c := &controller{
		start:  time.Now(),
		period: max(period, 1),
	}
	l := &limiter{
		controller: c,
		capacity:   max(capacity, 1),
	}
	c.root = l
	return l
}

// advance starts a new period if the current one has ended, then grants the waiting requests that now fit, in arrival
// order, ahead of any new request. The controller lock must be held.
func (c *controller) advance() {
	if c.root.closed {
		return
	}
	elapsed := time.Since(c.start)
	if elapsed < c.period {
		return
	}
	c.start = c.start.Add(elapsed - elapsed%c.period)
	c.root.reset()
	if elapsed/c.period > 1 {
		// The period that just ended had no activity.
		c.root.reset()
	}
	c.grant()
}

// grant settles, in arrival order, the waiting requests that now fit or never can, holding back those that must wait
// behind an earlier one. The controller lock must be held.
func (c *controller) grant() {
	remaining := make([]*request, 0, len(c.waiting))
	for _, req := range c.waiting {
		if capped := req.limiter.cappedCapacity(); req.amount > capped {
			req.settle(errs.Newf("Amount (%d) is greater than capacity (%d)", req.amount, capped))
			continue
		}
		if !req.limiter.heldBack() && req.limiter.tryConsume(req.amount) {
			req.settle(nil)
			continue
		}
		remaining = append(remaining, req)
		for p := req.limiter; p != nil; p = p.parent {
			p.held = max(p.held, req.amount)
		}
	}
	for _, req := range remaining {
		for p := req.limiter; p != nil; p = p.parent {
			p.held = 0
		}
	}
	c.waiting = remaining
}

// withdraw fails req with err if it is still waiting, then grants the waiting requests that now fit, such as those that
// were queued behind it.
func (c *controller) withdraw(req *request, err error) {
	c.lock.Lock()
	defer c.lock.Unlock()
	i := slices.Index(c.waiting, req)
	if i < 0 {
		return // Already settled.
	}
	c.waiting = slices.Delete(c.waiting, i, i+1)
	req.done <- err
	c.advance()
	c.grant()
}

// schedule arranges for tick to run when the current period ends, if requests are waiting and it isn't already
// arranged. The controller lock must be held.
func (c *controller) schedule() {
	if !c.scheduled && len(c.waiting) != 0 {
		c.scheduled = true
		time.AfterFunc(time.Until(c.start.Add(c.period)), c.tick)
	}
}

func (c *controller) tick() {
	c.lock.Lock()
	c.scheduled = false
	c.advance()
	c.schedule()
	c.lock.Unlock()
}

func (l *limiter) New(capacity int) Limiter {
	l.controller.lock.Lock()
	defer l.controller.lock.Unlock()
	if l.closed {
		// Return the closed limiter itself rather than nil so that chained calls such as parent.New(n).Use(...) report
		// the closed state instead of panicking on a nil interface.
		return l
	}
	child := &limiter{
		controller: l.controller,
		parent:     l,
		capacity:   max(capacity, 1),
	}
	l.children = append(l.children, child)
	return child
}

func (l *limiter) Cap(applyParentCaps bool) int {
	l.controller.lock.RLock()
	defer l.controller.lock.RUnlock()
	if applyParentCaps {
		return l.cappedCapacity()
	}
	return l.capacity
}

// cappedCapacity returns this limiter's capacity capped by every ancestor's capacity. The controller lock must be held.
func (l *limiter) cappedCapacity() int {
	capacity := l.capacity
	for p := l.parent; p != nil; p = p.parent {
		if p.capacity < capacity {
			capacity = p.capacity
		}
	}
	return capacity
}

func (l *limiter) SetCap(capacity int) {
	l.controller.lock.Lock()
	l.capacity = max(capacity, 1)
	l.controller.advance()
	l.controller.grant()
	l.controller.lock.Unlock()
}

func (l *limiter) LastUsed() int {
	l.controller.lock.Lock()
	defer l.controller.lock.Unlock()
	l.controller.advance()
	return l.last
}

func (l *limiter) Use(amount int) <-chan error {
	return l.UseContext(context.Background(), amount)
}

func (l *limiter) UseContext(ctx context.Context, amount int) <-chan error {
	done := make(chan error, 1)
	if amount < 0 {
		done <- errs.Newf("Amount (%d) must be positive", amount)
		return done
	}
	if err := ctx.Err(); err != nil {
		done <- err
		return done
	}
	if amount == 0 {
		done <- nil
		return done
	}
	l.controller.lock.Lock()
	if l.closed {
		l.controller.lock.Unlock()
		done <- errs.New("Limiter is closed")
		return done
	}
	if capacity := l.cappedCapacity(); amount > capacity {
		l.controller.lock.Unlock()
		done <- errs.Newf("Amount (%d) is greater than capacity (%d)", amount, capacity)
		return done
	}
	l.controller.advance()
	if !l.mustWait() && l.tryConsume(amount) {
		l.controller.lock.Unlock()
		done <- nil
		return done
	}
	req := &request{
		limiter: l,
		amount:  amount,
		done:    done,
	}
	if ctx.Done() != nil {
		// AfterFunc always calls withdraw in its own goroutine, so registering it while holding the lock is safe.
		req.stop = context.AfterFunc(ctx, func() { l.controller.withdraw(req, ctx.Err()) })
	}
	l.controller.waiting = append(l.controller.waiting, req)
	l.controller.schedule()
	l.controller.lock.Unlock()
	return done
}

// mustWait reports whether an earlier request is still waiting for room in this limiter or one of its ancestors, in
// which case a new request on this limiter must queue behind it so that requests competing for the same capacity are
// granted in arrival order. The controller lock must be held.
func (l *limiter) mustWait() bool {
	for _, req := range l.controller.waiting {
		for p := req.limiter; p != nil; p = p.parent {
			if p.capacity-p.used < req.amount && p.isSelfOrAncestorOf(l) {
				return true
			}
		}
	}
	return false
}

// heldBack is mustWait for a waiting request during grant: it considers only the earlier requests grant has held back,
// in time independent of how many there are. The controller lock must be held.
func (l *limiter) heldBack() bool {
	for p := l; p != nil; p = p.parent {
		if p.held != 0 && p.capacity-p.used < p.held {
			return true
		}
	}
	return false
}

// isSelfOrAncestorOf reports whether this limiter is other or one of its ancestors.
func (l *limiter) isSelfOrAncestorOf(other *limiter) bool {
	for ; other != nil; other = other.parent {
		if other == l {
			return true
		}
	}
	return false
}

// tryConsume adds amount to the used count of this limiter and all of its ancestors if every one of them has room,
// reporting whether it did so. The controller lock must be held.
func (l *limiter) tryConsume(amount int) bool {
	available := l.capacity - l.used
	for p := l.parent; p != nil; p = p.parent {
		if pa := p.capacity - p.used; pa < available {
			available = pa
		}
	}
	if available < amount {
		return false
	}
	l.used += amount
	for p := l.parent; p != nil; p = p.parent {
		p.used += amount
	}
	return true
}

func (l *limiter) reset() {
	l.last = l.used
	l.used = 0
	for _, child := range l.children {
		child.reset()
	}
}

func (l *limiter) Closed() bool {
	l.controller.lock.RLock()
	defer l.controller.lock.RUnlock()
	return l.closed
}

func (l *limiter) Close() {
	l.controller.lock.Lock()
	if !l.closed {
		l.close()
		if l.parent != nil {
			for i, child := range l.parent.children {
				if child != l {
					continue
				}
				j := len(l.parent.children) - 1
				l.parent.children[i] = l.parent.children[j]
				l.parent.children[j] = nil
				l.parent.children = l.parent.children[:j]
				break
			}
		}
		remaining := make([]*request, 0, len(l.controller.waiting))
		for _, req := range l.controller.waiting {
			if req.limiter.closed {
				req.settle(errs.New("Limiter is closed"))
				continue
			}
			remaining = append(remaining, req)
		}
		l.controller.waiting = remaining
		l.controller.advance()
		l.controller.grant()
	}
	l.controller.lock.Unlock()
}

func (l *limiter) close() {
	l.closed = true
	for _, child := range l.children {
		child.close()
	}
}

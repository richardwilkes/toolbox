// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package softref_test

import (
	"runtime"
	"testing"
	"time"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/softref"
)

type res struct {
	released chan<- string
	key      string
}

func newRes(key string, released chan<- string) *res {
	return &res{
		key:      key,
		released: released,
	}
}

func (r *res) Key() string {
	return r.key
}

func (r *res) Release() {
	r.released <- r.key
}

func TestSoftRef(t *testing.T) {
	c := check.New(t)
	p := softref.NewPool()
	ch := make(chan string, 128)
	sr1, existed := p.NewSoftRef(newRes("1", ch))
	c.False(existed)
	_, existed = p.NewSoftRef(newRes("2", ch))
	c.False(existed)
	sr3, existed := p.NewSoftRef(newRes("3", ch))
	c.False(existed)
	r4 := newRes("4", ch)
	sr4a, existed := p.NewSoftRef(r4)
	c.False(existed)
	sr4b, existed := p.NewSoftRef(r4)
	c.True(existed)
	lookFor(c, "2", ch)
	runtime.KeepAlive(sr3)
	lookFor(c, "3", ch)
	runtime.KeepAlive(sr1)
	lookFor(c, "1", ch)
	runtime.KeepAlive(sr4a)
	lookForExpectingTimeout(c, ch)
	runtime.KeepAlive(sr4b) // Keeps a ref to r4 alive for the above call
	lookFor(c, "4", ch)
}

type inertRes struct {
	key string
}

func (r *inertRes) Key() string { return r.key }
func (r *inertRes) Release()    {}

// reentrantRes re-enters its pool from within Release by acquiring another SoftRef. This deadlocked when the finalizer
// held the pool lock across Release.
type reentrantRes struct {
	pool *softref.Pool
	done chan struct{}
	kept *softref.SoftRef // Keeps the re-entrant ref alive so it isn't finalized during the test.
	key  string
}

func (r *reentrantRes) Key() string { return r.key }

func (r *reentrantRes) Release() {
	r.kept, _ = r.pool.NewSoftRef(&inertRes{key: r.key + "-inner"})
	close(r.done)
}

func TestSoftRefReleaseReentrantNoDeadlock(t *testing.T) {
	c := check.New(t)
	p := softref.NewPool()
	done := make(chan struct{})

	// Drop the only reference so the finalizer runs Release(), which re-enters the pool.
	func() {
		sr, existed := p.NewSoftRef(&reentrantRes{pool: p, key: "reentrant", done: done})
		c.False(existed)
		runtime.KeepAlive(sr)
	}()

	deadline := time.After(5 * time.Second)
	for {
		runtime.GC()
		select {
		case <-done:
			return // Release() re-entered the pool and completed without deadlocking.
		case <-deadline:
			c.Errorf("Release() that re-entered the pool deadlocked; the finalizer held the pool lock across Release()")
			return
		case <-time.After(20 * time.Millisecond):
			// The finalizer may not have run yet; loop and GC again.
		}
	}
}

// blockingRes signals when its Release starts, then blocks until unblock is closed, then signals that it returned.
type blockingRes struct {
	started  chan struct{}
	unblock  chan struct{}
	returned chan struct{}
	key      string
}

func newBlockingRes(key string) *blockingRes {
	return &blockingRes{
		started:  make(chan struct{}),
		unblock:  make(chan struct{}),
		returned: make(chan struct{}),
		key:      key,
	}
}

func (r *blockingRes) Key() string { return r.key }

func (r *blockingRes) Release() {
	close(r.started)
	<-r.unblock
	close(r.returned)
}

// releaseUnreferenced drops the only SoftRef to r in p, then waits for r's Release to start.
func releaseUnreferenced(c check.Checker, p *softref.Pool, r *blockingRes) {
	c.Helper()
	func() {
		sr, _ := p.NewSoftRef(r)
		runtime.KeepAlive(sr)
	}()
	deadline := time.After(5 * time.Second)
	for {
		runtime.GC()
		select {
		case <-r.started:
			return
		case <-deadline:
			c.Errorf("timed out waiting for the Release of %s to start", r.key)
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestSoftRefSlowReleaseDoesNotDelayOtherPools(t *testing.T) {
	c := check.New(t)
	slow := newBlockingRes("slow")
	defer close(slow.unblock)
	releaseUnreferenced(c, softref.NewPool(), slow)

	ch := make(chan string, 1)
	func() {
		sr, _ := softref.NewPool().NewSoftRef(newRes("other", ch))
		runtime.KeepAlive(sr)
	}()
	lookFor(c, "other", ch)
}

func TestSoftRefNewSoftRefWaitsForRunningRelease(t *testing.T) {
	c := check.New(t)
	p := softref.NewPool()
	r := newBlockingRes("r")
	releaseUnreferenced(c, p, r)
	time.AfterFunc(100*time.Millisecond, func() { close(r.unblock) })
	ch := make(chan string, 1)
	_, existed := p.NewSoftRef(newRes(r.key, ch))
	select {
	case <-r.returned:
	default:
		c.Errorf("NewSoftRef returned before the running Release for its key did")
	}
	c.False(existed)
	lookFor(c, r.key, ch) // Only the new resource sends on ch, so its release shows it is the one now tracked
}

func TestSoftRefNewSoftRefKeepsResourceAwaitingRelease(t *testing.T) {
	c := check.New(t)
	p := softref.NewPool()
	blocker := newBlockingRes("blocker")
	releaseUnreferenced(c, p, blocker)

	// Drop the only SoftRef to r while blocker's Release runs, so r's Release is queued behind it.
	ch := make(chan string, 1)
	r := newRes("r", ch)
	func() {
		sr, _ := p.NewSoftRef(r)
		runtime.KeepAlive(sr)
	}()
	for range 5 {
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
	}

	time.AfterFunc(100*time.Millisecond, func() { close(blocker.unblock) })
	sr, existed := p.NewSoftRef(&inertRes{key: r.key})
	c.True(existed)
	lookForExpectingTimeout(c, ch)
	runtime.KeepAlive(sr)
	lookFor(c, r.key, ch) // Only r sends on ch, so its release shows the SoftRef kept r rather than the new resource
}

func lookFor(c check.Checker, key string, ch <-chan string) {
	c.Helper()
	runtime.GC()
	select {
	case <-time.After(time.Second):
		c.Errorf("timed out waiting for %s", key)
	case k := <-ch:
		c.Equal(key, k)
	}
}

func lookForExpectingTimeout(c check.Checker, ch <-chan string) {
	c.Helper()
	runtime.GC()
	select {
	case <-time.After(time.Second):
	case k := <-ch:
		c.Errorf("received key '%s' when none expected", k)
	}
}

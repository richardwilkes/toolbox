// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package softref

import (
	"log/slog"
	"runtime"
	"slices"
	"sync"
)

// Pool is used to track soft references to resources.
type Pool struct {
	refs      map[string]*softRef
	inFlight  *softRef // The entry whose Release is running, if any.
	released  sync.Cond
	pending   []*softRef
	lock      sync.Mutex
	releasing bool
}

// Resource is a resource tracked by a Pool.
type Resource interface {
	// Key returns a unique key for this resource. Must never change.
	Key() string
	// Release is called once no soft references to the resource remain. Calls for resources tracked by the same Pool
	// are made one at a time, in the order their last soft references were finalized. A NewSoftRef call for the same
	// key waits for Release to return, so Release must not call NewSoftRef for its own key, nor wait on anything that
	// might be doing so.
	Release()
}

// SoftRef is a soft reference to a given resource.
type SoftRef struct {
	resource Resource
	key      string
}

type softRef struct {
	SoftRef
	count int
}

// DefaultPool is the default soft reference pool.
var DefaultPool = NewPool()

// NewPool creates a new soft reference pool.
func NewPool() *Pool {
	p := &Pool{refs: make(map[string]*softRef)}
	p.released.L = &p.lock
	return p
}

// NewSoftRef returns a SoftRef to the given resource, along with a flag indicating if a resource with the same key was
// already tracked. If one was, the SoftRef refers to that existing resource instead. A resource stays tracked after its
// last SoftRef is finalized until its Release returns: a call made before that Release starts cancels it, while a call
// made during it waits for it to return and then tracks the given resource.
func (p *Pool) NewSoftRef(resource Resource) (ref *SoftRef, existedPreviously bool) {
	key := resource.Key()
	p.lock.Lock()
	defer p.lock.Unlock()
	r := p.refs[key]
	for r != nil && r == p.inFlight {
		p.released.Wait()
		r = p.refs[key]
	}
	if r != nil {
		existedPreviously = true
		if r.count == 0 {
			// Its last SoftRef was finalized but its Release has not started, so cancel that Release.
			p.pending = slices.DeleteFunc(p.pending, func(pr *softRef) bool { return pr == r })
		}
		r.count++
	} else {
		r = &softRef{
			resource: resource,
			key:      key,
			count:    1,
		}
		p.refs[key] = r
	}
	sr := &SoftRef{
		key:      key,
		resource: r.resource,
	}
	runtime.SetFinalizer(sr, p.finalizeSoftRef)
	return sr, existedPreviously
}

func (p *Pool) finalizeSoftRef(ref *SoftRef) {
	p.lock.Lock()
	if r, ok := p.refs[ref.key]; ok {
		r.count--
		if r.count == 0 {
			p.pending = append(p.pending, r)
			if !p.releasing {
				p.releasing = true
				go p.releasePending()
			}
		}
	} else {
		slog.Debug("SoftRef finalized for unknown key", "key", ref.key)
	}
	p.lock.Unlock()
}

// releasePending calls Release on the pending resources, in order, until none remain, untracking each once its Release
// returns. It runs on its own goroutine because the runtime runs every finalizer on a single goroutine, so a slow
// Release there would delay all of them. The lock is not held across Release, since Release may be slow or re-enter the
// pool.
func (p *Pool) releasePending() {
	p.lock.Lock()
	for len(p.pending) != 0 {
		r := p.pending[0]
		p.pending = slices.Delete(p.pending, 0, 1)
		p.inFlight = r
		p.lock.Unlock()
		r.resource.Release()
		p.lock.Lock()
		delete(p.refs, r.key)
		p.inFlight = nil
		p.released.Broadcast()
	}
	p.releasing = false
	p.lock.Unlock()
}

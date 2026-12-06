// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package notifier

import (
	"maps"
	"sort"
	"strings"
	"sync"

	"github.com/richardwilkes/toolbox/v2/xos"
)

// Target defines the method a target of notifications must implement. Targets are identified with ==, so the dynamic
// type of a Target must be comparable, such as a pointer; Register and Unregister panic otherwise.
type Target interface {
	// HandleNotification is called to deliver a notification.
	HandleNotification(name string, data, producer any)
}

// BatchTarget is a Target that is also notified when a batch of notifications starts and ends.
type BatchTarget interface {
	Target
	// BatchMode is called with true before a batch of notifications begins and with false after it ends. There may be
	// no intervening calls to HandleNotification().
	BatchMode(start bool)
}

// Notifier tracks targets of notifications and provides methods for notifying them.
type Notifier struct {
	recoveryHandler func(error)
	lockedData
	lock sync.RWMutex
}

type lockedData struct {
	batchTargets  map[BatchTarget]bool
	productionMap map[string]map[Target]int
	nameMap       map[Target]map[string]bool
	currentBatch  []BatchTarget
	batchLevel    int
	enabled       bool
}

// New creates a new notifier.
func New(recoveryHandler func(error)) *Notifier {
	return &Notifier{
		recoveryHandler: recoveryHandler,
		lockedData: lockedData{
			batchTargets:  make(map[BatchTarget]bool),
			productionMap: make(map[string]map[Target]int),
			nameMap:       make(map[Target]map[string]bool),
			enabled:       true,
		},
	}
}

// Register a target with this notifier. 'priority' is the relative notification priority; higher values are delivered
// first. 'names' are the names the target wishes to consume. Names are hierarchical (separated by '.'), so "foo.bar"
// consumes not only "foo.bar" but also all sub-names such as "foo.bar.a", though not "foo.barn" or "foo.barn.a". The
// target's dynamic type must be comparable; see Target.
func (n *Notifier) Register(target Target, priority int, names ...string) {
	var normalizedNames []string
	for _, name := range names {
		if name = normalizeName(name); name != "" {
			normalizedNames = append(normalizedNames, name)
		}
	}
	if len(normalizedNames) > 0 {
		n.lock.Lock()
		defer n.lock.Unlock()
		targetNames, ok := n.nameMap[target]
		if !ok {
			targetNames = make(map[string]bool, len(normalizedNames))
			n.nameMap[target] = targetNames
		}
		if batchTarget, ok2 := target.(BatchTarget); ok2 {
			n.batchTargets[batchTarget] = true
		}
		for _, name := range normalizedNames {
			set, ok3 := n.productionMap[name]
			if !ok3 {
				set = make(map[Target]int)
				n.productionMap[name] = set
			}
			set[target] = priority
			targetNames[name] = true
		}
	}
}

func normalizeName(name string) string {
	var buffer strings.Builder
	for one := range strings.SplitSeq(name, ".") {
		if one != "" {
			if buffer.Len() > 0 {
				buffer.WriteByte('.')
			}
			buffer.WriteString(one)
		}
	}
	return buffer.String()
}

// RegisterFromNotifier adds all registrations from the other notifier into this notifier.
func (n *Notifier) RegisterFromNotifier(other *Notifier) {
	if n == other {
		return
	}
	// Copy the other notifier's data first so both locks are never held at once, avoiding a potential deadlock.
	other.lock.Lock()
	batchTargets := make(map[BatchTarget]bool, len(other.batchTargets))
	maps.Copy(batchTargets, other.batchTargets)
	productionMap := make(map[string]map[Target]int, len(other.productionMap))
	for k, v := range other.productionMap {
		m := make(map[Target]int, len(v))
		maps.Copy(m, v)
		productionMap[k] = m
	}
	nameMap := make(map[Target]map[string]bool, len(other.nameMap))
	for k, v := range other.nameMap {
		m := make(map[string]bool, len(v))
		maps.Copy(m, v)
		nameMap[k] = m
	}
	other.lock.Unlock()

	n.lock.Lock()
	maps.Copy(n.batchTargets, batchTargets)
	for k, v := range productionMap {
		if pm, ok := n.productionMap[k]; ok {
			maps.Copy(pm, v)
		} else {
			n.productionMap[k] = v
		}
	}
	for k, v := range nameMap {
		if nm, ok := n.nameMap[k]; ok {
			maps.Copy(nm, v)
		} else {
			n.nameMap[k] = v
		}
	}
	n.lock.Unlock()
}

// Unregister a target.
func (n *Notifier) Unregister(target Target) {
	n.lock.Lock()
	defer n.lock.Unlock()
	if nameMap, exists := n.nameMap[target]; exists {
		if batchTarget, ok := target.(BatchTarget); ok {
			delete(n.batchTargets, batchTarget)
		}
		for name := range nameMap {
			if set, ok := n.productionMap[name]; ok {
				delete(set, target)
				if len(set) == 0 {
					delete(n.productionMap, name)
				}
			}
		}
		delete(n.nameMap, target)
	}
}

// Enabled returns true if this notifier is currently enabled.
func (n *Notifier) Enabled() bool {
	n.lock.RLock()
	defer n.lock.RUnlock()
	return n.enabled
}

// SetEnabled sets whether this notifier is enabled.
func (n *Notifier) SetEnabled(enabled bool) {
	n.lock.Lock()
	n.enabled = enabled
	n.lock.Unlock()
}

// Notify sends a notification with nil data to all interested targets.
func (n *Notifier) Notify(name string, producer any) {
	n.NotifyWithData(name, nil, producer)
}

// NotifyWithData sends a notification to all interested targets. It is synchronous and does not return until all
// interested targets have handled the notification.
func (n *Notifier) NotifyWithData(name string, data, producer any) {
	if n.Enabled() {
		if name = normalizeName(name); name != "" {
			targets := make(map[Target]int)
			names := strings.Split(name, ".")
			n.lock.RLock()
			if n.enabled {
				var buffer strings.Builder
				for _, one := range names {
					buffer.WriteString(one)
					one = buffer.String()
					if set, ok := n.productionMap[one]; ok {
						maps.Copy(targets, set)
					}
					buffer.WriteByte('.')
				}
			}
			n.lock.RUnlock()
			if len(targets) > 0 {
				list := make([]Target, 0, len(targets))
				for k := range targets {
					list = append(list, k)
				}
				sort.Slice(list, func(i, j int) bool {
					return targets[list[i]] > targets[list[j]]
				})
				for _, target := range list {
					n.notifyTarget(target, name, data, producer)
				}
			}
		}
	}
}

func (n *Notifier) notifyTarget(target Target, name string, data, producer any) {
	defer xos.PanicRecovery(n.recoveryHandler)
	target.HandleNotification(name, data, producer)
}

// BatchLevel returns the current batch level.
func (n *Notifier) BatchLevel() int {
	n.lock.RLock()
	defer n.lock.RUnlock()
	return n.batchLevel
}

// StartBatch informs all BatchTargets that a batch of notifications is starting. If called again before EndBatch(), the
// batch level is incremented but no notifications are made.
//
// The batch lifecycle is independent of the enabled state: the level is always tracked and the BatchMode brackets are
// always delivered, so StartBatch and EndBatch stay balanced even if SetEnabled is toggled within a batch. Only
// Notify/NotifyWithData are suppressed while disabled.
func (n *Notifier) StartBatch() {
	var targets []BatchTarget
	n.lock.Lock()
	n.batchLevel++
	if n.batchLevel == 1 && len(n.batchTargets) > 0 {
		n.currentBatch = make([]BatchTarget, 0, len(n.batchTargets))
		for k := range n.batchTargets {
			n.currentBatch = append(n.currentBatch, k)
		}
		targets = n.currentBatch
	}
	n.lock.Unlock()
	for _, target := range targets {
		n.notifyBatchTarget(target, true)
	}
}

func (n *Notifier) notifyBatchTarget(target BatchTarget, start bool) {
	defer xos.PanicRecovery(n.recoveryHandler)
	target.BatchMode(start)
}

// EndBatch informs the BatchTargets that were present when StartBatch() was called that the batch has finished. If the
// batch level is still greater than zero after being decremented, no notifications are made.
func (n *Notifier) EndBatch() {
	var targets []BatchTarget
	n.lock.Lock()
	// Not gated on enabled: that would strand a batch that began while enabled and ended after SetEnabled(false),
	// leaving targets stuck in batch mode. The level guard only keeps an unmatched EndBatch from going negative.
	if n.batchLevel > 0 {
		n.batchLevel--
		if n.batchLevel == 0 {
			targets = n.currentBatch
			n.currentBatch = nil
		}
	}
	n.lock.Unlock()
	for _, target := range targets {
		n.notifyBatchTarget(target, false)
	}
}

// Reset removes all targets. An open batch is unaffected: its level is kept and, as with Unregister, the BatchTargets
// present when it started are still informed when it ends.
func (n *Notifier) Reset() {
	n.lock.Lock()
	n.batchTargets = make(map[BatchTarget]bool)
	n.productionMap = make(map[string]map[Target]int)
	n.nameMap = make(map[Target]map[string]bool)
	n.lock.Unlock()
}

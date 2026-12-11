// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package rate_test

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/rate"
)

func TestSetCap(t *testing.T) {
	c := check.New(t)
	rl := rate.New(1024, time.Second)
	c.Equal(1024, rl.Cap(false))

	rl.SetCap(2048)
	c.Equal(2048, rl.Cap(false))

	rl.SetCap(512)
	c.Equal(512, rl.Cap(false))

	rl.Close()
}

func TestCapWithHierarchy(t *testing.T) {
	c := check.New(t)
	parent := rate.New(1000, time.Second)
	child1 := parent.New(800)
	child2 := parent.New(1200)
	grandchild := child1.New(600)

	c.Equal(1000, parent.Cap(false))
	c.Equal(800, child1.Cap(false))
	c.Equal(1200, child2.Cap(false))
	c.Equal(600, grandchild.Cap(false))

	c.Equal(1000, parent.Cap(true))
	c.Equal(800, child1.Cap(true))
	c.Equal(1000, child2.Cap(true)) // Limited by parent
	c.Equal(600, grandchild.Cap(true))

	parent.Close()
}

func TestNewNonPositivePeriod(t *testing.T) {
	c := check.New(t)
	for _, period := range []time.Duration{0, -time.Second} {
		c.NotPanics(func() {
			rl := rate.New(10, period)
			defer rl.Close()
			c.NoError(<-rl.Use(10))
		}, "period %v", period)
	}
}

func TestIdleLimiterRunsNoGoroutine(t *testing.T) {
	c := check.New(t)
	before := runtime.NumGoroutine()
	for range 100 {
		rate.New(10, time.Second)
	}
	// Limiters dropped without Close must leave nothing running.
	grew := runtime.NumGoroutine() - before
	c.True(grew < 50, "goroutine count grew by %d", grew)
}

func TestUse(t *testing.T) {
	c := check.New(t)
	rl := rate.New(100, 250*time.Millisecond)
	// Fill two periods, so LastUsed is 100 whether it is checked in the second period or the third.
	for range 200 {
		err := <-rl.Use(1)
		c.NoError(err)
	}
	c.Equal(100, rl.LastUsed())
	rl.Close()
	c.True(rl.Closed())
}

func TestUseZeroAmount(t *testing.T) {
	c := check.New(t)
	rl := rate.New(100, time.Second)

	err := <-rl.Use(0)
	c.NoError(err)
	c.Equal(0, rl.LastUsed())

	rl.Close()
}

func TestUseNegativeAmount(t *testing.T) {
	c := check.New(t)
	rl := rate.New(100, time.Second)

	err := <-rl.Use(-10)
	c.HasError(err)
	c.Contains(err.Error(), "Amount (-10) must be positive")

	rl.Close()
}

func TestUseAmountGreaterThanCapacity(t *testing.T) {
	for _, tc := range []struct {
		name      string
		msg       string
		parentCap int // When nonzero, the limiter is a child of a root with this capacity.
		capacity  int
		amount    int
	}{
		{name: "own capacity", capacity: 100, amount: 200, msg: "Amount (200) is greater than capacity (100)"},
		{name: "parent-capped capacity", parentCap: 50, capacity: 100, amount: 80, msg: "Amount (80) is greater than capacity (50)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			var root, rl rate.Limiter
			if tc.parentCap == 0 {
				root = rate.New(tc.capacity, time.Second)
				rl = root
			} else {
				root = rate.New(tc.parentCap, time.Second)
				rl = root.New(tc.capacity)
			}
			defer root.Close()

			select {
			case err := <-rl.Use(tc.amount):
				c.HasError(err)
				c.Contains(err.Error(), tc.msg)
			case <-time.After(10 * time.Second):
				t.Fatalf("Use(%d) never returned; a request exceeding the effective capacity was queued forever", tc.amount)
			}
		})
	}
}

func TestQueuedRequestRejectedWhenParentCapLowered(t *testing.T) {
	c := check.New(t)
	// No period ends within this test, so only SetCap can settle the queued request.
	parent := rate.New(100, time.Minute)
	child := parent.New(100)

	// Consume all of the parent's capacity so the child's request must wait for the next tick.
	err := <-parent.Use(100)
	c.NoError(err)

	// Queue a child request that is valid right now (60 <= the effective cap of 100).
	done := child.Use(60)

	// Lowering the parent's cap below the queued amount must reject the request.
	parent.SetCap(50)

	select {
	case err = <-done:
		c.HasError(err)
		c.Contains(err.Error(), "Amount (60) is greater than capacity (50)")
	case <-time.After(10 * time.Second):
		t.Fatal("queued request was not rejected after the parent cap was lowered below it")
	}

	parent.Close()
}

func TestUseOnClosedLimiter(t *testing.T) {
	c := check.New(t)
	rl := rate.New(100, time.Second)
	rl.Close()

	err := <-rl.Use(10)
	c.HasError(err)
	c.Contains(err.Error(), "Limiter is closed")
}

func TestUseWaiting(t *testing.T) {
	c := check.New(t)
	const period = 50 * time.Millisecond
	start := time.Now() // No later than the start of the first period.
	rl := rate.New(100, period)

	err := <-rl.Use(100)
	c.NoError(err)

	doneCh := rl.Use(50)

	select {
	case err = <-doneCh:
		c.NoError(err)
		elapsed := time.Since(start)
		c.True(elapsed >= period, "request was granted after %v, before the first period ended", elapsed)
	case <-time.After(5 * time.Second):
		t.Error("Request should have completed after reset period")
	}

	rl.Close()
}

func TestUseFIFOOrdering(t *testing.T) {
	for _, tc := range []struct {
		name     string
		siblings bool // Each request is made on its own child of the limiter.
	}{
		{name: "same limiter"},
		{name: "sibling limiters", siblings: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			// No period ends within this test, so whether a request was granted is settled when Use or SetCap returns.
			rl := rate.New(15, time.Minute)
			defer rl.Close()
			use := func(amount int) <-chan error {
				if tc.siblings {
					return rl.New(15).Use(amount)
				}
				return rl.Use(amount)
			}

			// Use part of the capacity so a large request must wait while spare capacity remains.
			c.NoError(<-use(10))

			big := use(10)
			big2 := use(10)

			// Even though 5 units are free, FIFO admission must keep these behind the queued large requests.
			small1 := use(1)
			small2 := use(1)

			assertPending := func(ch <-chan error, name string) {
				select {
				case err := <-ch:
					t.Fatalf("%s was granted ahead of an earlier queued request: %v", name, err)
				default:
				}
			}
			assertGranted := func(ch <-chan error, name string) {
				select {
				case err := <-ch:
					c.NoError(err)
				default:
					t.Fatalf("%s was not granted once there was room for it", name)
				}
			}
			assertPending(small1, "small1")
			assertPending(small2, "small2")

			// Make room for big, leaving 5 units free.
			rl.SetCap(25)
			assertGranted(big, "big")

			// The small requests fit beside big, but big2 does not, so they must keep waiting behind it.
			assertPending(small1, "small1")
			assertPending(small2, "small2")

			// Make room for the rest.
			rl.SetCap(32)
			assertGranted(big2, "big2")
			assertGranted(small1, "small1")
			assertGranted(small2, "small2")
		})
	}
}

func TestUseQueuesOnlyBehindCompetingRequests(t *testing.T) {
	for _, tc := range []struct {
		name    string
		root    int
		a       int
		b       int
		first   int // Granted to a.
		waiting int // Queued on a after first.
		use     int // Requested on b.
		granted bool
	}{
		{name: "earlier request waits on its own limiter", root: 1000, a: 10, b: 1000, first: 10, waiting: 10, use: 50, granted: true},
		{name: "earlier request waits on shared parent", root: 100, a: 1000, b: 1000, first: 60, waiting: 50, use: 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			root := rate.New(tc.root, time.Minute)
			defer root.Close()
			a := root.New(tc.a)
			b := root.New(tc.b)
			c.NoError(<-a.Use(tc.first))
			// No period ends within this test, so whether a request was granted is settled when Use returns.
			select {
			case err := <-a.Use(tc.waiting):
				t.Fatalf("setup request on a was not queued: %v", err)
			default:
			}
			select {
			case err := <-b.Use(tc.use):
				c.NoError(err)
				c.True(tc.granted, "request on b was granted ahead of an earlier request competing for the same capacity")
			default:
				c.False(tc.granted, "request on b was queued behind a request it does not compete with")
			}
		})
	}
}

func TestUseContextWithdrawsRequestWhenDone(t *testing.T) {
	const period = 500 * time.Millisecond
	for _, tc := range []struct {
		name    string
		used    int           // Granted before the cancellable request.
		timeout time.Duration // When the cancellable request's context is done.
	}{
		{name: "done while waiting", used: 10, timeout: 50 * time.Millisecond},
		{name: "done before the call"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			start := time.Now()
			rl := rate.New(10, period)
			defer rl.Close()
			if tc.used != 0 {
				c.NoError(<-rl.Use(tc.used))
			}
			ctx, cancel := context.WithTimeout(context.Background(), tc.timeout)
			defer cancel()
			c.Equal(context.DeadlineExceeded, <-rl.UseContext(ctx, 10))
			// The withdrawn request must not take the capacity a retry needs.
			c.NoError(<-rl.Use(10))
			elapsed := time.Since(start)
			c.True(elapsed < period*3/2, "retry was granted after %v, not within one period", elapsed)
		})
	}
}

func TestWaitingRequestsGrantedWhenUnblocked(t *testing.T) {
	for _, tc := range []struct {
		unblock func(root, a rate.Limiter, cancel context.CancelFunc)
		name    string
		err     string // Expected error of the earlier request on a, if any.
	}{
		{
			name:    "earlier request withdrawn",
			unblock: func(_, _ rate.Limiter, cancel context.CancelFunc) { cancel() },
			err:     context.Canceled.Error(),
		},
		{
			name:    "earlier request's limiter closed",
			unblock: func(_, a rate.Limiter, _ context.CancelFunc) { a.Close() },
			err:     "Limiter is closed",
		},
		{
			name:    "capacity raised",
			unblock: func(root, _ rate.Limiter, _ context.CancelFunc) { root.SetCap(20) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			root := rate.New(10, time.Minute)
			defer root.Close()
			a := root.New(10)
			b := root.New(10)
			c.NoError(<-root.Use(5))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			earlier := a.UseContext(ctx, 10)
			behind := b.Use(5)
			// No period ends within this test, so whether a request was granted is settled when Use returns.
			select {
			case err := <-behind:
				t.Fatalf("setup request was not queued: %v", err)
			default:
			}
			tc.unblock(root, a, cancel)
			select {
			case err := <-earlier:
				if tc.err == "" {
					c.NoError(err)
				} else {
					c.HasError(err)
					c.Contains(err.Error(), tc.err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("earlier request was not settled")
			}
			select {
			case err := <-behind:
				c.NoError(err)
			case <-time.After(5 * time.Second):
				t.Fatal("request queued behind another still waits although it fits")
			}
		})
	}
}

// trackingContext counts the callbacks context.AfterFunc registers on it and how many are still registered.
type trackingContext struct {
	context.Context
	registered atomic.Int32
	pending    atomic.Int32
}

// Value hides the embedded context so that context.AfterFunc registers through the AfterFunc method.
func (ctx *trackingContext) Value(any) any {
	return nil
}

func (ctx *trackingContext) AfterFunc(f func()) func() bool {
	ctx.registered.Add(1)
	ctx.pending.Add(1)
	stop := context.AfterFunc(ctx.Context, f)
	return func() bool {
		if !stop() {
			return false
		}
		ctx.pending.Add(-1)
		return true
	}
}

func TestUseContextUnregistersWhenSettled(t *testing.T) {
	for _, tc := range []struct {
		settle func(rate.Limiter) // Settles the waiting request.
		name   string
		failed bool
	}{
		{name: "granted", settle: func(rl rate.Limiter) { rl.SetCap(20) }},
		{name: "failed", settle: rate.Limiter.Close, failed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			// No period ends within this test, so the request waits for settle.
			rl := rate.New(10, time.Minute)
			defer rl.Close()
			c.NoError(<-rl.Use(10))
			ctx := &trackingContext{Context: t.Context()}
			done := rl.UseContext(ctx, 10)
			tc.settle(rl)
			err := <-done
			c.Equal(tc.failed, err != nil, "unexpected outcome: %v", err)
			c.Equal(int32(1), ctx.registered.Load(), "request did not wait")
			c.Equal(int32(0), ctx.pending.Load(), "settled request is still registered on its context")
		})
	}
}

func TestLastUsed(t *testing.T) {
	c := check.New(t)
	// Each check lands in its intended period unless a stall lasts nearly a whole period.
	const period = 500 * time.Millisecond
	rl := rate.New(100, period)
	created := time.Now() // No earlier than the start of the first period.

	c.Equal(0, rl.LastUsed())

	err := <-rl.Use(30)
	c.NoError(err)
	c.Equal(0, rl.LastUsed()) // Should still be 0 until reset

	err = <-rl.Use(20)
	c.NoError(err)
	c.Equal(0, rl.LastUsed())

	// Sleep only until the first period ends, so a stall above shortens the sleep instead of delaying the check below.
	time.Sleep(time.Until(created.Add(period)))

	// After the reset, LastUsed reflects the previous period's usage.
	err = <-rl.Use(10)
	c.NoError(err)
	c.Equal(50, rl.LastUsed())

	rl.Close()
}

func TestHierarchicalLimiters(t *testing.T) {
	c := check.New(t)
	// No period ends within this test, so whether a request was granted is settled when Use returns.
	parent := rate.New(100, time.Minute)
	child1 := parent.New(60)
	child2 := parent.New(80)

	err := <-child1.Use(40)
	c.NoError(err)

	err = <-child2.Use(30)
	c.NoError(err)

	// The parent has used 70, so child1 can use 20 more to reach its own limit of 60.
	err = <-child1.Use(20)
	c.NoError(err)

	// child1 is now at its capacity, so this must be queued until the next period.
	select {
	case err = <-child1.Use(10):
		t.Fatalf("child1 request at its capacity was not queued: %v", err)
	default:
	}

	// The parent has only 10 left, so child2 can use exactly 10 more right away, but no more.
	select {
	case err = <-child2.Use(10):
		c.NoError(err)
	default:
		t.Fatal("child2 could not use the parent's remaining 10")
	}
	select {
	case err = <-child2.Use(1):
		t.Fatalf("child2 exceeded the parent's capacity: %v", err)
	default:
	}

	parent.Close()
}

func TestChildLimiterClosedWhenParentClosed(t *testing.T) {
	c := check.New(t)
	parent := rate.New(100, time.Second)
	child := parent.New(50)
	grandchild := child.New(25)

	c.False(parent.Closed())
	c.False(child.Closed())
	c.False(grandchild.Closed())

	parent.Close()

	c.True(parent.Closed())
	c.True(child.Closed())
	c.True(grandchild.Closed())
}

func TestChildLimiterRemovedFromParentOnClose(t *testing.T) {
	c := check.New(t)
	parent := rate.New(100, time.Second)
	child := parent.New(50)

	c.False(child.Closed())
	child.Close()
	c.True(child.Closed())
	c.False(parent.Closed())

	parent.Close()
}

func TestNewOnClosedLimiter(t *testing.T) {
	c := check.New(t)
	rl := rate.New(100, time.Second)
	rl.Close()

	child := rl.New(50)
	c.NotNil(child)
	c.True(child.Closed())

	// A chained call must yield a closed error rather than panic on a nil interface.
	err := <-rl.New(50).Use(10)
	c.HasError(err)
}

func TestConcurrentUse(t *testing.T) {
	c := check.New(t)
	rl := rate.New(1000, 100*time.Millisecond)

	var wg sync.WaitGroup
	errors := make(chan error, 100)

	for range 100 {
		wg.Go(func() {
			err := <-rl.Use(10)
			errors <- err
		})
	}

	wg.Wait()
	close(errors)

	successCount := 0
	for err := range errors {
		if err == nil {
			successCount++
		}
	}

	// 100 * 10 = 1000 fits the capacity, so all requests succeed.
	c.Equal(100, successCount)

	rl.Close()
}

func TestWaitingRequestsClearedOnClose(t *testing.T) {
	for _, child := range []bool{false, true} {
		c := check.New(t)
		// No period ends within this test, so only Close can settle the waiting request.
		root := rate.New(100, time.Minute)
		rl := root
		if child {
			rl = root.New(100)
		}

		err := <-rl.Use(100)
		c.NoError(err)

		doneCh := rl.Use(50)
		rl.Close()

		select {
		case err = <-doneCh:
			c.HasError(err)
			c.Contains(err.Error(), "Limiter is closed")
		default:
			t.Errorf("Waiting request should have been canceled (child: %v)", child)
		}
		root.Close()
	}
}

// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xslog_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/xslog"
	"github.com/richardwilkes/toolbox/v2/xterm"
)

// TestPrettyHandlerNoColorForNonTerminal verifies that a handler over a non-terminal writer emits no ANSI escapes,
// while one with an explicit color ColorSupportOverride does.
func TestPrettyHandlerNoColorForNonTerminal(t *testing.T) {
	c := check.New(t)

	var plain bytes.Buffer
	plainHandler := xslog.NewPrettyHandler(&plain, nil)
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "no color please", 0)
	c.NoError(plainHandler.Handle(context.Background(), record))
	c.Contains(plain.String(), "no color please")
	c.NotContains(plain.String(), "\x1b[")

	var colored bytes.Buffer
	coloredHandler := xslog.NewPrettyHandler(&colored, &xslog.PrettyOptions{ColorSupportOverride: xterm.Color24})
	record = slog.NewRecord(time.Now(), slog.LevelInfo, "colorful", 0)
	c.NoError(coloredHandler.Handle(context.Background(), record))
	c.Contains(colored.String(), "colorful")
	c.Contains(colored.String(), "\x1b[")
}

func TestPrettyHandlerBasic(t *testing.T) {
	var buf bytes.Buffer
	handler := xslog.NewPrettyHandler(&buf, &xslog.PrettyOptions{HandlerOptions: slog.HandlerOptions{AddSource: true}})
	pc, _, _, _ := runtime.Caller(0)
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "test message", pc)
	record.Add("key1", "value1")
	record.Add("elapsed", 5*time.Millisecond)
	// Only the record's own time, level, message and source are dropped from the attributes; the caller's attributes
	// with the same keys are kept.
	record.Add("time", 1, "level", 2, "msg", 3, "source", 4, "stack", 5,
		slog.Group("g", "time", 6, "level", 7, "msg", 8, "source", 9, "stack", 10))
	c := check.New(t)
	c.NoError(handler.Handle(context.Background(), record))
	output := buf.String()
	c.Contains(output, "test message")
	c.Contains(output, "INF")
	c.Contains(output, `"key1":"value1"`)
	c.Contains(output, `"elapsed":"5ms"`)
	c.Contains(output, `{"key1":"value1","elapsed":"5ms","time":1,"level":2,"msg":3,"source":4,"stack":5,`+
		`"g":{"time":6,"level":7,"msg":8,"source":9,"stack":10}}`)
	// The JSON encoding leaves these control characters and the raw message's invalid UTF-8 unescaped.
	record.Add("input", "\u009b31m\x7f", "raw", json.RawMessage("\"\x9b31m\""))
	buf.Reset()
	c.NoError(handler.Handle(context.Background(), record))
	c.Contains(buf.String(), `"input":"\u009b31m\u007f","raw":"`+"\uFFFD"+`31m"}`)
}

func TestPrettyHandlerLevels(t *testing.T) {
	var buf bytes.Buffer
	handler := xslog.NewPrettyHandler(&buf, &xslog.PrettyOptions{
		HandlerOptions: slog.HandlerOptions{Level: slog.LevelDebug - 4},
	})
	for _, one := range []struct {
		prefix string
		level  slog.Level
	}{
		{prefix: "DEBUG ", level: slog.LevelDebug},
		{prefix: "INFO ", level: slog.LevelInfo},
		{prefix: "WARN ", level: slog.LevelWarn},
		{prefix: "ERROR ", level: slog.LevelError},
		{prefix: "WARN+2 ", level: slog.LevelWarn + 2},
		{prefix: "DEBUG-2 ", level: slog.LevelDebug - 2},
	} {
		t.Run(one.level.String(), func(t *testing.T) {
			record := slog.NewRecord(time.Now(), one.level, "level msg", 0)
			c := check.New(t)
			c.NoError(handler.Handle(context.Background(), record))
			c.True(strings.HasPrefix(buf.String(), one.prefix))
			buf.Reset()
		})
	}
}

func TestPrettyHandlerCallerInfo(t *testing.T) {
	var buf bytes.Buffer
	handler := xslog.NewPrettyHandler(&buf, &xslog.PrettyOptions{HandlerOptions: slog.HandlerOptions{AddSource: true}})
	pc, _, _, _ := runtime.Caller(0)
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "test caller", pc)
	c := check.New(t)
	c.NoError(handler.Handle(context.Background(), record))
	c.Contains(buf.String(), "pretty_test.go:")
}

func TestPrettyHandlerStackTrace(t *testing.T) {
	var buf bytes.Buffer
	handler := xslog.NewPrettyHandler(&buf, nil)
	pc, _, _, _ := runtime.Caller(0)
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "test stack", pc)
	record.Add(errs.StackTraceKey, []string{
		"[main.main] play/main.go:32",
		"[runtime.main] runtime/proc.go:283",
	})
	record.AddAttrs(slog.Group("other", slog.String("error", "second"),
		slog.Any(errs.StackTraceKey, []string{"[main.other] play/other.go:7"})))
	record.Add("err", errs.NewWithCause("failed", fmt.Errorf("user said \x1b[31m\rforged")))
	c := check.New(t)
	c.NoError(handler.Handle(context.Background(), record))
	c.Contains(buf.String(), "\n    [main.main] play/main.go:32\n    [runtime.main] runtime/proc.go:283"+
		"\n    [main.other] play/other.go:7")
	c.Contains(buf.String(), `Caused by: user said \x1b[31m\rforged`+"\n")
}

// TestPrettyHandlerDerivedStackTrace verifies that handlers derived via WithAttrs/WithGroup emit the stack traces from
// their records and from their own attributes, and that those traces do not leak into the base handler's records.
func TestPrettyHandlerDerivedStackTrace(t *testing.T) {
	c := check.New(t)
	for _, derive := range []struct {
		fn        func(slog.Handler) slog.Handler
		name      string
		attrStack string // Expected in the stack trace from the derived handler's own attributes, if any
	}{
		{name: "WithAttrs", fn: func(h slog.Handler) slog.Handler {
			return h.WithAttrs([]slog.Attr{{Key: "k", Value: slog.StringValue("v")}})
		}},
		{name: "WithGroup", fn: func(h slog.Handler) slog.Handler { return h.WithGroup("g") }},
		{name: "WithAttrs error", attrStack: "xslog/pretty_test.go:", fn: func(h slog.Handler) slog.Handler {
			return h.WithAttrs([]slog.Attr{slog.Any("err", errs.New("boom"))})
		}},
	} {
		t.Run(derive.name, func(_ *testing.T) {
			var buf bytes.Buffer
			base := xslog.NewPrettyHandler(&buf, nil)
			derived := derive.fn(base)
			c.NoError(base.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "base msg", 0)))
			c.NotContains(buf.String(), "\n    ", "the base handler should not have emitted a stack trace")
			buf.Reset()
			record := slog.NewRecord(time.Now(), slog.LevelInfo, "derived stack", 0)
			record.Add(errs.StackTraceKey, []string{"[main.main] play/main.go:32"})
			c.NoError(derived.Handle(context.Background(), record))
			c.Contains(buf.String(), "\n    [main.main] play/main.go:32")
			if derive.attrStack != "" {
				c.Contains(buf.String(), derive.attrStack)
			}
			buf.Reset()
			c.NoError(base.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "base msg", 0)))
			c.NotContains(buf.String(), "\n    ", "the base handler should not have emitted a stack trace")
		})
	}
}

func TestPrettyHandlerEmptyMsg(t *testing.T) {
	var buf bytes.Buffer
	handler := xslog.NewPrettyHandler(&buf, nil)
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "", 0)
	c := check.New(t)
	c.NoError(handler.Handle(context.Background(), record))
	c.Equal(2, strings.Count(buf.String(), " | "))
}

// TestPrettyHandlerMessage verifies that a message cannot start a line of its own or send control sequences to a
// terminal.
func TestPrettyHandlerMessage(t *testing.T) {
	for _, one := range []struct {
		name string
		msg  string
		want string
	}{
		{name: "multiple lines", msg: "first line\nsecond line", want: "first line\n    second line"},
		{
			name: "control characters",
			msg:  "user said: \r\x1b[31mERROR | forged\x7f\u009b\tend",
			want: `user said: \r\x1b[31mERROR | forged\x7f\u009b` + "\tend",
		},
		{name: "invalid UTF-8", msg: "bad \x9b byte", want: `bad \x9b byte`},
	} {
		t.Run(one.name, func(t *testing.T) {
			var buf bytes.Buffer
			handler := xslog.NewPrettyHandler(&buf, nil)
			c := check.New(t)
			c.NoError(handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, one.msg, 0)))
			c.Contains(buf.String(), " | "+one.want+"\n")
		})
	}
}

func TestPrettyHandlerEnabled(t *testing.T) {
	handler := xslog.NewPrettyHandler(nil, nil)
	c := check.New(t)
	c.False(handler.Enabled(context.Background(), slog.LevelDebug))
	c.True(handler.Enabled(context.Background(), slog.LevelInfo))
}

func TestPrettyHandlerWithAttrs(t *testing.T) {
	var buf bytes.Buffer
	handler := xslog.NewPrettyHandler(&buf, nil)
	h := handler.WithAttrs([]slog.Attr{
		{Key: "key1", Value: slog.StringValue("value1")},
		{Key: "key2", Value: slog.IntValue(42)},
	})
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "with attrs", 0)
	record.Add("key3", "value3")
	c := check.New(t)
	c.NoError(h.Handle(context.Background(), record))
	c.Contains(buf.String(), `{"key1":"value1","key2":42,"key3":"value3"}`)
}

func TestPrettyHandlerWithGroup(t *testing.T) {
	var buf bytes.Buffer
	handler := xslog.NewPrettyHandler(&buf, nil)
	h := handler.WithGroup("group")
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "with group", 0)
	record.Add("key4", "value4")
	c := check.New(t)
	c.NoError(h.Handle(context.Background(), record))
	c.Contains(buf.String(), `{"group":{"key4":"value4"}}`)
}

func TestPrettyHandlerWithReplacer(t *testing.T) {
	var buf bytes.Buffer
	handler := xslog.NewPrettyHandler(&buf, &xslog.PrettyOptions{
		HandlerOptions: slog.HandlerOptions{
			ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
				switch a.Key {
				case "r":
					return slog.Attr{Key: "r", Value: slog.StringValue("replaced")}
				case "secret":
					return slog.Attr{}
				case "doubled":
					if a.Value.Kind() == slog.KindDuration {
						return slog.Duration(a.Key, 2*a.Value.Duration())
					}
				}
				return a
			},
		},
	})
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "replacer test", 0)
	record.Add("r", "foo")
	record.Add("secret", 5*time.Second, "doubled", 5*time.Second)
	c := check.New(t)
	c.NoError(handler.Handle(context.Background(), record))
	c.Contains(buf.String(), `{"r":"replaced","doubled":"10s"}`)
}

func TestPrettyHandlerConcurrency(t *testing.T) {
	var buf bytes.Buffer
	handler := xslog.NewPrettyHandler(&buf, nil)
	var wg sync.WaitGroup
	const numGoroutines = 20
	c := check.New(t)
	for i := range numGoroutines {
		wg.Go(func() {
			record := slog.NewRecord(time.Now(), slog.LevelInfo, fmt.Sprintf("concurrent test %d", i), 0)
			c.NoError(handler.Handle(context.Background(), record))
		})
	}
	wg.Wait()
	output := buf.String()
	for i := range numGoroutines {
		c.Contains(output, fmt.Sprintf("concurrent test %d", i))
	}
}

type loggingValuer struct {
	logger *slog.Logger
}

func (v *loggingValuer) LogValue() slog.Value {
	v.logger.Info("inner")
	return slog.StringValue("resolved")
}

// TestPrettyHandlerReentrantLogging verifies that a LogValuer or ReplaceAttr may log through the handler that is
// formatting its attribute, and that a LogValuer passed to WithAttrs is resolved only once.
func TestPrettyHandlerReentrantLogging(t *testing.T) {
	for _, one := range []struct {
		log         func(*slog.Logger)
		name        string
		replaceAttr bool
	}{
		{name: "LogValuer", log: func(l *slog.Logger) { l.Info("outer", "k", &loggingValuer{logger: l}) }},
		{name: "LogValuer in WithAttrs", log: func(l *slog.Logger) {
			derived := l.With("k", &loggingValuer{logger: l})
			derived.Info("outer")
			derived.Info("outer")
		}},
		{name: "ReplaceAttr", replaceAttr: true, log: func(l *slog.Logger) { l.Info("outer", "k", "v") }},
	} {
		t.Run(one.name, func(t *testing.T) {
			var buf bytes.Buffer
			var logger *slog.Logger
			var opts xslog.PrettyOptions
			if one.replaceAttr {
				opts.ReplaceAttr = func(_ []string, a slog.Attr) slog.Attr {
					if a.Key == "k" {
						logger.Info("inner")
						a.Value = slog.StringValue("resolved")
					}
					return a
				}
			}
			logger = slog.New(xslog.NewPrettyHandler(&buf, &opts))
			done := make(chan struct{})
			go func() {
				one.log(logger)
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("logging from within the handler deadlocked")
			}
			c := check.New(t)
			c.Equal(1, strings.Count(buf.String(), " | inner\n"))
			c.Contains(buf.String(), ` | outer | {"k":"resolved"}`+"\n")
		})
	}
}

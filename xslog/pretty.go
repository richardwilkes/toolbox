// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xslog

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/richardwilkes/toolbox/v3/errs"
	"github.com/richardwilkes/toolbox/v3/xruntime"
	"github.com/richardwilkes/toolbox/v3/xsync"
	"github.com/richardwilkes/toolbox/v3/xterm"
)

var _ slog.Handler = &PrettyHandler{}

// PrettyOptions configures a PrettyHandler.
type PrettyOptions struct {
	slog.HandlerOptions
	// ColorSupportOverride is the terminal kind to format output for. Leave it as xterm.InvalidKind to detect the kind
	// from the writer.
	ColorSupportOverride xterm.Kind
}

// PrettyHandler is a slog.Handler that writes colorized, human-readable output with formatted stack traces.
type PrettyHandler struct {
	sharedWriterLock *sync.Mutex
	w                io.Writer           // Protected by sharedWriterLock
	opts             slog.HandlerOptions // For the JSON handlers that format the attributes
	ops              []handlerOp         // The WithAttrs and WithGroup calls this handler was derived through, in order
	kind             xterm.Kind
	addSource        bool
}

// handlerOp is a call to WithGroup when attrs is nil and to WithAttrs otherwise.
type handlerOp struct {
	group string
	attrs []slog.Attr
}

// attrCapture holds the state of the ReplaceAttr function a JSON handler formats one record with.
type attrCapture struct {
	stacks   [][]string
	builtins int // Built-in attributes of the record that ReplaceAttr has yet to be passed
}

const hexDigits = "0123456789abcdef"

var poolBuffer = xsync.NewPool(func() []byte { return make([]byte, 0, 1024) })

// NewPrettyHandler creates a new handler with "pretty" output.
func NewPrettyHandler(w io.Writer, opts *PrettyOptions) *PrettyHandler {
	h := &PrettyHandler{
		sharedWriterLock: &sync.Mutex{},
		w:                w,
	}
	if opts != nil {
		h.opts = opts.HandlerOptions
		h.kind = opts.ColorSupportOverride
	}
	h.addSource = h.opts.AddSource
	// writeCaller writes the source, so the JSON handler has no need to produce it.
	h.opts.AddSource = false
	if h.kind == xterm.InvalidKind {
		h.kind = xterm.DetectKind(w)
	}
	return h
}

// replaceAttr returns a ReplaceAttr function for a JSON handler that records its state in c and passes the attributes
// it keeps on to next.
func (c *attrCapture) replaceAttr(next func([]string, slog.Attr) slog.Attr) func([]string, slog.Attr) slog.Attr {
	return func(groups []string, a slog.Attr) slog.Attr {
		// The JSON handler passes the record's built-in attributes before any others and outside of any group. Later
		// attributes with the same keys are the caller's own, so they must be kept.
		if c.builtins > 0 && len(groups) == 0 &&
			(a.Key == slog.TimeKey || a.Key == slog.LevelKey || a.Key == slog.MessageKey) {
			c.builtins--
			return slog.Attr{}
		}
		if a.Key == errs.StackTraceKey {
			if s, ok := a.Value.Any().([]string); ok {
				c.stacks = append(c.stacks, s)
				return slog.Attr{}
			}
		}
		if next != nil {
			a = next(groups, a)
			a.Value = a.Value.Resolve() // next may return an unresolved value
		}
		if a.Value.Kind() == slog.KindDuration {
			a.Value = slog.StringValue(a.Value.Duration().String())
		}
		return a
	}
}

// Handle implements slog.Handler.
//
//nolint:gocritic // The API cannot be changed
func (h *PrettyHandler) Handle(ctx context.Context, r slog.Record) error {
	buf := poolBuffer.Get()
	defer func() {
		if cap(buf) <= 8192 { // Only return buffers <= 8 KiB to keep peak allocation low
			buf = buf[:0]
			poolBuffer.Put(buf)
		}
	}()
	buf = h.writeLevel(buf, r.Level)
	buf = h.writeDateTime(buf, r.Time)
	buf = h.writeMessage(buf, r.Message)
	buf = h.writeCaller(buf, r.PC)
	attrs, stacks, err := h.collectAttrs(ctx, &r)
	if err != nil {
		return err
	}
	buf = h.writeAttributes(buf, attrs)
	for _, stack := range stacks {
		buf = h.writeStack(buf, stack)
	}
	buf = append(buf, '\n')
	h.sharedWriterLock.Lock()
	defer h.sharedWriterLock.Unlock()
	_, err = h.w.Write(buf)
	return err
}

func (h *PrettyHandler) writeDivider(buf []byte) []byte {
	return append(buf, " "+h.kind.Grey()+"|"+h.kind.Reset()+" "...)
}

func (h *PrettyHandler) writeLevel(buf []byte, level slog.Level) []byte {
	var color string
	switch {
	case level < slog.LevelInfo:
		color = h.kind.Cyan()
	case level < slog.LevelWarn:
		color = h.kind.Green()
	case level < slog.LevelError:
		color = h.kind.Color256(214) // Orange
	default:
		color = h.kind.Red()
	}
	buf = append(buf, color...)
	buf = append(buf, level.String()...)
	return append(buf, h.kind.Reset()...)
}

func (h *PrettyHandler) writeDateTime(buf []byte, t time.Time) []byte {
	if !t.IsZero() {
		buf = h.writeDate(buf, t)
		buf = h.writeTime(buf, t)
	}
	return buf
}

func (h *PrettyHandler) writeDate(buf []byte, t time.Time) []byte {
	buf = h.writeDivider(buf)
	buf = append(buf, t.Format("2006-01-02")...)
	return buf
}

func (h *PrettyHandler) writeTime(buf []byte, t time.Time) []byte {
	buf = h.writeDivider(buf)
	buf = append(buf, t.Format("15:04:05.000")...)
	return buf
}

func (h *PrettyHandler) writeMessage(buf []byte, msg string) []byte {
	if msg == "" {
		return buf
	}
	buf = h.writeDivider(buf)
	buf = append(buf, h.kind.Green()...)
	buf = appendEscaped(buf, msg)
	buf = append(buf, h.kind.Reset()...)
	return buf
}

// appendEscaped appends s to buf, indenting the lines after the first and escaping invalid UTF-8 and control characters
// other than tab, so that s can neither start a line of its own nor send control sequences to a terminal.
func appendEscaped(buf []byte, s string) []byte {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '\n':
			buf = append(buf, "\n    "...)
		case r == utf8.RuneError && size == 1:
			buf = append(buf, '\\', 'x', hexDigits[s[i]>>4], hexDigits[s[i]&0xf])
		case r != '\t' && unicode.IsControl(r):
			quoted := strconv.QuoteRune(r)
			buf = append(buf, quoted[1:len(quoted)-1]...)
		default:
			buf = append(buf, s[i:i+size]...)
		}
		i += size
	}
	return buf
}

func (h *PrettyHandler) writeCaller(buf []byte, pc uintptr) []byte {
	if pc == 0 || !h.addSource {
		return buf
	}
	f, _ := runtime.CallersFrames([]uintptr{pc}).Next()
	if f.File == "" {
		return buf
	}
	buf = h.writeDivider(buf)
	return append(buf, h.kind.Dim()+h.kind.Yellow()+xruntime.StackTracePath(f.Function, f.File)+":"+
		strconv.Itoa(f.Line)+h.kind.Reset()...)
}

// collectAttrs formats the attributes of r with a JSON handler of its own, so that no lock is held while LogValuers and
// ReplaceAttr run, as they may log through this handler.
func (h *PrettyHandler) collectAttrs(ctx context.Context, r *slog.Record) (textAttr string, stacks [][]string, err error) {
	var capture attrCapture
	opts := h.opts
	opts.ReplaceAttr = capture.replaceAttr(h.opts.ReplaceAttr)
	var buf bytes.Buffer
	var handler slog.Handler = slog.NewJSONHandler(&buf, &opts)
	for _, op := range h.ops {
		if op.attrs == nil {
			handler = handler.WithGroup(op.group)
		} else {
			handler = handler.WithAttrs(op.attrs)
		}
	}
	// The JSON handler always passes the record's level and message to ReplaceAttr, and its time when set.
	capture.builtins = 2
	if !r.Time.IsZero() {
		capture.builtins++
	}
	if err = handler.Handle(ctx, *r); err != nil {
		return "", nil, err
	}
	return strings.TrimRight(buf.String(), "\n"), capture.stacks, nil
}

func (h *PrettyHandler) writeAttributes(buf []byte, attrs string) []byte {
	if attrs == "" || attrs == "{}" {
		return buf
	}
	buf = h.writeDivider(buf)
	// The JSON encoding leaves DEL, the C1 control characters and the invalid UTF-8 of json.Marshaler output unescaped.
	for i := 0; i < len(attrs); {
		r, size := utf8.DecodeRuneInString(attrs[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			buf = utf8.AppendRune(buf, utf8.RuneError)
		case unicode.IsControl(r):
			buf = append(buf, '\\', 'u', '0', '0', hexDigits[r>>4], hexDigits[r&0xf])
		default:
			buf = append(buf, attrs[i:i+size]...)
		}
		i += size
	}
	return buf
}

func (h *PrettyHandler) writeStack(buf []byte, stack []string) []byte {
	if len(stack) == 0 {
		return buf
	}
	buf = append(buf, "\n    "...)
	buf = append(buf, h.kind.Dim()...)
	buf = append(buf, h.kind.Yellow()...)
	for i, line := range stack {
		if i != 0 {
			buf = append(buf, "\n    "...)
		}
		buf = appendEscaped(buf, line)
	}
	buf = append(buf, h.kind.Reset()...)
	return buf
}

// Enabled implements slog.Handler.
func (h *PrettyHandler) Enabled(_ context.Context, level slog.Level) bool {
	minLevel := slog.LevelInfo
	if h.opts.Level != nil {
		minLevel = h.opts.Level.Level()
	}
	return level >= minLevel
}

// WithAttrs implements slog.Handler.
func (h *PrettyHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	clone := *h
	// Resolve the LogValuers once, as slog's own handlers do, rather than each time collectAttrs passes attrs on.
	clone.ops = append(slices.Clip(h.ops), handlerOp{attrs: resolveAttrs(attrs)})
	return &clone
}

// resolveAttrs returns a copy of attrs with their LogValuers resolved, including those within groups.
func resolveAttrs(attrs []slog.Attr) []slog.Attr {
	resolved := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		a.Value = a.Value.Resolve()
		if a.Value.Kind() == slog.KindGroup {
			a.Value = slog.GroupValue(resolveAttrs(a.Value.Group())...)
		}
		resolved[i] = a
	}
	return resolved
}

// WithGroup implements slog.Handler.
func (h *PrettyHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	clone := *h
	clone.ops = append(slices.Clip(h.ops), handlerOp{group: name})
	return &clone
}

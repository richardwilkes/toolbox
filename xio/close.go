// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

// Package xio provides i/o utilities.
package xio

import (
	"io"
	"log/slog"
	"time"

	"github.com/richardwilkes/toolbox/v2/errs"
)

// Bounds applied by DiscardAndCloseIgnoringErrors when draining a reader before closing it, mirroring the limits
// net/http uses when it drains a response body on Close (Go 1.27).
const (
	drainOnCloseByteLimit = 256 * 1024
	drainOnCloseTimeLimit = 50 * time.Millisecond
)

// CloseIgnoringErrors closes the closer and ignores any error it might produce. Should only be used for read-only
// streams of data where closing should never cause an error.
func CloseIgnoringErrors(closer io.Closer) {
	_ = closer.Close() //nolint:errcheck // intentionally ignoring any error
}

// DiscardAndCloseIgnoringErrors reads and discards any content remaining in the reader, then closes it. Draining lets a
// keep-alive HTTP/1.1 connection be reused rather than discarded. The drain is bounded to drainOnCloseByteLimit bytes
// and drainOnCloseTimeLimit of wall-clock time (the same bounds net/http applies when draining a response body on
// Close), so an oversized or slow-trickling source can't make closing expensive. The time bound is enforced by closing
// the reader out from under an in-flight read and returning without waiting for that read to finish, so the reader
// must tolerate a concurrent Close (net/http client response bodies and os.File do; net/http server request bodies
// don't, as their Close waits for the read to finish).
func DiscardAndCloseIgnoringErrors(rc io.ReadCloser) {
	drained := make(chan struct{})
	go func() {
		_, _ = io.CopyN(io.Discard, rc, drainOnCloseByteLimit) //nolint:errcheck // intentionally ignoring any error
		close(drained)
	}()
	timer := time.NewTimer(drainOnCloseTimeLimit)
	select {
	case <-drained:
		timer.Stop()
	case <-timer.C:
		// Don't wait for the in-flight read after closing: a net/http client response body's Close doesn't interrupt
		// it, as net/http first spends up to its own time bound draining the body before closing the connection.
	}
	CloseIgnoringErrors(rc)
}

// CloseLoggingErrors closes the closer and logs any errors that occur to the default logger.
func CloseLoggingErrors(closer io.Closer) {
	CloseLoggingErrorsTo(slog.Default(), closer)
}

// CloseLoggingErrorsTo closes the closer and logs any errors that occur to the provided logger.
func CloseLoggingErrorsTo(logger *slog.Logger, closer io.Closer) {
	if err := closer.Close(); err != nil {
		errs.LogTo(logger, err)
	}
}

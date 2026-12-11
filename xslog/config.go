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
	"flag"
	"log/slog"
	"os"
	"strconv"

	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/xflag"
)

// LogFlagPriority is the priority used when adding the automatic post-parse function for the log flags.
const LogFlagPriority = -5

// Config holds the configuration for logging.
type Config struct {
	// RotatorCfg configures the log file.
	RotatorCfg Rotator
	// LogLevel is the minimum level logged. Defaults to slog.LevelInfo.
	LogLevel LevelValue
	// Console copies the log output to stdout when true. Its value when AddFlags is called is the default: if true,
	// AddFlags adds the -quiet and -q flags to turn it off; otherwise, the -console flag to turn it on.
	Console bool
}

// AddFlags adds command-line flags for configuring logging, plus a post-parse function that sets up the default slog
// logger. The post-parse function only runs if xflag.Parse is used rather than flag.Parse.
func (c *Config) AddFlags() {
	c.RotatorCfg.AddFlags()
	c.LogLevel.AddFlags()
	if c.Console {
		quietUsage := i18n.Text("Suppress the log output to the console")
		quietFunc := func(value string) error {
			quiet, err := strconv.ParseBool(value)
			if err != nil {
				return err
			}
			c.Console = !quiet
			return nil
		}
		flag.BoolFunc("quiet", quietUsage, quietFunc)
		flag.BoolFunc("q", quietUsage, quietFunc)
	} else {
		flag.BoolVar(&c.Console, "console", false, i18n.Text("Copy the log output to the console"))
	}
	xflag.AddPostParseFunc(LogFlagPriority, func() {
		// Fan out at the handler level rather than through an io.MultiWriter so each handler detects color support from
		// its own writer.
		newOpts := func() *PrettyOptions {
			return &PrettyOptions{
				HandlerOptions: slog.HandlerOptions{
					AddSource: true,
					Level:     c.LogLevel,
				},
			}
		}
		var handler slog.Handler = NewPrettyHandler(c.RotatorCfg.NewWriteCloser(), newOpts())
		if c.Console {
			handler = NewMultiHandler(handler, NewPrettyHandler(os.Stdout, newOpts()))
		}
		slog.SetDefault(slog.New(handler))
	})
}

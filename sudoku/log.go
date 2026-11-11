// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"fmt"
	"log"
	"os"
	"strings"
)

type logLevel int

const (
	levelDebug logLevel = iota
	levelInfo
	levelWarn
	levelError
	levelSilent
)

func parseLogLevel(value string) (logLevel, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "debug", "trace":
		return levelDebug, nil
	case "info":
		return levelInfo, nil
	case "", "warn", "warning":
		return levelWarn, nil
	case "error":
		return levelError, nil
	case "silent", "none", "off":
		return levelSilent, nil
	default:
		return 0, fmt.Errorf("invalid log_level %q", value)
	}
}

// logger writes to stderr, which the core captures for the plugin.
type logger struct {
	level  logLevel
	output *log.Logger
}

func newLogger(level logLevel) *logger {
	return &logger{level: level, output: log.New(os.Stderr, "sudoku-plugin: ", log.LstdFlags)}
}

func (l *logger) log(level logLevel, tag string, args ...any) {
	if l == nil || level < l.level {
		return
	}
	l.output.Print(append([]any{tag, " "}, args...)...)
}

func (l *logger) Debug(args ...any) { l.log(levelDebug, "DEBUG", args...) }
func (l *logger) Info(args ...any)  { l.log(levelInfo, "INFO", args...) }
func (l *logger) Warn(args ...any)  { l.log(levelWarn, "WARN", args...) }
func (l *logger) Error(args ...any) { l.log(levelError, "ERROR", args...) }

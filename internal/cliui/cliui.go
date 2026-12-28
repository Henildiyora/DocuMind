// Package cliui holds small terminal output helpers shared across CLI commands:
// coloring (auto-disabled on non-TTY) and simple status lines.
package cliui

import (
	"fmt"
	"os"

	"github.com/mattn/go-isatty"
)

var colorEnabled = isatty.IsTerminal(os.Stdout.Fd()) || isatty.IsCygwinTerminal(os.Stdout.Fd())

// ANSI color codes, applied only when stdout is a TTY.
const (
	reset  = "\033[0m"
	bold   = "\033[1m"
	dim    = "\033[2m"
	red    = "\033[31m"
	green  = "\033[32m"
	yellow = "\033[33m"
	cyan   = "\033[36m"
)

func wrap(code, s string) string {
	if !colorEnabled {
		return s
	}
	return code + s + reset
}

// Bold, Dim, Green, Yellow, Red, and Cyan colorize a string for terminal output.
func Bold(s string) string   { return wrap(bold, s) }
func Dim(s string) string    { return wrap(dim, s) }
func Green(s string) string  { return wrap(green, s) }
func Yellow(s string) string { return wrap(yellow, s) }
func Red(s string) string    { return wrap(red, s) }
func Cyan(s string) string   { return wrap(cyan, s) }

// Info prints an informational line to stdout.
func Info(format string, a ...any) {
	fmt.Fprintln(os.Stdout, fmt.Sprintf(format, a...))
}

// Success prints a green status line to stdout.
func Success(format string, a ...any) {
	fmt.Fprintln(os.Stdout, Green(fmt.Sprintf(format, a...)))
}

// Warn prints a yellow warning line to stderr.
func Warn(format string, a ...any) {
	fmt.Fprintln(os.Stderr, Yellow(fmt.Sprintf(format, a...)))
}

// Errorln prints a red error line to stderr.
func Errorln(format string, a ...any) {
	fmt.Fprintln(os.Stderr, Red(fmt.Sprintf(format, a...)))
}

// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"fmt"
	"os"
	"runtime/pprof"
	"testing"
)

// TestMain fails the package when a test, such as a language server session,
// leaves a goroutine blocked on something nothing can ever unblock.
func TestMain(m *testing.M) {
	code := m.Run()
	if code == 0 {
		report, err := leakedGoroutines()
		if err != nil || report != "" {
			_, _ = fmt.Fprintf(os.Stderr, "goroutine leak check: err=%v\n%s", err, report)
			code = 1
		}
	}
	os.Exit(code)
}

// leakedGoroutines returns the leaked stacks, or an empty string when there
// are none. Writing the profile is what runs detection.
func leakedGoroutines() (string, error) {
	var report bytes.Buffer
	if err := pprof.Lookup("goroutineleak").WriteTo(&report, 1); err != nil {
		return "", err
	}
	if bytes.HasPrefix(report.Bytes(), []byte("goroutineleak profile: total 0\n")) {
		return "", nil
	}
	return report.String(), nil
}

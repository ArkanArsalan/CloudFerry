//go:build !windows

package main

import "testing"

// testHome is for Windows (testhome_windows_test.go): elsewhere HOME says it all.
func testHome(testing.TB, string) {}

package main

// mayRun says why "cloudferry run" must not start, nil if it may. Only Windows
// has a reason (platform_windows.go).
var mayRun = func() error { return nil }

// refuseCutOff refuses while the programs in dir may be of two versions.
func refuseCutOff(dir string) error {
	return nil
}

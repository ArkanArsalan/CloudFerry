//go:build !linux

package main

import "errors"

func init() {
	newService = func() (serviceOps, error) { return nil, errors.New("not supported on this OS yet") }
}

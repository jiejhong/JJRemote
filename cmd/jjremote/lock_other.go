//go:build !windows && !linux && !darwin

package main

import "errors"

func lockData(_ string) (func(), error) {
	return nil, errors.New("data lifecycle unsupported on this OS")
}

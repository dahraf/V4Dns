//go:build !linux

package main

import (
	"errors"
	"os"
)

func lockMutation() (*os.File, error) {
	return nil, errors.New("changing DNS requires Linux")
}

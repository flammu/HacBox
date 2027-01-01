//go:build !windows

package userfile

import "os"

func CreateEndpointTemp(dir string) (*os.File, error) { return os.CreateTemp(dir, ".endpoint-*") }

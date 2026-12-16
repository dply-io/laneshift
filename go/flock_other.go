//go:build !unix

package laneshift

import "os"

// flock does nothing outside unix: a read can catch PHP mid-write and see a guest.
func flock(*os.File, bool) error { return nil }

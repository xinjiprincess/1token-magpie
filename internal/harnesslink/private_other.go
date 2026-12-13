//go:build !unix && !windows

package harnesslink

func privateDirectory(string) error { return ErrStore }

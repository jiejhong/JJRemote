//go:build !linux && !darwin && !windows

package artifact

import "os"

func openAbsolute(string) (*os.File, error)              { return nil, ErrUnavailable }
func openChild(*os.File, string, bool) (*os.File, error) { return nil, ErrUnavailable }
func fileIdentity(*os.File) (fileMeta, error)            { return fileMeta{}, ErrUnavailable }

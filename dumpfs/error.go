package dumpfs

import "errors"

var (
	ErrNoFilePath   = errors.New("no filepath provided")
	ErrDirNoWR      = errors.New("directory doesn't exists or writable")
	ErrCorruptEntry = errors.New("corrupt dump entry")
)

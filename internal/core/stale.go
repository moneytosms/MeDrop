package core

import "os"

// programFile is a program as it was on disk when this engine started. An
// update swaps the file, and the old engine keeps running until restarted.
type programFile struct {
	path string
	info os.FileInfo
}

var engine = startedFrom(os.Executable())

func startedFrom(path string, err error) programFile {
	if err != nil {
		return programFile{}
	}
	info, err := os.Stat(path)
	if err != nil {
		return programFile{}
	}
	return programFile{path, info}
}

// replaced is false when the file is gone: there is nothing newer to start.
func (p programFile) replaced() bool {
	if p.info == nil {
		return false
	}
	now, err := os.Stat(p.path)
	return err == nil && (now.Size() != p.info.Size() || !now.ModTime().Equal(p.info.ModTime()))
}

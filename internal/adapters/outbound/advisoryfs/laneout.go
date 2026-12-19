package advisoryfs

import (
	"errors"
	"io/fs"

	"github.com/arxdsilva/ai-loops/internal/platform/loopsdir"
	"github.com/arxdsilva/ai-loops/internal/platform/saferead"
)

// maxLaneOut caps a lane's out.md, which holds three short sections.
const maxLaneOut = 1 << 20

// ReadLaneOut reads <clone>/.loops/advisory/out.md, "" when there is none. The
// lane owns the file, so a link, anything but a regular file, and one over
// maxLaneOut is an error that wraps saferead.ErrRefused.
func ReadLaneOut(worktree string) (string, error) {
	b, err := saferead.File(worktree, loopsdir.Name+"/advisory/out.md", maxLaneOut)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

// LaneOut is ReadLaneOut for the output file: what cannot be read is as if the
// lane had not written it.
func (f *Files) LaneOut(worktree string) (string, bool) {
	s, err := ReadLaneOut(worktree)
	return s, err == nil && s != ""
}

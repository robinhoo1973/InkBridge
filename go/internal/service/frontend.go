package service

import (
	"github.com/robinhoo1973/go-kindle"
	we "github.com/robinhoo1973/go-weread"
)

// WeReadAPIHelp is shown when WeRead reports that its API/Skill is disabled.
const WeReadAPIHelp = we.APIHelp

// WeReadAPIDisabled reports whether login output indicates the official
// WeRead API/Skill is disabled.
func WeReadAPIDisabled(text string) bool {
	return we.APIDisabled(text)
}

// KindleMountPoint returns the current mount path and whether a Kindle
// partition was detected; an empty path means detected but not mounted.
func (a *App) KindleMountPoint() (string, bool) {
	part, ok := kindle.FindPartition()
	return part.Mount, ok
}

// MountKindle mounts a detected Kindle and reports whether this call mounted it.
func (a *App) MountKindle() (string, bool, error) {
	return kindle.EnsureMounted()
}

// UnmountKindle best-effort unmounts a volume previously mounted here.
func (a *App) UnmountKindle(root string) {
	kindle.Unmount(root)
}

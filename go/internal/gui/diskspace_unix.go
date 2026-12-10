//go:build !windows

package gui

import "golang.org/x/sys/unix"

type diskSpace struct {
	Total    uint64
	Free     uint64
	ReadOnly bool
}

func readDiskSpace(path string) (diskSpace, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return diskSpace{}, err
	}
	blockSize := uint64(st.Bsize)
	return diskSpace{
		Total: uint64(st.Blocks) * blockSize,
		// Bavail is what an unprivileged process can use; Bfree includes
		// root-reserved blocks and would overstate the user's free space.
		Free: uint64(st.Bavail) * blockSize,
		// ST_RDONLY / MNT_RDONLY share bit 0 on Linux and macOS.
		ReadOnly: st.Flags&1 != 0,
	}, nil
}

package backup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// restoreReserve stays free while a VM is unpacked: other VMs run on this disk.
var restoreReserve int64 = 1 << 30

var errBadSize = engine.Conflict("The backup is damaged: a disk does not have the size it should have.")

// allocated is the space that a file takes on its disk: disks of VMs have holes.
func allocated(path string) (used, size int64, err error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, 0, err
	}
	used = fi.Size()
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		used = st.Blocks * 512
	}
	return used, fi.Size(), nil
}

// unpackSparse unpacks a compressed file of a backup into the new file dst.
// Blocks of zeros become holes, so a disk takes no more space than before.
func unpackSparse(ctx context.Context, dir, name, dst string, size int64, add func(int64)) error {
	src, done, err := openGzip(dir, name)
	if err != nil {
		return err
	}
	defer done()
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	r := &countReader{ctx: ctx, r: src, add: add}
	buf, zeros := make([]byte, 64<<10), make([]byte, 64<<10)
	for off := int64(0); err == nil; {
		var n int
		n, err = io.ReadFull(r, buf)
		if off+int64(n) > size {
			err = errBadSize
			break
		}
		if off%(64<<20) == 0 && freeBytes(filepath.Dir(dst)) < restoreReserve { // the size in the backup may be wrong
			err = engine.Conflict("Not enough space on this Mac to unpack the VM.")
			break
		}
		if n > 0 && !bytes.Equal(buf[:n], zeros[:n]) {
			if _, werr := f.WriteAt(buf[:n], off); werr != nil {
				err = werr
			}
		}
		off += int64(n)
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil
		if r.n != size {
			err = errBadSize
		}
	}
	if err == nil {
		err = f.Truncate(size)
	}
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

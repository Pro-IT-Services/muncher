package books

import (
	"crypto/md5"
	"encoding/hex"
	"io"
)

// PartialMD5 is KOReader's id of a document (its "binary" digest, used by
// KOReader sync): the MD5 of 1 KiB samples at offsets 1024·4^i for i from
// -1 to 10, stopping at the first sample past the end of the file. As in
// KOReader (util.partialMD5), the offset for i = -1 is 0: LuaJIT's
// bit.lshift(1024, -2) shifts by 30, which overflows 32 bits to 0. A
// sample cut short by the end of the file counts as far as it goes.
func PartialMD5(r io.ReaderAt) (string, error) {
	h := md5.New()
	buf := make([]byte, 1024)
	for i := -1; i <= 10; i++ {
		var off int64
		if i >= 0 {
			off = 1024 << (2 * i)
		}
		n, err := r.ReadAt(buf, off)
		if err != nil && err != io.EOF {
			return "", err
		}
		if n == 0 {
			break
		}
		h.Write(buf[:n])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

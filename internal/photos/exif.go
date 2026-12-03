// Package photos reads what photo files say about themselves (EXIF: when,
// with what, where, which way up) and makes pictures of them for browsers:
// thumbnails and screen-sized views, with FFmpeg, LibRaw for camera RAW
// files when it is installed, or the preview cameras embed in RAW files.
//
// The EXIF reader is written for this package: it reads the TIFF structure
// inside JPEG, PNG, WebP, HEIC/HEIF/AVIF and TIFF-based RAW files (CR2,
// NEF, ARW, DNG, ORF, RW2, PEF, SRW), Fujifilm RAF and Canon CR3, with
// bounds checks and limits, so a broken or hostile file only yields less.
package photos

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"strconv"
	"strings"
)

// Formats by file extension: what the scan files as photos.
var formats = map[string]string{
	".jpg": "jpeg", ".jpeg": "jpeg", ".jpe": "jpeg", ".png": "png", ".webp": "webp", ".gif": "gif",
	".heic": "heic", ".heif": "heic", ".hif": "heic", ".avif": "avif",
	".cr2": "raw", ".cr3": "raw", ".nef": "raw", ".nrw": "raw", ".arw": "raw", ".srf": "raw", ".sr2": "raw",
	".dng": "raw", ".raf": "raw", ".orf": "raw", ".rw2": "raw", ".pef": "raw", ".srw": "raw", ".x3f": "raw",
	".3fr": "raw", ".iiq": "raw", ".erf": "raw", ".mrw": "raw", ".kdc": "raw",
}

// Format is a photo file's format ("" for other files).
func Format(name string) string { return formats[strings.ToLower(path.Ext(name))] }

// BrowserFormat reports whether browsers show the format as it is.
func BrowserFormat(f string) bool { return f == "jpeg" || f == "png" || f == "webp" || f == "gif" }

// Info is what a photo file says about itself.
type Info struct {
	Format      string
	TakenAt     string // YYYY-MM-DDTHH:MM:SS as the camera kept it
	Width       int
	Height      int
	Orientation int // 1 to 8; 0 when unknown
	Make        string
	Model       string
	Lens        string
	Exposure    string  // "1/250", "2"
	Aperture    float64 // f-number
	ISO         int
	FocalMm     float64
	HasGPS      bool
	Latitude    float64
	Longitude   float64
	Altitude    *float64
}

// maxRead caps how much of a file is read to find its metadata.
const maxRead = 32 << 20

// ReadInfo reads a photo's metadata. A file without EXIF gives an Info
// with only what its header says; err is for files that cannot be read.
func ReadInfo(file string) (Info, error) {
	info := Info{Format: Format(file)}
	f, err := os.Open(file)
	if err != nil {
		return info, err
	}
	defer f.Close()
	head := make([]byte, 64)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return info, err
	}
	r := io.LimitReader(f, maxRead)
	switch {
	case bytes.HasPrefix(head, []byte{0xFF, 0xD8}):
		data, _ := io.ReadAll(io.LimitReader(r, 4<<20)) // EXIF is near the start
		readJPEG(data, &info)
	case bytes.HasPrefix(head, []byte("\x89PNG")):
		data, _ := io.ReadAll(r)
		readPNG(data, &info)
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		data, _ := io.ReadAll(r)
		readWebP(data, &info)
	case bytes.HasPrefix(head, []byte("GIF8")) && len(head) >= 10:
		info.Width, info.Height = int(binary.LittleEndian.Uint16(head[6:])), int(binary.LittleEndian.Uint16(head[8:]))
	case bytes.HasPrefix(head, []byte("FUJIFILMCCD-RAW")):
		data, _ := io.ReadAll(r)
		if off, ln := rafJPEG(data); ln > 0 {
			readJPEG(data[off:off+ln], &info)
		}
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		data, _ := io.ReadAll(r)
		readBMFF(data, &info)
	case isTIFF(head):
		data, _ := io.ReadAll(r)
		t := parseTIFF(data)
		t.apply(&info)
	default:
		return info, nil
	}
	return info, nil
}

// ── TIFF ─────────────────────────────────────────────────────────────────

func isTIFF(h []byte) bool {
	if len(h) < 4 {
		return false
	}
	return (h[0] == 'I' && h[1] == 'I' && (h[2] == 42 || h[2] == 0x55 || string(h[2:4]) == "RO" || string(h[2:4]) == "RS")) ||
		(h[0] == 'M' && h[1] == 'M' && h[3] == 42)
}

type tag struct {
	typ   uint16
	count uint32
	val   []byte // the value bytes, bounds-checked
}

type tiff struct {
	bo    binary.ByteOrder
	data  []byte
	ifd0  map[uint16]tag
	exif  map[uint16]tag
	gps   map[uint16]tag
	subs  []map[uint16]tag // IFD1 and SubIFDs: previews
	valid bool
}

var typeSize = map[uint16]uint32{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 6: 1, 7: 1, 8: 2, 9: 4, 10: 8, 11: 4, 12: 8, 13: 4}

func parseTIFF(data []byte) *tiff {
	t := &tiff{data: data}
	if len(data) < 8 || !isTIFF(data) {
		return t
	}
	if data[0] == 'I' {
		t.bo = binary.LittleEndian
	} else {
		t.bo = binary.BigEndian
	}
	off := t.bo.Uint32(data[4:])
	var next uint32
	t.ifd0, next = t.ifd(off)
	if t.ifd0 == nil {
		return t
	}
	t.valid = true
	if p, ok := t.u32(t.ifd0, 0x8769); ok {
		t.exif, _ = t.ifd(p)
	}
	if p, ok := t.u32(t.ifd0, 0x8825); ok {
		t.gps, _ = t.ifd(p)
	}
	if next != 0 {
		if m, _ := t.ifd(next); m != nil {
			t.subs = append(t.subs, m)
		}
	}
	if sub, ok := t.ifd0[0x14a]; ok {
		for i := uint32(0); i < sub.count && i < 8; i++ {
			if p, ok := t.num(sub, i); ok {
				if m, _ := t.ifd(uint32(p)); m != nil {
					t.subs = append(t.subs, m)
				}
			}
		}
	}
	return t
}

// ifd reads one image file directory at off.
func (t *tiff) ifd(off uint32) (map[uint16]tag, uint32) {
	d := t.data
	if off < 8 || uint64(off)+2 > uint64(len(d)) {
		return nil, 0
	}
	n := uint32(t.bo.Uint16(d[off:]))
	if n == 0 || n > 1000 || uint64(off)+2+uint64(n)*12+4 > uint64(len(d)) {
		return nil, 0
	}
	m := make(map[uint16]tag, n)
	for i := uint32(0); i < n; i++ {
		e := d[off+2+i*12:]
		id, typ, count := t.bo.Uint16(e), t.bo.Uint16(e[2:]), t.bo.Uint32(e[4:])
		size := uint64(typeSize[typ]) * uint64(count)
		if size == 0 || count > 1<<20 {
			continue
		}
		var val []byte
		if size <= 4 {
			val = e[8 : 8+size]
		} else {
			p := uint64(t.bo.Uint32(e[8:]))
			if p+size > uint64(len(d)) {
				continue
			}
			val = d[p : p+size]
		}
		m[id] = tag{typ, count, val}
	}
	return m, t.bo.Uint32(d[off+2+n*12:])
}

// num reads the i-th number of a tag of an integer type.
func (t *tiff) num(g tag, i uint32) (uint64, bool) {
	sz := typeSize[g.typ]
	if i >= g.count || uint64(i+1)*uint64(sz) > uint64(len(g.val)) {
		return 0, false
	}
	b := g.val[i*sz:]
	switch g.typ {
	case 1, 7:
		return uint64(b[0]), true
	case 3:
		return uint64(t.bo.Uint16(b)), true
	case 4, 13:
		return uint64(t.bo.Uint32(b)), true
	}
	return 0, false
}

func (t *tiff) u32(m map[uint16]tag, id uint16) (uint32, bool) {
	g, ok := m[id]
	if !ok {
		return 0, false
	}
	v, ok := t.num(g, 0)
	return uint32(v), ok
}

// rat reads the i-th rational (signed or not) of a tag.
func (t *tiff) rat(g tag, i uint32) (float64, bool) {
	if (g.typ != 5 && g.typ != 10) || i >= g.count || uint64(i+1)*8 > uint64(len(g.val)) {
		return 0, false
	}
	b := g.val[i*8:]
	if g.typ == 10 {
		n, d := int32(t.bo.Uint32(b)), int32(t.bo.Uint32(b[4:]))
		if d == 0 {
			return 0, false
		}
		return float64(n) / float64(d), true
	}
	n, d := t.bo.Uint32(b), t.bo.Uint32(b[4:])
	if d == 0 {
		return 0, false
	}
	return float64(n) / float64(d), true
}

func (t *tiff) str(m map[uint16]tag, id uint16) string {
	g, ok := m[id]
	if !ok || (g.typ != 2 && g.typ != 7) {
		return ""
	}
	s := string(g.val)
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(strings.ToValidUTF8(s, ""))
}

// exifTime turns "2023:07:14 18:22:05" into "2023-07-14T18:22:05".
func exifTime(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < 19 || s[4] != ':' || s[7] != ':' || s[10] != ' ' || strings.HasPrefix(s, "0000") {
		return ""
	}
	if _, err := strconv.Atoi(s[:4]); err != nil {
		return ""
	}
	return s[:4] + "-" + s[5:7] + "-" + s[8:10] + "T" + s[11:19]
}

func (t *tiff) apply(info *Info) {
	if !t.valid {
		return
	}
	if v := t.str(t.ifd0, 0x10f); v != "" {
		info.Make = v
	}
	if v := t.str(t.ifd0, 0x110); v != "" {
		info.Model = v
	}
	if v, ok := t.u32(t.ifd0, 0x112); ok && v >= 1 && v <= 8 {
		info.Orientation = int(v)
	}
	if info.Width == 0 {
		if w, ok := t.u32(t.exif, 0xa002); ok {
			info.Width = int(w)
		}
		if h, ok := t.u32(t.exif, 0xa003); ok {
			info.Height = int(h)
		}
	}
	if info.Width == 0 && info.Format != "raw" {
		if w, ok := t.u32(t.ifd0, 0x100); ok {
			info.Width = int(w)
		}
		if h, ok := t.u32(t.ifd0, 0x101); ok {
			info.Height = int(h)
		}
	}
	for _, id := range []uint16{0x9003, 0x9004, 0x132} {
		src := t.exif
		if id == 0x132 {
			src = t.ifd0
		}
		if v := exifTime(t.str(src, id)); v != "" {
			info.TakenAt = v
			break
		}
	}
	if g, ok := t.exif[0x829a]; ok {
		if v, ok := t.rat(g, 0); ok && v > 0 {
			if v < 1 {
				info.Exposure = "1/" + strconv.Itoa(int(math.Round(1/v)))
			} else {
				info.Exposure = strconv.FormatFloat(v, 'f', -1, 64)
			}
		}
	}
	if g, ok := t.exif[0x829d]; ok {
		if v, ok := t.rat(g, 0); ok && v > 0 {
			info.Aperture = math.Round(v*10) / 10
		}
	}
	if v, ok := t.u32(t.exif, 0x8827); ok && v > 0 {
		info.ISO = int(v)
	}
	if g, ok := t.exif[0x920a]; ok {
		if v, ok := t.rat(g, 0); ok && v > 0 {
			info.FocalMm = math.Round(v*10) / 10
		}
	}
	if v := t.str(t.exif, 0xa434); v != "" {
		info.Lens = v
	}
	t.applyGPS(info)
}

func (t *tiff) applyGPS(info *Info) {
	if t.gps == nil {
		return
	}
	deg := func(id uint16) (float64, bool) {
		g, ok := t.gps[id]
		if !ok || g.count < 3 {
			return 0, false
		}
		d, ok1 := t.rat(g, 0)
		m, ok2 := t.rat(g, 1)
		s, ok3 := t.rat(g, 2)
		if !ok1 || !ok2 || !ok3 {
			return 0, false
		}
		return d + m/60 + s/3600, true
	}
	lat, ok1 := deg(2)
	lon, ok2 := deg(4)
	if !ok1 || !ok2 || (lat == 0 && lon == 0) || lat > 90 || lon > 180 {
		return
	}
	if strings.EqualFold(t.str(t.gps, 1), "S") {
		lat = -lat
	}
	if strings.EqualFold(t.str(t.gps, 3), "W") {
		lon = -lon
	}
	info.HasGPS, info.Latitude, info.Longitude = true, lat, lon
	if g, ok := t.gps[6]; ok {
		if a, ok := t.rat(g, 0); ok {
			if ref, ok := t.gps[5]; ok && len(ref.val) > 0 && ref.val[0] == 1 {
				a = -a
			}
			info.Altitude = &a
		}
	}
}

// ── containers ───────────────────────────────────────────────────────────

func readJPEG(d []byte, info *Info) {
	for i := 2; i+4 <= len(d); {
		if d[i] != 0xFF {
			return
		}
		marker := d[i+1]
		if marker == 0xD8 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			i += 2
			continue
		}
		if marker == 0xD9 || marker == 0xDA {
			return
		}
		ln := int(binary.BigEndian.Uint16(d[i+2:]))
		if ln < 2 || i+2+ln > len(d) {
			return
		}
		seg := d[i+4 : i+2+ln]
		switch {
		case marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")):
			parseTIFF(seg[6:]).apply(info)
		case marker >= 0xC0 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC && len(seg) >= 5:
			info.Height, info.Width = int(binary.BigEndian.Uint16(seg[1:])), int(binary.BigEndian.Uint16(seg[3:]))
		}
		i += 2 + ln
	}
}

func readPNG(d []byte, info *Info) {
	for i := 8; i+12 <= len(d); {
		ln := int(binary.BigEndian.Uint32(d[i:]))
		typ := string(d[i+4 : i+8])
		if ln < 0 || i+12+ln > len(d) {
			return
		}
		body := d[i+8 : i+8+ln]
		switch typ {
		case "IHDR":
			if ln >= 8 {
				info.Width, info.Height = int(binary.BigEndian.Uint32(body)), int(binary.BigEndian.Uint32(body[4:]))
			}
		case "eXIf":
			w, h := info.Width, info.Height
			parseTIFF(body).apply(info)
			info.Width, info.Height = w, h
		case "IEND":
			return
		}
		i += 12 + ln
	}
}

func readWebP(d []byte, info *Info) {
	for i := 12; i+8 <= len(d); {
		typ := string(d[i : i+4])
		ln := int(binary.LittleEndian.Uint32(d[i+4:]))
		if ln < 0 || i+8+ln > len(d) {
			return
		}
		body := d[i+8 : i+8+ln]
		switch typ {
		case "VP8X":
			if ln >= 10 {
				info.Width = 1 + (int(body[4]) | int(body[5])<<8 | int(body[6])<<16)
				info.Height = 1 + (int(body[7]) | int(body[8])<<8 | int(body[9])<<16)
			}
		case "VP8 ":
			if ln >= 10 && info.Width == 0 {
				info.Width, info.Height = int(binary.LittleEndian.Uint16(body[6:]))&0x3fff, int(binary.LittleEndian.Uint16(body[8:]))&0x3fff
			}
		case "VP8L":
			if ln >= 5 && info.Width == 0 {
				b := binary.LittleEndian.Uint32(body[1:])
				info.Width, info.Height = int(b&0x3fff)+1, int((b>>14)&0x3fff)+1
			}
		case "EXIF":
			w, h := info.Width, info.Height
			body = bytes.TrimPrefix(body, []byte("Exif\x00\x00"))
			parseTIFF(body).apply(info)
			info.Width, info.Height = w, h
		}
		i += 8 + ln + ln%2
	}
}

func rafJPEG(d []byte) (int, int) {
	if len(d) < 92 {
		return 0, 0
	}
	off, ln := int(binary.BigEndian.Uint32(d[84:])), int(binary.BigEndian.Uint32(d[88:]))
	if off <= 0 || ln <= 0 || off+ln > len(d) {
		return 0, 0
	}
	return off, ln
}

// box is an ISO base media file box.
type box struct {
	typ        string
	start, end int // the body
}

func boxes(d []byte, start, end int) []box {
	var out []box
	for i := start; i+8 <= end && len(out) < 4096; {
		size := int(binary.BigEndian.Uint32(d[i:]))
		typ := string(d[i+4 : i+8])
		hdr := 8
		if size == 1 && i+16 <= end {
			size64 := binary.BigEndian.Uint64(d[i+8:])
			if size64 > uint64(end-i) {
				return out
			}
			size, hdr = int(size64), 16
		} else if size == 0 {
			size = end - i
		}
		if size < hdr || i+size > end {
			return out
		}
		out = append(out, box{typ, i + hdr, i + size})
		i += size
	}
	return out
}

func find(bs []box, typ string) *box {
	for i := range bs {
		if bs[i].typ == typ {
			return &bs[i]
		}
	}
	return nil
}

// readBMFF reads HEIC/HEIF/AVIF (EXIF item, image size) and Canon CR3
// (TIFF in CMT boxes).
func readBMFF(d []byte, info *Info) {
	top := boxes(d, 0, len(d))
	if moov := find(top, "moov"); moov != nil {
		readCR3(d, moov, info)
		return
	}
	meta := find(top, "meta")
	if meta == nil || meta.start+4 > meta.end {
		return
	}
	mb := boxes(d, meta.start+4, meta.end) // full box: version and flags first
	exifID := -1
	heifRot, heifMir := -1, -1
	if iinf := find(mb, "iinf"); iinf != nil && iinf.start+6 <= iinf.end {
		skip := 6 // version and flags, then a 16-bit entry count (32-bit from version 1)
		if d[iinf.start] != 0 {
			skip = 8
		}
		for _, e := range boxes(d, iinf.start+skip, iinf.end) {
			if e.typ != "infe" || e.start+12 > e.end || d[e.start] < 2 {
				continue
			}
			ver := d[e.start]
			p := e.start + 4
			var id int
			if ver == 2 {
				id = int(binary.BigEndian.Uint16(d[p:]))
				p += 2
			} else {
				id = int(binary.BigEndian.Uint32(d[p:]))
				p += 4
			}
			p += 2 // protection index
			if p+4 <= e.end && string(d[p:p+4]) == "Exif" {
				exifID = id
			}
		}
	}
	if iprp := find(mb, "iprp"); iprp != nil {
		if ipco := find(boxes(d, iprp.start, iprp.end), "ipco"); ipco != nil {
			// The largest image spatial extent is the picture's size; irot
			// (and imir) say how it is turned.
			rot, mir := -1, -1
			for _, p := range boxes(d, ipco.start, ipco.end) {
				switch {
				case p.typ == "ispe" && p.start+12 <= p.end:
					w, h := int(binary.BigEndian.Uint32(d[p.start+4:])), int(binary.BigEndian.Uint32(d[p.start+8:]))
					if w*h > info.Width*info.Height {
						info.Width, info.Height = w, h
					}
				case p.typ == "irot" && p.start < p.end:
					rot = int(d[p.start] & 3)
				case p.typ == "imir" && p.start < p.end:
					mir = int(d[p.start] & 1)
				}
			}
			heifRot, heifMir = rot, mir
		}
	}
	defer func() {
		// The HEIF properties are what turn the picture; EXIF only repeats it.
		if o := heifOrientation(heifRot, heifMir); o > 0 {
			info.Orientation = o
		}
	}()
	if exifID < 0 {
		return
	}
	iloc := find(mb, "iloc")
	if iloc == nil {
		return
	}
	off, ln, ok := ilocExtent(d, iloc, exifID)
	if !ok || off+ln > len(d) || ln < 10 {
		return
	}
	data := d[off : off+ln]
	skip := int(binary.BigEndian.Uint32(data)) + 4 // offset to the TIFF header
	if skip < 4 || skip >= len(data) {
		return
	}
	w, h := info.Width, info.Height
	parseTIFF(data[skip:]).apply(info)
	if w > 0 {
		info.Width, info.Height = w, h
	}
}

// heifOrientation turns HEIF's irot (quarter turns anticlockwise) and
// imir (0: top to bottom, 1: left to right) into an EXIF orientation; 0
// when neither is there.
func heifOrientation(rot, mir int) int {
	if rot < 0 && mir < 0 {
		return 0
	}
	if rot < 0 {
		rot = 0
	}
	// HEIF applies the turn, then the mirror.
	plain := [4]int{1, 8, 3, 6}
	switch mir {
	case 1: // left to right
		return [4]int{2, 5, 4, 7}[rot]
	case 0: // top to bottom
		return [4]int{4, 7, 2, 5}[rot]
	}
	return plain[rot]
}

// ilocExtent finds the first extent of an item in an iloc box.
func ilocExtent(d []byte, b *box, item int) (int, int, bool) {
	p := b.start
	if p+8 > b.end {
		return 0, 0, false
	}
	ver := d[p]
	p += 4
	offSize, lenSize := int(d[p]>>4), int(d[p]&15)
	baseSize, idxSize := int(d[p+1]>>4), 0
	if ver == 1 || ver == 2 {
		idxSize = int(d[p+1] & 15)
	}
	p += 2
	read := func(size int) (int, bool) {
		if size == 0 {
			return 0, true
		}
		if p+size > b.end || (size != 4 && size != 8) {
			return 0, false
		}
		var v uint64
		if size == 4 {
			v = uint64(binary.BigEndian.Uint32(d[p:]))
		} else {
			v = binary.BigEndian.Uint64(d[p:])
		}
		p += size
		if v > math.MaxInt32 {
			return 0, false
		}
		return int(v), true
	}
	var count int
	if ver < 2 {
		if p+2 > b.end {
			return 0, 0, false
		}
		count = int(binary.BigEndian.Uint16(d[p:]))
		p += 2
	} else {
		c, ok := read(4)
		if !ok {
			return 0, 0, false
		}
		count = c
	}
	for i := 0; i < count && i < 10000; i++ {
		var id int
		if ver < 2 {
			if p+2 > b.end {
				return 0, 0, false
			}
			id = int(binary.BigEndian.Uint16(d[p:]))
			p += 2
		} else {
			v, ok := read(4)
			if !ok {
				return 0, 0, false
			}
			id = v
		}
		if ver == 1 || ver == 2 {
			p += 2 // construction method
		}
		p += 2 // data reference index
		base, ok := read(baseSize)
		if !ok || p+2 > b.end {
			return 0, 0, false
		}
		extents := int(binary.BigEndian.Uint16(d[p:]))
		p += 2
		var first, firstLen int
		for e := 0; e < extents; e++ {
			if idxSize > 0 {
				if _, ok := read(idxSize); !ok {
					return 0, 0, false
				}
			}
			o, ok1 := read(offSize)
			l, ok2 := read(lenSize)
			if !ok1 || !ok2 {
				return 0, 0, false
			}
			if e == 0 {
				first, firstLen = base+o, l
			}
		}
		if id == item {
			return first, firstLen, extents > 0
		}
	}
	return 0, 0, false
}

// readCR3 reads the TIFF structures Canon keeps in CMT1 (the main IFD),
// CMT2 (EXIF) and CMT4 (GPS) inside moov/uuid.
func readCR3(d []byte, moov *box, info *Info) {
	for _, u := range boxes(d, moov.start, moov.end) {
		if u.typ != "uuid" || u.start+16 > u.end {
			continue
		}
		var main, ex, gps *tiff
		for _, c := range boxes(d, u.start+16, u.end) {
			switch c.typ {
			case "CMT1":
				main = parseTIFF(d[c.start:c.end])
			case "CMT2":
				ex = parseTIFF(d[c.start:c.end])
			case "CMT4":
				gps = parseTIFF(d[c.start:c.end])
			}
		}
		if main == nil || !main.valid {
			continue
		}
		if ex != nil && ex.valid {
			main.exif = ex.ifd0
		}
		if gps != nil && gps.valid {
			main.gps = gps.ifd0
		}
		main.apply(info)
		return
	}
}

// ── previews inside RAW files ────────────────────────────────────────────

// ErrNoPreview means a RAW file holds no picture Muncher can show.
var ErrNoPreview = errors.New("no preview inside the file")

// Preview returns the largest JPEG picture a camera stored in a RAW file.
func Preview(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d, err := io.ReadAll(io.LimitReader(f, 256<<20))
	if err != nil {
		return nil, err
	}
	var best []byte
	consider := func(off, ln uint64) {
		if ln < 256 || off+ln > uint64(len(d)) || int(ln) <= len(best) {
			return
		}
		c := d[off : off+ln]
		if bytes.HasPrefix(c, []byte{0xFF, 0xD8}) {
			best = c
		}
	}
	if off, ln := rafJPEG(d); ln > 0 {
		consider(uint64(off), uint64(ln))
	}
	if isTIFF(d) {
		t := parseTIFF(d)
		for _, m := range append([]map[uint16]tag{t.ifd0}, t.subs...) {
			if m == nil {
				continue
			}
			if o, ok := t.u32(m, 0x201); ok {
				if l, ok := t.u32(m, 0x202); ok {
					consider(uint64(o), uint64(l))
				}
			}
			// A JPEG-compressed strip (compression 6 or 7) in one piece.
			if c, ok := t.u32(m, 0x103); ok && (c == 6 || c == 7) {
				so, ok1 := t.u32(m, 0x111)
				sl, ok2 := t.u32(m, 0x117)
				if ok1 && ok2 && m[0x111].count == 1 {
					consider(uint64(so), uint64(sl))
				}
			}
		}
	}
	if best == nil {
		best = scanJPEG(d)
	}
	if best == nil {
		return nil, ErrNoPreview
	}
	return best, nil
}

// scanJPEG finds the largest whole JPEG in a file (for formats such as CR3
// whose previews are not in a TIFF directory). The work is bounded: all
// walks together look at no more than a few times the file's bytes, so a
// file full of false starts cannot make it quadratic.
func scanJPEG(d []byte) []byte {
	var best []byte
	budget := 4*len(d) + 1<<20
	for i := 0; i+4 < len(d) && budget > 0; {
		j := bytes.Index(d[i:], []byte{0xFF, 0xD8, 0xFF})
		if j < 0 {
			break
		}
		s := i + j
		end := jpegEnd(d, s, &budget)
		if end > s && end-s > len(best) && end-s > 1<<10 {
			best = d[s:end]
		}
		if end > s {
			i = end
		} else {
			i = s + 3
		}
	}
	return best
}

// jpegEnd walks a JPEG's segments to the end of its image data.
// budget is how many more bytes it may look at; it gives up at zero.
func jpegEnd(d []byte, s int, budget *int) int {
	i := s + 2
	for i+4 <= len(d) {
		if *budget--; *budget <= 0 {
			return -1
		}
		if d[i] != 0xFF {
			return -1
		}
		m := d[i+1]
		if m == 0xDA {
			// Entropy-coded data: until a marker other than RSTn or a stuffed 0.
			ln := int(binary.BigEndian.Uint16(d[i+2:]))
			i += 2 + ln
			for i+1 < len(d) {
				if *budget--; *budget <= 0 {
					return -1
				}
				if d[i] == 0xFF && d[i+1] != 0 && (d[i+1] < 0xD0 || d[i+1] > 0xD7) {
					if d[i+1] == 0xD9 {
						return i + 2
					}
					break
				}
				i++
			}
			continue
		}
		if m == 0xD9 {
			return i + 2
		}
		ln := int(binary.BigEndian.Uint16(d[i+2:]))
		if ln < 2 {
			return -1
		}
		i += 2 + ln
	}
	return -1
}

// describe is for logs and errors.
func (i Info) String() string {
	return fmt.Sprintf("%s %dx%d %s %s %s", i.Format, i.Width, i.Height, i.TakenAt, i.Make, i.Model)
}

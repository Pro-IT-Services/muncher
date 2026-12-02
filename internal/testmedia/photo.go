package testmedia

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// PhotoOptions describe a test photo.
type PhotoOptions struct {
	Width, Height int    // default 64x48
	Make, Model   string // camera
	Lens          string
	TakenAt       string // "2023:07:14 18:22:05"
	Orientation   int
	Lat, Lon      float64 // 0, 0: no GPS
	Color         color.RGBA
	// Tiles makes a HEIC a grid of square tiles this wide, as iPhones store them.
	Tiles int
}

// ifdEntry is one TIFF tag being written.
type ifdEntry struct {
	id, typ uint16
	count   uint32
	data    []byte
}

func asciiTag(id uint16, s string) ifdEntry {
	b := append([]byte(s), 0)
	return ifdEntry{id, 2, uint32(len(b)), b}
}

func shortTag(id uint16, v uint16) ifdEntry {
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, v)
	return ifdEntry{id, 3, 1, b}
}

func longTag(id uint16, v uint32) ifdEntry {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return ifdEntry{id, 4, 1, b}
}

func ratTag(id uint16, vals ...[2]uint32) ifdEntry {
	b := make([]byte, 8*len(vals))
	for i, v := range vals {
		binary.LittleEndian.PutUint32(b[i*8:], v[0])
		binary.LittleEndian.PutUint32(b[i*8+4:], v[1])
	}
	return ifdEntry{id, 5, uint32(len(vals)), b}
}

// tiffWriter lays out little-endian IFDs and their values.
type tiffWriter struct{ buf []byte }

// writeIFD appends an IFD and returns its offset; pointer tags can be
// patched later through the returned slots.
func (w *tiffWriter) writeIFD(entries []ifdEntry) (int, map[uint16]int) {
	off := len(w.buf)
	n := len(entries)
	w.buf = append(w.buf, make([]byte, 2+n*12+4)...)
	binary.LittleEndian.PutUint16(w.buf[off:], uint16(n))
	slots := map[uint16]int{}
	for i, e := range entries {
		p := off + 2 + i*12
		binary.LittleEndian.PutUint16(w.buf[p:], e.id)
		binary.LittleEndian.PutUint16(w.buf[p+2:], e.typ)
		binary.LittleEndian.PutUint32(w.buf[p+4:], e.count)
		slots[e.id] = p + 8
		if len(e.data) <= 4 {
			copy(w.buf[p+8:], e.data)
		} else {
			vo := len(w.buf)
			w.buf = append(w.buf, e.data...)
			if len(w.buf)%2 == 1 {
				w.buf = append(w.buf, 0)
			}
			binary.LittleEndian.PutUint32(w.buf[p+8:], uint32(vo))
		}
	}
	return off, slots
}

func degrees(v float64) [][2]uint32 {
	v = math.Abs(v)
	d := math.Floor(v)
	m := math.Floor((v - d) * 60)
	s := (v - d - m/60) * 3600
	return [][2]uint32{{uint32(d), 1}, {uint32(m), 1}, {uint32(math.Round(s * 1000)), 1000}}
}

// EXIF builds a TIFF EXIF block (as inside a JPEG's APP1 after "Exif\0\0").
// extra tags go into IFD0 (a RAW file's preview pointers, for example).
func EXIF(o PhotoOptions, extra ...ifdEntry) []byte {
	w := &tiffWriter{buf: []byte{'I', 'I', 42, 0, 8, 0, 0, 0}}
	ifd0 := []ifdEntry{}
	if o.Make != "" {
		ifd0 = append(ifd0, asciiTag(0x10f, o.Make))
	}
	if o.Model != "" {
		ifd0 = append(ifd0, asciiTag(0x110, o.Model))
	}
	if o.Orientation > 0 {
		ifd0 = append(ifd0, shortTag(0x112, uint16(o.Orientation)))
	}
	ifd0 = append(ifd0, extra...)
	ifd0 = append(ifd0, longTag(0x8769, 0))
	gps := o.Lat != 0 || o.Lon != 0
	if gps {
		ifd0 = append(ifd0, longTag(0x8825, 0))
	}
	_, slots := w.writeIFD(ifd0)
	exif := []ifdEntry{ratTag(0x829a, [2]uint32{1, 250}), ratTag(0x829d, [2]uint32{28, 10}), shortTag(0x8827, 400),
		ratTag(0x920a, [2]uint32{50, 1})}
	if o.TakenAt != "" {
		exif = append(exif, asciiTag(0x9003, o.TakenAt))
	}
	if o.Lens != "" {
		exif = append(exif, asciiTag(0xa434, o.Lens))
	}
	eo, _ := w.writeIFD(exif)
	binary.LittleEndian.PutUint32(w.buf[slots[0x8769]:], uint32(eo))
	if gps {
		ns, ew := "N", "E"
		if o.Lat < 0 {
			ns = "S"
		}
		if o.Lon < 0 {
			ew = "W"
		}
		g := []ifdEntry{asciiTag(1, ns), ratTag(2, degrees(o.Lat)...), asciiTag(3, ew), ratTag(4, degrees(o.Lon)...),
			{5, 1, 1, []byte{0}}, ratTag(6, [2]uint32{1340, 10})}
		gpsOff, _ := w.writeIFD(g)
		binary.LittleEndian.PutUint32(w.buf[slots[0x8825]:], uint32(gpsOff))
	}
	return w.buf
}

// photoJPEG encodes a plain picture.
func photoJPEG(t testing.TB, o PhotoOptions) []byte {
	t.Helper()
	if o.Width == 0 {
		o.Width, o.Height = 64, 48
	}
	img := image.NewRGBA(image.Rect(0, 0, o.Width, o.Height))
	c := o.Color
	if c.A == 0 {
		c = color.RGBA{200, 80, 40, 255}
	}
	for y := 0; y < o.Height; y++ {
		for x := 0; x < o.Width; x++ {
			if x < o.Width/4 && y < o.Height/4 {
				img.Set(x, y, color.RGBA{255, 255, 255, 255}) // a corner marks which way is up
			} else {
				img.Set(x, y, c)
			}
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// withEXIF puts an APP1 EXIF segment right after a JPEG's start marker.
func withEXIF(jpg, exif []byte) []byte {
	seg := append([]byte("Exif\x00\x00"), exif...)
	app1 := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:], uint16(len(seg)+2))
	out := append([]byte{}, jpg[:2]...)
	out = append(out, app1...)
	out = append(out, seg...)
	return append(out, jpg[2:]...)
}

func writeFile(t testing.TB, p string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// MakePhoto writes a JPEG with EXIF data.
func MakePhoto(t testing.TB, p string, o PhotoOptions) {
	t.Helper()
	writeFile(t, p, withEXIF(photoJPEG(t, o), EXIF(o)))
}

// MakeRAW writes a TIFF-based "RAW" file as cameras do: EXIF in its first
// directory and a JPEG preview the directory points at, with no real
// sensor data (so a RAW decoder falls back to the preview).
func MakeRAW(t testing.TB, p string, o PhotoOptions) {
	t.Helper()
	preview := photoJPEG(t, o)
	// The preview goes at the end; its offset is known once the EXIF is laid out.
	tmp := EXIF(o, longTag(0x201, 0), longTag(0x202, uint32(len(preview))))
	off := uint32(len(tmp))
	data := EXIF(o, longTag(0x201, off), longTag(0x202, uint32(len(preview))))
	writeFile(t, p, append(data, preview...))
}

// MakeHEIC writes a HEIC photo with heif-enc (from libheif); the test is
// skipped where heif-enc is not installed.
func MakeHEIC(t testing.TB, p string, o PhotoOptions) {
	t.Helper()
	enc, err := exec.LookPath("heif-enc")
	if err != nil {
		t.Skip("heif-enc not installed (apt install libheif-examples)")
	}
	src := filepath.Join(t.TempDir(), "src.jpg")
	MakePhoto(t, src, o)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	args := []string{"-q", "60", "-o", p}
	if o.Tiles > 0 {
		args = append(args, "--cut-tiles", itoa(o.Tiles))
	}
	if out, err := exec.Command(enc, append(args, src)...).CombinedOutput(); err != nil {
		t.Fatalf("heif-enc: %v %s", err, out)
	}
}

// MakeDNG writes a real, if tiny, camera RAW file: an uncompressed DNG
// with 16-bit Bayer (RGGB) sensor data and no preview, so only a RAW
// decoder such as LibRaw can show it.
func MakeDNG(t testing.TB, p string, width, height int) {
	t.Helper()
	pixels := make([]byte, width*height*2)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			// A left-to-right ramp, brighter green.
			v := uint16(4000 + 50000*x/width)
			if (x+y)%2 == 1 {
				v = uint16(min(65535, int(v)+8000))
			}
			binary.LittleEndian.PutUint16(pixels[(y*width+x)*2:], v)
		}
	}
	short := func(id uint16, vals ...uint16) ifdEntry {
		b := make([]byte, 2*len(vals))
		for i, v := range vals {
			binary.LittleEndian.PutUint16(b[i*2:], v)
		}
		return ifdEntry{id, 3, uint32(len(vals)), b}
	}
	srat := func(id uint16, vals ...[2]int32) ifdEntry {
		b := make([]byte, 8*len(vals))
		for i, v := range vals {
			binary.LittleEndian.PutUint32(b[i*8:], uint32(v[0]))
			binary.LittleEndian.PutUint32(b[i*8+4:], uint32(v[1]))
		}
		return ifdEntry{id, 10, uint32(len(vals)), b}
	}
	entries := func(off uint32) []ifdEntry {
		return []ifdEntry{ // in tag order, as TIFF wants
			longTag(0xfe, 0), longTag(0x100, uint32(width)), longTag(0x101, uint32(height)), short(0x102, 16),
			short(0x103, 1), short(0x106, 32803), asciiTag(0x10f, "Muncher"), asciiTag(0x110, "Test Sensor"),
			longTag(0x111, off), short(0x112, 1), short(0x115, 1), longTag(0x116, uint32(height)),
			longTag(0x117, uint32(len(pixels))), short(0x11c, 1), short(0x828d, 2, 2), {0x828e, 1, 4, []byte{0, 1, 1, 2}},
			{0xc612, 1, 4, []byte{1, 4, 0, 0}}, asciiTag(0xc614, "Muncher Test Sensor"),
			srat(0xc621, [2]int32{10000, 10000}, [2]int32{0, 1}, [2]int32{0, 1}, [2]int32{0, 1}, [2]int32{10000, 10000},
				[2]int32{0, 1}, [2]int32{0, 1}, [2]int32{0, 1}, [2]int32{10000, 10000}),
			ratTag(0xc628, [2]uint32{1, 1}, [2]uint32{1, 1}, [2]uint32{1, 1}), short(0xc65a, 21),
		}
	}
	w := &tiffWriter{buf: []byte{'I', 'I', 42, 0, 8, 0, 0, 0}}
	w.writeIFD(entries(0))
	off := uint32(len(w.buf))
	w = &tiffWriter{buf: []byte{'I', 'I', 42, 0, 8, 0, 0, 0}}
	w.writeIFD(entries(off))
	writeFile(t, p, append(w.buf, pixels...))
}

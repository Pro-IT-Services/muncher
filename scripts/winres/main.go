// Command winres turns an .ico file into a Windows resource object (.syso)
// that gives muncher.exe its icon. The Go linker picks up a .syso file in the
// package directory by itself, for the GOOS and GOARCH in its name:
//
//	go run ./scripts/winres -ico packaging/windows/muncher.ico -arch amd64 -o cmd/muncher/rsrc_windows_amd64.syso
//
// (cmd/muncher has this as a go:generate line.) The object is a COFF file with
// one .rsrc section: every image of the .ico as an RT_ICON resource, and an
// RT_GROUP_ICON that lists them, which Windows shows as the program's icon.
package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
)

const (
	rtIcon      = 3
	rtGroupIcon = 14
	langEnUS    = 0x0409
)

// Per architecture: the COFF machine and the relocation type that adds the
// section's address (relative to the image base) to a 32-bit value.
var machines = map[string]struct{ machine, reloc uint16 }{
	"amd64": {0x8664, 0x0003}, // IMAGE_REL_AMD64_ADDR32NB
	"arm64": {0xAA64, 0x0002}, // IMAGE_REL_ARM64_ADDR32NB
	"386":   {0x014C, 0x0007}, // IMAGE_REL_I386_DIR32NB
}

type iconImage struct {
	width, height, colors uint8
	planes, bitCount      uint16
	data                  []byte
}

func main() {
	ico := flag.String("ico", "", "the .ico file")
	arch := flag.String("arch", "amd64", "amd64, arm64 or 386")
	out := flag.String("o", "", "the .syso file to write")
	flag.Parse()
	if *ico == "" || *out == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*ico, *arch, *out); err != nil {
		fmt.Fprintln(os.Stderr, "winres:", err)
		os.Exit(1)
	}
}

func run(icoPath, arch, out string) error {
	m, ok := machines[arch]
	if !ok {
		return fmt.Errorf("unknown architecture %q", arch)
	}
	raw, err := os.ReadFile(icoPath)
	if err != nil {
		return err
	}
	images, err := readICO(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", icoPath, err)
	}
	obj := buildObject(images, m.machine, m.reloc)
	return os.WriteFile(out, obj, 0o644)
}

func readICO(b []byte) ([]iconImage, error) {
	if len(b) < 6 || binary.LittleEndian.Uint16(b[0:]) != 0 || binary.LittleEndian.Uint16(b[2:]) != 1 {
		return nil, errors.New("not an icon file")
	}
	n := int(binary.LittleEndian.Uint16(b[4:]))
	if n == 0 || len(b) < 6+16*n {
		return nil, errors.New("no images")
	}
	images := make([]iconImage, n)
	for i := range images {
		e := b[6+16*i:]
		size := binary.LittleEndian.Uint32(e[8:])
		off := binary.LittleEndian.Uint32(e[12:])
		if uint64(off)+uint64(size) > uint64(len(b)) {
			return nil, fmt.Errorf("image %d runs past the end of the file", i+1)
		}
		images[i] = iconImage{
			width: e[0], height: e[1], colors: e[2],
			planes:   binary.LittleEndian.Uint16(e[4:]),
			bitCount: binary.LittleEndian.Uint16(e[6:]),
			data:     b[off : off+size],
		}
	}
	return images, nil
}

// buildObject lays out the resource tree (type, then name, then language,
// then a data entry), followed by the data, and wraps it in a COFF object.
// Each data entry holds its data's offset in the section; a relocation turns
// that into an address once the linker has placed the section.
func buildObject(images []iconImage, machine, relocType uint16) []byte {
	type leaf struct {
		typ, id uint32
		data    []byte
	}
	var leaves []leaf
	for i, im := range images {
		leaves = append(leaves, leaf{rtIcon, uint32(i + 1), im.data})
	}
	group := new(bytes.Buffer)
	le := binary.LittleEndian
	_ = binary.Write(group, le, [3]uint16{0, 1, uint16(len(images))})
	for i, im := range images {
		_ = binary.Write(group, le, struct {
			W, H, Colors, Reserved uint8
			Planes, BitCount       uint16
			Size                   uint32
			ID                     uint16
		}{im.width, im.height, im.colors, 0, im.planes, im.bitCount, uint32(len(im.data)), uint16(i + 1)})
	}
	leaves = append(leaves, leaf{rtGroupIcon, 1, group.Bytes()})

	types := []uint32{rtIcon, rtGroupIcon} // ascending, as Windows requires
	byType := map[uint32][]int{}
	for i, l := range leaves {
		byType[l.typ] = append(byType[l.typ], i)
	}

	// Sizes of the tree's parts, to know every offset up front.
	const dirHeader, dirEntry, dataEntry = 16, 8, 16
	rootSize := dirHeader + dirEntry*len(types)
	nameDirs := 0
	for _, t := range types {
		nameDirs += dirHeader + dirEntry*len(byType[t])
	}
	langDirs := len(leaves) * (dirHeader + dirEntry)
	dataEntries := len(leaves) * dataEntry
	dataStart := align(rootSize+nameDirs+langDirs+dataEntries, 8)

	sec := new(bytes.Buffer)
	dir := func(entries [][2]uint32) {
		// Flags, time stamp, version, then two 16-bit counts: no named entries, n ID entries.
		_ = binary.Write(sec, le, [4]uint32{0, 0, 0, uint32(len(entries)) << 16})
		for _, e := range entries {
			_ = binary.Write(sec, le, e)
		}
	}
	const subdir = 0x80000000

	// Root: one entry per type, pointing at that type's name directory.
	off := rootSize
	var root [][2]uint32
	for _, t := range types {
		root = append(root, [2]uint32{t, subdir | uint32(off)})
		off += dirHeader + dirEntry*len(byType[t])
	}
	dir(root)
	// Name directories: one entry per resource, pointing at its language directory.
	langOff := rootSize + nameDirs
	langIndex := map[int]int{} // leaf -> position of its language directory
	pos := 0
	for _, t := range types {
		var names [][2]uint32
		for _, i := range byType[t] {
			names = append(names, [2]uint32{leaves[i].id, subdir | uint32(langOff+pos*(dirHeader+dirEntry))})
			langIndex[i] = pos
			pos++
		}
		dir(names)
	}
	// Language directories, in the same order, each pointing at a data entry.
	order := make([]int, len(leaves))
	for i, p := range langIndex {
		order[p] = i
	}
	entryOff := rootSize + nameDirs + langDirs
	for p := range order {
		dir([][2]uint32{{langEnUS, uint32(entryOff + p*dataEntry)}})
	}
	// Data entries, then the data.
	var relocs []uint32
	dataOff := dataStart
	var blobs [][]byte
	for _, i := range order {
		relocs = append(relocs, uint32(sec.Len()))
		_ = binary.Write(sec, le, [4]uint32{uint32(dataOff), uint32(len(leaves[i].data)), 0, 0})
		blobs = append(blobs, leaves[i].data)
		dataOff = align(dataOff+len(leaves[i].data), 8)
	}
	for _, b := range blobs {
		sec.Write(make([]byte, align(sec.Len(), 8)-sec.Len()))
		sec.Write(b)
	}
	sec.Write(make([]byte, align(sec.Len(), 4)-sec.Len()))

	// The COFF object: header, one section header, the section, its
	// relocations, a symbol for the section, and an empty string table.
	const fileHeader, sectionHeader, relocSize = 20, 40, 10
	rawOff := fileHeader + sectionHeader
	relocOff := rawOff + sec.Len()
	symOff := relocOff + relocSize*len(relocs)
	obj := new(bytes.Buffer)
	_ = binary.Write(obj, le, struct {
		Machine              uint16
		NumberOfSections     uint16
		TimeDateStamp        uint32
		PointerToSymbolTable uint32
		NumberOfSymbols      uint32
		SizeOfOptionalHeader uint16
		Characteristics      uint16
	}{machine, 1, 0, uint32(symOff), 1, 0, 0})
	_ = binary.Write(obj, le, struct {
		Name                                   [8]byte
		VirtualSize, VirtualAddress            uint32
		SizeOfRawData, PointerToRawData        uint32
		PointerToRelocations, PointerToLineNos uint32
		NumberOfRelocations, NumberOfLineNos   uint16
		Characteristics                        uint32
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 0, uint32(sec.Len()), uint32(rawOff), uint32(relocOff), 0, uint16(len(relocs)), 0,
		0x40000040}) // initialised data, readable
	obj.Write(sec.Bytes())
	for _, r := range relocs {
		_ = binary.Write(obj, le, struct {
			VirtualAddress, SymbolTableIndex uint32
			Type                             uint16
		}{r, 0, relocType})
	}
	_ = binary.Write(obj, le, struct {
		Name          [8]byte
		Value         uint32
		SectionNumber int16
		Type          uint16
		StorageClass  uint8
		NumberOfAux   uint8
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 1, 0, 3, 0}) // IMAGE_SYM_CLASS_STATIC
	_ = binary.Write(obj, le, uint32(4)) // the string table: just its own size
	return obj.Bytes()
}

func align(n, a int) int { return (n + a - 1) / a * a }

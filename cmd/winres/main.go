// winres writes a Windows resource file (.syso) for Go programs: the program icon, a manifest
// (normal user rights, sharp on high-DPI screens) and version details (name, version, publisher).
// Go adds any rsrc_windows_amd64.syso in the package folder to the .exe automatically.
//
//	go run ./cmd/winres -icon icon.png -name "Recall Setup" -version 1.0.2 -out cmd/setup/rsrc_windows_amd64.syso
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

const manifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0" xmlns:asmv3="urn:schemas-microsoft-com:asm.v3">
  <assemblyIdentity type="win32" name="NovaSetup.App" version="1.0.0.0" processorArchitecture="amd64"/>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security><requestedPrivileges><requestedExecutionLevel level="asInvoker" uiAccess="false"/></requestedPrivileges></security>
  </trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application><supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/></application>
  </compatibility>
  <asmv3:application>
    <asmv3:windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
    </asmv3:windowsSettings>
  </asmv3:application>
  <dependency><dependentAssembly>
    <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
  </dependentAssembly></dependency>
</assembly>`

func main() {
	icon := flag.String("icon", "", "PNG icon (square, 256 px or bigger is best)")
	out := flag.String("out", "rsrc_windows_amd64.syso", "file to write")
	name := flag.String("name", "", "product name")
	desc := flag.String("desc", "", "file description")
	ver := flag.String("version", "1.0.0", "version")
	pub := flag.String("publisher", "", "company / publisher")
	file := flag.String("file", "", "original file name")
	flag.Parse()

	res := map[uint32]map[uint32][]byte{} // type -> id -> data
	add := func(typ, id uint32, b []byte) {
		if res[typ] == nil {
			res[typ] = map[uint32][]byte{}
		}
		res[typ][id] = b
	}
	if *icon != "" {
		f, err := os.Open(*icon)
		check(err)
		img, _, err := image.Decode(f)
		f.Close()
		check(err)
		var grp bytes.Buffer
		sizes := []int{256, 128, 64, 48, 32, 24, 16}
		binary.Write(&grp, binary.LittleEndian, []uint16{0, 1, uint16(len(sizes))})
		for i, s := range sizes {
			var pb bytes.Buffer
			check(png.Encode(&pb, scale(img, s)))
			id := uint32(i + 1)
			add(3, id, pb.Bytes()) // RT_ICON
			w := byte(s)
			if s >= 256 {
				w = 0
			}
			grp.Write([]byte{w, w, 0, 0})
			binary.Write(&grp, binary.LittleEndian, uint16(1))
			binary.Write(&grp, binary.LittleEndian, uint16(32))
			binary.Write(&grp, binary.LittleEndian, uint32(pb.Len()))
			binary.Write(&grp, binary.LittleEndian, uint16(id))
		}
		add(14, 1, grp.Bytes()) // RT_GROUP_ICON
	}
	add(24, 1, []byte(manifest)) // RT_MANIFEST
	add(16, 1, versionInfo(*ver, map[string]string{
		"CompanyName": *pub, "FileDescription": firstNonEmpty(*desc, *name), "FileVersion": *ver,
		"ProductName": *name, "ProductVersion": *ver, "OriginalFilename": *file,
		"LegalCopyright": "© " + *pub,
	})) // RT_VERSION
	check(os.WriteFile(*out, coff(res), 0o644))
	fmt.Println("wrote", *out)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "winres:", err)
		os.Exit(1)
	}
}

// scale makes a smooth square copy of the image (area average when shrinking)
func scale(src image.Image, size int) image.Image {
	b := src.Bounds()
	rgba := image.NewNRGBA(b)
	draw.Draw(rgba, b, src, b.Min, draw.Src)
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	sw, sh := float64(b.Dx()), float64(b.Dy())
	for y := 0; y < size; y++ {
		y0, y1 := float64(y)*sh/float64(size), float64(y+1)*sh/float64(size)
		for x := 0; x < size; x++ {
			x0, x1 := float64(x)*sw/float64(size), float64(x+1)*sw/float64(size)
			var r, g, bl, a, n float64
			for yy := int(y0); yy < int(y1+0.999) && yy < b.Dy(); yy++ {
				for xx := int(x0); xx < int(x1+0.999) && xx < b.Dx(); xx++ {
					c := rgba.NRGBAAt(b.Min.X+xx, b.Min.Y+yy)
					al := float64(c.A)
					r += float64(c.R) * al
					g += float64(c.G) * al
					bl += float64(c.B) * al
					a += al
					n++
				}
			}
			if n == 0 || a == 0 {
				continue
			}
			dst.SetNRGBA(x, y, color.NRGBA{uint8(r / a), uint8(g / a), uint8(bl / a), uint8(a / n)})
		}
	}
	return dst
}

// ---- VS_VERSIONINFO

func u16z(s string) []byte {
	var b bytes.Buffer
	for _, c := range utf16.Encode([]rune(s)) {
		binary.Write(&b, binary.LittleEndian, c)
	}
	b.Write([]byte{0, 0})
	return b.Bytes()
}

func pad4(b *bytes.Buffer) {
	for b.Len()%4 != 0 {
		b.WriteByte(0)
	}
}

// block writes one version-info node: length, value length, type, key, value, children
func block(key string, value []byte, valueLen uint16, typ uint16, children ...[]byte) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, []uint16{0, valueLen, typ})
	b.Write(u16z(key))
	pad4(&b)
	b.Write(value)
	for _, c := range children {
		pad4(&b)
		b.Write(c)
	}
	out := b.Bytes()
	binary.LittleEndian.PutUint16(out, uint16(len(out)))
	return out
}

func parseVer(v string) [4]uint16 {
	var r [4]uint16
	for i, p := range strings.SplitN(strings.TrimPrefix(v, "v"), ".", 4) {
		n, _ := strconv.Atoi(strings.TrimFunc(p, func(c rune) bool { return c < '0' || c > '9' }))
		r[i] = uint16(n)
	}
	return r
}

func versionInfo(ver string, strs map[string]string) []byte {
	v := parseVer(ver)
	var fixed bytes.Buffer
	ms := uint32(v[0])<<16 | uint32(v[1])
	ls := uint32(v[2])<<16 | uint32(v[3])
	binary.Write(&fixed, binary.LittleEndian, []uint32{0xFEEF04BD, 0x00010000, ms, ls, ms, ls, 0x3F, 0, 0x00040004, 1, 0, 0, 0})
	keys := make([]string, 0, len(strs))
	for k, s := range strs {
		if s != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var kids [][]byte
	for _, k := range keys {
		val := u16z(strs[k])
		kids = append(kids, block(k, val, uint16(len(val)/2), 1))
	}
	table := block("040904b0", nil, 0, 1, kids...)
	sfi := block("StringFileInfo", nil, 0, 1, table)
	var tr bytes.Buffer
	binary.Write(&tr, binary.LittleEndian, []uint16{0x0409, 0x04b0})
	vfi := block("VarFileInfo", nil, 0, 1, block("Translation", tr.Bytes(), 4, 0))
	return block("VS_VERSION_INFO", fixed.Bytes(), 52, 0, sfi, vfi)
}

// ---- COFF object with a .rsrc section (what the Go linker expects in a .syso)

func coff(res map[uint32]map[uint32][]byte) []byte {
	types := sortedKeys(res)
	// layout: directories first, then data entries, then the data
	var dirs bytes.Buffer
	type pending struct {
		at  int // position of OffsetToData field to patch (relative to section)
		typ uint32
		id  uint32
	}
	dirSize := func(n int) int { return 16 + 8*n }
	// sizes
	total := dirSize(len(types))
	for _, t := range types {
		ids := sortedKeys(res[t])
		total += dirSize(len(ids)) + len(ids)*dirSize(1)
	}
	dataEntriesAt := total
	nData := 0
	for _, t := range types {
		nData += len(res[t])
	}
	dataAt := dataEntriesAt + nData*16

	sec := make([]byte, dataAt)
	put32 := func(at int, v uint32) { binary.LittleEndian.PutUint32(sec[at:], v) }
	putDir := func(at, n int) { binary.LittleEndian.PutUint16(sec[at+14:], uint16(n)) }

	var relocs []uint32
	var blobs bytes.Buffer
	pos := dirSize(len(types))
	putDir(0, len(types))
	entry := dataEntriesAt
	for ti, t := range types {
		ids := sortedKeys(res[t])
		put32(16+8*ti, t)
		put32(16+8*ti+4, 0x80000000|uint32(pos))
		idDir := pos
		putDir(idDir, len(ids))
		pos += dirSize(len(ids))
		for ii, id := range ids {
			put32(idDir+16+8*ii, id)
			put32(idDir+16+8*ii+4, 0x80000000|uint32(pos))
			langDir := pos
			putDir(langDir, 1)
			put32(langDir+16, 0x0409)
			put32(langDir+20, uint32(entry))
			pos += dirSize(1)
			// data entry: address of the data (patched by the linker), size
			b := res[t][id]
			for (dataAt+blobs.Len())%8 != 0 {
				blobs.WriteByte(0)
			}
			off := dataAt + blobs.Len()
			put32(entry, uint32(off))
			put32(entry+4, uint32(len(b)))
			relocs = append(relocs, uint32(entry))
			entry += 16
			blobs.Write(b)
		}
	}
	_ = dirs
	sec = append(sec, blobs.Bytes()...)
	for len(sec)%4 != 0 {
		sec = append(sec, 0)
	}

	var f bytes.Buffer
	const hdr, shdr = 20, 40
	relAt := hdr + shdr + len(sec)
	symAt := relAt + 10*len(relocs)
	binary.Write(&f, binary.LittleEndian, uint16(0x8664)) // AMD64
	binary.Write(&f, binary.LittleEndian, uint16(1))      // sections
	binary.Write(&f, binary.LittleEndian, uint32(0))      // time
	binary.Write(&f, binary.LittleEndian, uint32(symAt))  // symbol table
	binary.Write(&f, binary.LittleEndian, uint32(1))      // symbols
	binary.Write(&f, binary.LittleEndian, uint16(0))      // optional header
	binary.Write(&f, binary.LittleEndian, uint16(0))      // characteristics
	f.WriteString(".rsrc\x00\x00\x00")
	binary.Write(&f, binary.LittleEndian, []uint32{0, 0, uint32(len(sec)), hdr + shdr, uint32(relAt), 0})
	binary.Write(&f, binary.LittleEndian, uint16(len(relocs)))
	binary.Write(&f, binary.LittleEndian, uint16(0))
	binary.Write(&f, binary.LittleEndian, uint32(0x40000040)) // initialized data, readable
	f.Write(sec)
	for _, r := range relocs {
		binary.Write(&f, binary.LittleEndian, r)
		binary.Write(&f, binary.LittleEndian, uint32(0)) // symbol 0 (.rsrc)
		binary.Write(&f, binary.LittleEndian, uint16(3)) // IMAGE_REL_AMD64_ADDR32NB
	}
	f.WriteString(".rsrc\x00\x00\x00")
	binary.Write(&f, binary.LittleEndian, uint32(0)) // value
	binary.Write(&f, binary.LittleEndian, uint16(1)) // section 1
	binary.Write(&f, binary.LittleEndian, uint16(0)) // type
	f.WriteByte(3)                                   // static
	f.WriteByte(0)                                   // aux
	binary.Write(&f, binary.LittleEndian, uint32(4)) // string table size
	return f.Bytes()
}

func sortedKeys[T any](m map[uint32]T) []uint32 {
	k := make([]uint32, 0, len(m))
	for x := range m {
		k = append(k, x)
	}
	sort.Slice(k, func(i, j int) bool { return k[i] < k[j] })
	return k
}

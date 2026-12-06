package render

// A deliberately small TrueType reader. It only decodes what is needed to
// place and rasterize glyph outlines: the table directory, head/hhea/maxp,
// cmap (format 4, with format 12 as a fallback), loca, glyf and hmtx. No
// hinting is performed; outlines are flattened to line segments by the
// rasterizer in font.go.

import (
	"encoding/binary"
	"errors"
	"fmt"
)

var errBadFont = errors.New("invalid TrueType font")

type ttTable struct {
	off, length int
}

// ttPoint is a glyph outline point in font units (y grows upwards). On-curve
// points are real polygon vertices; off-curve points are quadratic controls.
type ttPoint struct {
	x, y float64
	on   bool
}

type ttContour []ttPoint

type ttCmap4 struct {
	segCount      int
	rangeBase     int // offset of idRangeOffset[0]
	endCode       []uint16
	startCode     []uint16
	idDelta       []int16
	idRangeOffset []uint16
}

type ttGlyphGroup struct {
	start, end, startGlyph uint32
}

type ttCmap12 struct {
	groups []ttGlyphGroup
}

type trueTypeFont struct {
	data        []byte
	tables      map[string]ttTable
	unitsPerEm  uint16
	ascent      int16
	numGlyphs   uint16
	numHMetrics uint16

	glyfOff          int
	indexToLocFormat int16
	loca             []uint32 // glyph byte offsets, relative to glyf
	advances         []uint16

	cmap4  *ttCmap4
	cmap12 *ttCmap12
}

// parseTrueType decodes the embedded font. Any malformed input results in an
// error, letting the caller fall back to the built-in bitmap font.
func parseTrueType(data []byte) (font *trueTypeFont, err error) {
	defer func() {
		if r := recover(); r != nil {
			font = nil
			err = fmt.Errorf("truetype: %v", r)
		}
	}()

	f := &trueTypeFont{data: data, tables: make(map[string]ttTable)}
	if _, e := f.bytes(0, 12); e != nil {
		return nil, e
	}
	version, _ := f.u32(0)
	if version != 0x00010000 && version != 0x74727565 { // 1.0 or "true"
		return nil, errors.New("truetype: unsupported sfnt version")
	}
	n, _ := f.u16(4)
	for i := 0; i < int(n); i++ {
		rec, e := f.bytes(12+16*i, 16)
		if e != nil {
			return nil, e
		}
		off := int(binary.BigEndian.Uint32(rec[8:12]))
		length := int(binary.BigEndian.Uint32(rec[12:16]))
		if _, e = f.bytes(off, length); e != nil {
			return nil, e
		}
		f.tables[string(rec[:4])] = ttTable{off: off, length: length}
	}

	head, ok := f.tables["head"]
	if !ok || head.length < 52 {
		return nil, fmt.Errorf("truetype: %w: head", errBadFont)
	}
	f.unitsPerEm, _ = f.u16(head.off + 18)
	f.indexToLocFormat, _ = f.i16(head.off + 50)
	if f.unitsPerEm == 0 || (f.indexToLocFormat != 0 && f.indexToLocFormat != 1) {
		return nil, fmt.Errorf("truetype: %w: head metrics", errBadFont)
	}

	hhea, ok := f.tables["hhea"]
	if !ok || hhea.length < 36 {
		return nil, fmt.Errorf("truetype: %w: hhea", errBadFont)
	}
	f.ascent, _ = f.i16(hhea.off + 4)
	f.numHMetrics, _ = f.u16(hhea.off + 34)

	maxp, ok := f.tables["maxp"]
	if !ok || maxp.length < 6 {
		return nil, fmt.Errorf("truetype: %w: maxp", errBadFont)
	}
	f.numGlyphs, _ = f.u16(maxp.off + 4)

	glyf, ok := f.tables["glyf"]
	if !ok {
		return nil, fmt.Errorf("truetype: %w: glyf", errBadFont)
	}
	f.glyfOff = glyf.off
	if e := f.parseCmap(); e != nil {
		return nil, e
	}
	if e := f.parseLoca(); e != nil {
		return nil, e
	}
	if e := f.parseHmtx(); e != nil {
		return nil, e
	}
	return f, nil
}

func (f *trueTypeFont) bytes(off, n int) ([]byte, error) {
	if off < 0 || n < 0 || off > len(f.data) || n > len(f.data)-off {
		return nil, errBadFont
	}
	return f.data[off : off+n], nil
}

func (f *trueTypeFont) u8(off int) (byte, error) {
	b, err := f.bytes(off, 1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (f *trueTypeFont) i8(off int) (int8, error) {
	b, err := f.bytes(off, 1)
	if err != nil {
		return 0, err
	}
	return int8(b[0]), nil
}

func (f *trueTypeFont) u16(off int) (uint16, error) {
	b, err := f.bytes(off, 2)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(b), nil
}

func (f *trueTypeFont) i16(off int) (int16, error) {
	v, err := f.u16(off)
	return int16(v), err
}

func (f *trueTypeFont) u32(off int) (uint32, error) {
	b, err := f.bytes(off, 4)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b), nil
}

func (f *trueTypeFont) parseCmap() error {
	t, ok := f.tables["cmap"]
	if !ok || t.length < 4 {
		return fmt.Errorf("truetype: %w: cmap", errBadFont)
	}
	n, err := f.u16(t.off + 2)
	if err != nil {
		return err
	}
	best4, best12 := -1, -1
	best4Platform, best12Platform := -1, -1
	for i := 0; i < int(n); i++ {
		rec := t.off + 4 + 8*i
		if rec+8 > t.off+t.length {
			break
		}
		platform, _ := f.u16(rec)
		encoding, _ := f.u16(rec + 2)
		sub, _ := f.u32(rec + 4)
		if int(sub) > t.length-2 {
			continue
		}
		subOff := t.off + int(sub)
		format, _ := f.u16(subOff)
		// Prefer the Windows Unicode BMP subtable, then the Unicode one.
		score := int(platform)
		if platform == 3 && encoding == 1 {
			score = 100
		}
		if format == 4 && score > best4Platform {
			best4, best4Platform = subOff, score
		}
		if format == 12 && score > best12Platform {
			best12, best12Platform = subOff, score
		}
	}
	if best4 >= 0 {
		if err = f.parseCmap4(best4); err == nil {
			return nil
		}
	}
	if best12 >= 0 {
		return f.parseCmap12(best12)
	}
	return fmt.Errorf("truetype: %w: no usable cmap", errBadFont)
}

func (f *trueTypeFont) parseCmap4(off int) error {
	format, err := f.u16(off)
	if err != nil || format != 4 {
		return fmt.Errorf("truetype: %w: cmap format", errBadFont)
	}
	segCountX2, err := f.u16(off + 6)
	if err != nil {
		return err
	}
	segCount := int(segCountX2) / 2
	if segCount == 0 || off+16+8*segCount > len(f.data) {
		return fmt.Errorf("truetype: %w: cmap segments", errBadFont)
	}
	c := &ttCmap4{
		segCount:      segCount,
		rangeBase:     off + 16 + 6*segCount,
		endCode:       make([]uint16, segCount),
		startCode:     make([]uint16, segCount),
		idDelta:       make([]int16, segCount),
		idRangeOffset: make([]uint16, segCount),
	}
	pos := off + 14
	for i := 0; i < segCount; i++ {
		c.endCode[i], err = f.u16(pos)
		if err != nil {
			return err
		}
		pos += 2
	}
	pos += 2 // reservedPad
	for i := 0; i < segCount; i++ {
		c.startCode[i], err = f.u16(pos)
		if err != nil {
			return err
		}
		pos += 2
	}
	for i := 0; i < segCount; i++ {
		v, e := f.u16(pos)
		if e != nil {
			return e
		}
		c.idDelta[i] = int16(v)
		pos += 2
	}
	for i := 0; i < segCount; i++ {
		c.idRangeOffset[i], err = f.u16(pos)
		if err != nil {
			return err
		}
		pos += 2
	}
	f.cmap4 = c
	return nil
}

func (f *trueTypeFont) parseCmap12(off int) error {
	format, err := f.u16(off)
	if err != nil || format != 12 {
		return fmt.Errorf("truetype: %w: cmap format", errBadFont)
	}
	n, err := f.u32(off + 12)
	if err != nil || n > 1<<20 || off+16+12*int(n) > len(f.data) {
		return fmt.Errorf("truetype: %w: cmap groups", errBadFont)
	}
	c := &ttCmap12{groups: make([]ttGlyphGroup, n)}
	pos := off + 16
	for i := range c.groups {
		c.groups[i].start, err = f.u32(pos)
		if err != nil {
			return err
		}
		c.groups[i].end, err = f.u32(pos + 4)
		if err != nil {
			return err
		}
		c.groups[i].startGlyph, err = f.u32(pos + 8)
		if err != nil {
			return err
		}
		pos += 12
	}
	f.cmap12 = c
	return nil
}

func (f *trueTypeFont) parseLoca() error {
	count := int(f.numGlyphs) + 1
	f.loca = make([]uint32, count)
	for i := 0; i < count; i++ {
		if f.indexToLocFormat == 0 {
			v, err := f.u16(f.tables["loca"].off + 2*i)
			if err != nil {
				return err
			}
			f.loca[i] = uint32(v) * 2
		} else {
			v, err := f.u32(f.tables["loca"].off + 4*i)
			if err != nil {
				return err
			}
			f.loca[i] = v
		}
		if i > 0 && f.loca[i] < f.loca[i-1] {
			return fmt.Errorf("truetype: %w: loca order", errBadFont)
		}
	}
	if int(f.loca[count-1]) > f.tables["glyf"].length {
		return fmt.Errorf("truetype: %w: loca range", errBadFont)
	}
	return nil
}

func (f *trueTypeFont) parseHmtx() error {
	t := f.tables["hmtx"]
	f.advances = make([]uint16, f.numGlyphs)
	if f.numGlyphs == 0 || f.numHMetrics == 0 {
		return fmt.Errorf("truetype: %w: hmtx", errBadFont)
	}
	last := uint16(0)
	for i := range f.advances {
		if i < int(f.numHMetrics) {
			v, err := f.u16(t.off + 4*i)
			if err != nil {
				return err
			}
			last = v
		}
		f.advances[i] = last
	}
	return nil
}

// glyphIndex returns 0 when the rune has no entry in the cmap (glyph 0 is
// .notdef, which the renderer treats as "not covered").
func (f *trueTypeFont) glyphIndex(r rune) uint16 {
	if r < 0 || r > 0x10ffff {
		return 0
	}
	if c := f.cmap4; c != nil && r <= 0xffff {
		ch := uint16(r)
		for i := 0; i < c.segCount; i++ {
			if ch > c.endCode[i] {
				continue
			}
			if ch < c.startCode[i] {
				return 0
			}
			if c.idRangeOffset[i] == 0 {
				return (ch + uint16(c.idDelta[i])) & 0xffff
			}
			addr := c.rangeBase + 2*i + int(c.idRangeOffset[i]) + 2*(int(ch)-int(c.startCode[i]))
			g, err := f.u16(addr)
			if err != nil || g == 0 {
				return 0
			}
			return (g + uint16(c.idDelta[i])) & 0xffff
		}
		return 0
	}
	if c := f.cmap12; c != nil {
		ch := uint32(r)
		for _, g := range c.groups {
			if ch < g.start {
				return 0
			}
			if ch <= g.end {
				return uint16((g.startGlyph + ch - g.start) & 0xffff)
			}
		}
	}
	return 0
}

func (f *trueTypeFont) advance(gid uint16) uint16 {
	if int(gid) >= len(f.advances) {
		return 0
	}
	return f.advances[gid]
}

func (f *trueTypeFont) glyphContours(gid uint16) ([]ttContour, error) {
	if int(gid) >= int(f.numGlyphs) {
		return nil, errBadFont
	}
	return f.decodeGlyph(gid, 0, make(map[uint16]bool))
}

func (f *trueTypeFont) decodeGlyph(gid uint16, depth int, visiting map[uint16]bool) ([]ttContour, error) {
	if depth > 8 {
		return nil, errors.New("truetype: composite depth exceeded")
	}
	start, end := int(f.loca[gid]), int(f.loca[gid+1])
	if end <= start {
		return nil, nil // empty glyph (e.g. space)
	}
	if end > f.tables["glyf"].length {
		return nil, errBadFont
	}
	p, limit := f.glyfOff+start, f.glyfOff+end
	n, err := f.i16(p)
	if err != nil {
		return nil, err
	}
	if n >= 0 {
		return f.decodeSimple(p, limit, int(n))
	}
	if visiting[gid] {
		return nil, errors.New("truetype: composite cycle")
	}
	visiting[gid] = true
	defer delete(visiting, gid)
	return f.decodeComposite(p, limit, depth, visiting)
}

func (f *trueTypeFont) decodeSimple(p, limit, n int) ([]ttContour, error) {
	if n == 0 {
		return nil, nil
	}
	if p+10+2*n > limit {
		return nil, errBadFont
	}
	endPts := make([]int, n)
	pos := p + 10
	var err error
	for i := range endPts {
		var v uint16
		v, err = f.u16(pos)
		if err != nil {
			return nil, err
		}
		endPts[i] = int(v)
		pos += 2
	}
	numPts := endPts[n-1] + 1
	instrLen, err := f.u16(pos)
	if err != nil {
		return nil, err
	}
	pos += 2 + int(instrLen)
	if pos > limit || numPts <= 0 || numPts > 65536 {
		return nil, errBadFont
	}
	flags := make([]byte, 0, numPts)
	for len(flags) < numPts {
		fl, e := f.u8(pos)
		if e != nil {
			return nil, e
		}
		pos++
		flags = append(flags, fl)
		if fl&0x08 != 0 { // REPEAT_FLAG
			rep, e := f.u8(pos)
			if e != nil {
				return nil, e
			}
			pos++
			for j := 0; j < int(rep) && len(flags) < numPts; j++ {
				flags = append(flags, fl)
			}
		}
	}
	xs, ys := make([]float64, numPts), make([]float64, numPts)
	x, y := 0, 0
	for i, fl := range flags {
		switch {
		case fl&0x02 != 0: // X_SHORT_VECTOR
			b, e := f.u8(pos)
			if e != nil {
				return nil, e
			}
			pos++
			if fl&0x10 != 0 {
				x += int(b)
			} else {
				x -= int(b)
			}
		case fl&0x10 == 0: // not X_SAME
			v, e := f.i16(pos)
			if e != nil {
				return nil, e
			}
			pos += 2
			x += int(v)
		}
		xs[i] = float64(x)
	}
	for i, fl := range flags {
		switch {
		case fl&0x04 != 0: // Y_SHORT_VECTOR
			b, e := f.u8(pos)
			if e != nil {
				return nil, e
			}
			pos++
			if fl&0x20 != 0 {
				y += int(b)
			} else {
				y -= int(b)
			}
		case fl&0x20 == 0: // not Y_SAME
			v, e := f.i16(pos)
			if e != nil {
				return nil, e
			}
			pos += 2
			y += int(v)
		}
		ys[i] = float64(y)
	}
	if pos > limit {
		return nil, errBadFont
	}
	contours := make([]ttContour, n)
	start := 0
	for i, end := range endPts {
		if end < start || end >= numPts {
			return nil, errBadFont
		}
		pts := make(ttContour, end-start+1)
		for j := start; j <= end; j++ {
			pts[j-start] = ttPoint{x: xs[j], y: ys[j], on: flags[j]&0x01 != 0}
		}
		contours[i] = pts
		start = end + 1
	}
	return contours, nil
}

func f2dot14(v int16) float64 { return float64(v) / 16384.0 }

func (f *trueTypeFont) decodeComposite(p, limit, depth int, visiting map[uint16]bool) ([]ttContour, error) {
	var out []ttContour
	pos := p
	var flags uint16
	for {
		if pos+4 > limit {
			return nil, errBadFont
		}
		var err error
		flags, err = f.u16(pos)
		if err != nil {
			return nil, err
		}
		gid, err := f.u16(pos + 2)
		if err != nil {
			return nil, err
		}
		pos += 4
		wordArgs := flags&0x0001 != 0
		xyArgs := flags&0x0002 != 0 // ARGS_ARE_XY_VALUES
		var dx, dy float64
		if wordArgs {
			if pos+4 > limit {
				return nil, errBadFont
			}
			a, _ := f.i16(pos)
			b, _ := f.i16(pos + 2)
			pos += 4
			if xyArgs {
				dx, dy = float64(a), float64(b)
			}
		} else {
			if pos+2 > limit {
				return nil, errBadFont
			}
			a, _ := f.i8(pos)
			b, _ := f.i8(pos + 1)
			pos += 2
			if xyArgs {
				dx, dy = float64(a), float64(b)
			}
		}
		xx, xy, yx, yy := 1.0, 0.0, 0.0, 1.0
		readF2Dot14 := func() (float64, error) {
			v, e := f.i16(pos)
			pos += 2
			return f2dot14(v), e
		}
		switch {
		case flags&0x0008 != 0: // WE_HAVE_A_SCALE
			s, e := readF2Dot14()
			if e != nil {
				return nil, e
			}
			xx, yy = s, s
		case flags&0x0040 != 0: // WE_HAVE_AN_X_AND_Y_SCALE
			xx, _ = readF2Dot14()
			yy, _ = readF2Dot14()
		case flags&0x0080 != 0: // WE_HAVE_A_TWO_BY_TWO
			xx, _ = readF2Dot14()
			yx, _ = readF2Dot14()
			xy, _ = readF2Dot14()
			yy, _ = readF2Dot14()
		}
		if pos > limit || visiting[gid] {
			return nil, errBadFont
		}
		child, err := f.decodeGlyph(gid, depth+1, visiting)
		if err != nil {
			return nil, err
		}
		for _, c := range child {
			cp := make(ttContour, len(c))
			for i, pt := range c {
				cp[i] = ttPoint{
					x:  xx*pt.x + yx*pt.y + dx,
					y:  xy*pt.x + yy*pt.y + dy,
					on: pt.on,
				}
			}
			out = append(out, cp)
		}
		if flags&0x0020 == 0 { // MORE_COMPONENTS
			break
		}
	}
	if flags&0x0100 != 0 { // WE_HAVE_INSTRUCTIONS
		l, err := f.u16(pos)
		if err != nil || pos+2+int(l) > limit {
			return nil, errBadFont
		}
	}
	return out, nil
}

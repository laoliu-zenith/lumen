package render

import (
	_ "embed"
	"math"
	"strings"
	"sync"

	"lumen/core"
)

// fontData is a DejaVu Sans subset covering Latin-1, the common punctuation
// and a handful of symbols. It is decoded once in init; if decoding ever
// fails, the hand-drawn bitmap font below remains in use.
//
//go:embed assets/DejaVuSans-subset.ttf
var fontData []byte

var vectorFont *trueTypeFont

// fontArt holds a hand-drawn 8x8 bitmap font for printable ASCII. Each glyph
// is eight scanlines separated by '/', '#' marks a lit pixel. Glyph bodies are
// five pixels wide with a three-pixel right gutter; lowercase letters are
// shifted down by two scanlines and use the last row for descenders.
//
// Keeping the source in readable form makes the font easy to audit and avoids
// embedding an external binary blob.
var fontArt = map[byte]string{
	' ':  "...../...../...../...../...../...../...../.....",
	'!':  "..#../..#../..#../..#../..#../...../..#../.....",
	'"':  ".#.#./.#.#./...../...../...../...../...../.....",
	'#':  ".#.#./#####/.#.#./.#.#./#####/.#.#./...../.....",
	'$':  "..#../.####/##.##/.###./..#.#/####./..#../.....",
	'%':  "##..#/##..#/...#./..#../.#.../#..##/#..##/.....",
	'&':  ".##../#..#./.##../#..#./#.#.#/#..#./.##.#/.....",
	'\'': "..#../..#../...../...../...../...../...../.....",
	'(':  "...#./..#../.#.../.#.../.#.../..#../...#./.....",
	')':  ".#.../..#../...#./...#./...#./..#../.#.../.....",
	'*':  "...../#.#.#/.###./#####/.###./#.#.#/...../.....",
	'+':  "...../..#../..#../#####/..#../..#../...../.....",
	',':  "...../...../...../...../..#../..#../.#.../.....",
	'-':  "...../...../...../#####/...../...../...../.....",
	'.':  "...../...../...../...../...../..#../..#../.....",
	'/':  "....#/...#./...#./..#../.#.../.#.../#..../.....",
	'0':  ".###./#...#/#..##/#.#.#/##..#/#...#/.###./.....",
	'1':  "..#../.##../..#../..#../..#../..#../.###./.....",
	'2':  ".###./#...#/....#/...#./..#../.#.../#####/.....",
	'3':  "####./....#/....#/.###./....#/....#/####./.....",
	'4':  "...#./..##./.#.#./#..#./#####/...#./...#./.....",
	'5':  "#####/#..../####./....#/....#/#...#/.###./.....",
	'6':  "..##./.#.../#..../####./#...#/#...#/.###./.....",
	'7':  "#####/....#/...#./..#../.#.../.#.../.#.../.....",
	'8':  ".###./#...#/#...#/.###./#...#/#...#/.###./.....",
	'9':  ".###./#...#/#...#/.####/....#/...#./.##../.....",
	':':  "...../..#../..#../...../..#../..#../...../.....",
	';':  "...../..#../..#../...../..#../..#../.#.../.....",
	'<':  "...#./..#../.#.../#..../.#.../..#../...#./.....",
	'=':  "...../...../#####/...../#####/...../...../.....",
	'>':  ".#.../..#../...#./....#/...#./..#../.#.../.....",
	'?':  ".###./#...#/....#/...#./..#../...../..#../.....",
	'@':  ".###./#...#/#.###/#.#.#/#.###/#..../.###./.....",
	'A':  ".###./#...#/#...#/#####/#...#/#...#/#...#/.....",
	'B':  "####./#...#/#...#/####./#...#/#...#/####./.....",
	'C':  ".###./#...#/#..../#..../#..../#...#/.###./.....",
	'D':  "####./#...#/#...#/#...#/#...#/#...#/####./.....",
	'E':  "#####/#..../#..../####./#..../#..../#####/.....",
	'F':  "#####/#..../#..../####./#..../#..../#..../.....",
	'G':  ".###./#...#/#..../#.###/#...#/#...#/.###./.....",
	'H':  "#...#/#...#/#...#/#####/#...#/#...#/#...#/.....",
	'I':  ".###./..#../..#../..#../..#../..#../.###./.....",
	'J':  "..###/...#./...#./...#./...#./#..#./.##../.....",
	'K':  "#...#/#..#./#.#../##.../#.#../#..#./#...#/.....",
	'L':  "#..../#..../#..../#..../#..../#..../#####/.....",
	'M':  "#...#/##.##/#.#.#/#...#/#...#/#...#/#...#/.....",
	'N':  "#...#/##..#/#.#.#/#..##/#...#/#...#/#...#/.....",
	'O':  ".###./#...#/#...#/#...#/#...#/#...#/.###./.....",
	'P':  "####./#...#/#...#/####./#..../#..../#..../.....",
	'Q':  ".###./#...#/#...#/#...#/#.#.#/#..#./.##.#/.....",
	'R':  "####./#...#/#...#/####./#.#../#..#./#...#/.....",
	'S':  ".####/#..../#..../.###./....#/....#/####./.....",
	'T':  "#####/..#../..#../..#../..#../..#../..#../.....",
	'U':  "#...#/#...#/#...#/#...#/#...#/#...#/.###./.....",
	'V':  "#...#/#...#/#...#/#...#/#...#/.#.#./..#../.....",
	'W':  "#...#/#...#/#...#/#.#.#/#.#.#/##.##/#...#/.....",
	'X':  "#...#/#...#/.#.#./..#../.#.#./#...#/#...#/.....",
	'Y':  "#...#/#...#/.#.#./..#../..#../..#../..#../.....",
	'Z':  "#####/....#/...#./..#../.#.../#..../#####/.....",
	'[':  "..###/..#../..#../..#../..#../..#../..###/.....",
	'\\': "#..../#..../..#../...#./..#../#..../#..../.....",
	']':  "###../..#../..#../..#../..#../..#../###../.....",
	'^':  "..#../.#.#./#...#/...../...../...../...../.....",
	'_':  "...../...../...../...../...../...../#####/.....",
	'`':  ".#.../.#.../..#../...../...../...../...../.....",
	'a':  "...../...../.###./....#/.####/#...#/#...#/.####",
	'b':  "#..../#..../####./#...#/#...#/#...#/#...#/####.",
	'c':  "...../...../.###./#..../#..../#..../#...#/.###.",
	'd':  "....#/....#/.####/#...#/#...#/#...#/#...#/.####",
	'e':  "...../...../.###./#...#/#####/#..../#...#/.###.",
	'f':  "..##./.#.../.#.../####./.#.../.#.../.#.../.#...",
	'g':  "...../.####/#...#/#...#/#...#/.####/....#/.###.",
	'h':  "#..../#..../####./#...#/#...#/#...#/#...#/#...#",
	'i':  "..#../...../.##../..#../..#../..#../..#../.###.",
	'j':  "...#./...../..##./...#./...#./...#./#..#./.##..",
	'k':  "#..../#..../#...#/#..#./#.#../##.../#.#../#..#.",
	'l':  ".##../..#../..#../..#../..#../..#../..#../.###.",
	'm':  "...../...../##.##/#.#.#/#.#.#/#.#.#/#.#.#/#.#.#",
	'n':  "...../...../####./#...#/#...#/#...#/#...#/#...#",
	'o':  "...../...../.###./#...#/#...#/#...#/#...#/.###.",
	'p':  "...../####./#...#/#...#/#...#/####./#..../#....",
	'q':  "...../.####/#...#/#...#/#...#/.####/....#/....#",
	'r':  "...../...../#.##./##..#/#..../#..../#..../#....",
	's':  "...../...../.####/#..../#..../.###./....#/####.",
	't':  ".#.../.#.../####./.#.../.#.../.#.../.#.../..##",
	'u':  "...../...../#...#/#...#/#...#/#...#/#...#/.####",
	'v':  "...../...../#...#/#...#/#...#/#...#/.#.#./..#..",
	'w':  "...../...../#...#/#...#/#.#.#/#.#.#/#.#.#/.#.#.",
	'x':  "...../...../#...#/.#.#./..#../..#../.#.#./#...#",
	'y':  "...../#...#/#...#/#...#/#...#/.####/....#/.###.",
	'z':  "...../...../#####/...#./..#../.#.../#..../#####",
	'{':  "...#./..#../..#../.##../..#../..#../..#../...#.",
	'|':  "..#../..#../..#../..#../..#../..#../..#../..#..",
	'}':  ".#.../..#../..#../.##../..#../..#../..#../.#...",
	'~':  "...../...../..#.#/.#.../.#.../.#.../.#.../..#.#",
}

// fontBits is the compiled form of fontArt: bit 7 is the leftmost pixel.
var fontBits [256][8]byte

func init() {
	fallback := parseGlyph(fontArt['?'])
	for i := range fontBits {
		fontBits[i] = fallback
	}
	for ch, art := range fontArt {
		fontBits[ch] = parseGlyph(art)
	}
	if f, err := parseTrueType(fontData); err == nil {
		vectorFont = f
	}
}

func parseGlyph(art string) [8]byte {
	var g [8]byte
	for r, row := range strings.Split(art, "/") {
		if r >= 8 {
			break
		}
		for col := 0; col < len(row) && col < 8; col++ {
			if row[col] == '#' {
				g[r] |= 1 << uint(7-col)
			}
		}
	}
	return g
}

// glyphKey identifies a cached, rasterized glyph. Masks are resolution
// dependent because hinting is not used: each pixel size gets its own outline
// flattening and coverage samples.
type glyphKey struct {
	r    rune
	size int // pixels per em
}

// glyphMask is a coverage mask. x0/y0 place its top-left corner relative to
// the text pen position and the top of the line, respectively.
type glyphMask struct {
	width, height int
	x0, y0        int
	alpha         []uint8
}

var (
	cacheMu      sync.Mutex
	maskCache    = make(map[glyphKey]*glyphMask)
	advanceCache = make(map[glyphKey]int)
)

func normScale(scale int) int {
	if scale < 1 {
		return 1
	}
	return scale
}

// DrawText renders text into buf with the embedded vector font at pixel size
// 12*scale. y is the TOP of the line; hhea.ascent determines the baseline.
// Glyph outlines are rasterized with 4x4 supersampling and composited with
// source-over blending, so translucent text works over any background.
// Runes outside the cmap are drawn with the built-in bitmap '?'.
func DrawText(buf *core.Buffer, x, y int, text string, c core.Color, scale int) {
	if buf == nil || text == "" {
		return
	}
	sizePx := 12 * normScale(scale)
	penX := x
	for _, r := range text {
		m := glyphMaskFor(r, sizePx)
		blendMask(buf, penX+m.x0, y+m.y0, m, c)
		penX += advanceFor(r, sizePx)
	}
}

// TextWidth returns the pixel advance width of text at pixel size 12*scale.
// It matches the pen movement performed by DrawText, which makes it suitable
// for right- and center-aligned text.
func TextWidth(text string, scale int) int {
	if text == "" {
		return 0
	}
	sizePx := 12 * normScale(scale)
	total := 0
	for _, r := range text {
		total += advanceFor(r, sizePx)
	}
	return total
}

func glyphMaskFor(r rune, sizePx int) *glyphMask {
	key := glyphKey{r: r, size: sizePx}
	cacheMu.Lock()
	m, ok := maskCache[key]
	cacheMu.Unlock()
	if ok {
		return m
	}

	if vectorFont != nil {
		if gid := vectorFont.glyphIndex(r); gid != 0 {
			if rendered, err := renderVectorGlyph(vectorFont, gid, sizePx); err == nil && rendered != nil {
				m = rendered
			}
		}
	}
	if m == nil {
		m = renderBitmapGlyph(r, sizePx)
	}

	cacheMu.Lock()
	if existing, ok := maskCache[key]; ok {
		cacheMu.Unlock()
		return existing
	}
	maskCache[key] = m
	cacheMu.Unlock()
	return m
}

func advanceFor(r rune, sizePx int) int {
	key := glyphKey{r: r, size: sizePx}
	cacheMu.Lock()
	a, ok := advanceCache[key]
	cacheMu.Unlock()
	if ok {
		return a
	}

	if vectorFont != nil {
		if gid := vectorFont.glyphIndex(r); gid != 0 {
			units := vectorFont.advance(gid)
			a = int(math.Round(float64(units) * float64(sizePx) / float64(vectorFont.unitsPerEm)))
		}
	}
	if a == 0 && (vectorFont == nil || vectorFont.glyphIndex(r) == 0) {
		a = 8 * (sizePx / 12) // bitmap fallback advance
	}

	cacheMu.Lock()
	if existing, ok := advanceCache[key]; ok {
		cacheMu.Unlock()
		return existing
	}
	advanceCache[key] = a
	cacheMu.Unlock()
	return a
}

// renderBitmapGlyph converts the legacy 8x8 art into a coverage mask scaled
// to the requested pixel size.
func renderBitmapGlyph(r rune, sizePx int) *glyphMask {
	scale := sizePx / 12
	if scale < 1 {
		scale = 1
	}
	var g [8]byte
	if vectorFont == nil && r >= 0 && r < 256 {
		g = fontBits[byte(r)]
	} else {
		g = fontBits['?']
	}
	m := &glyphMask{
		width:  8 * scale,
		height: 8 * scale,
		alpha:  make([]uint8, 8*scale*8*scale),
	}
	for row := 0; row < 8; row++ {
		for col := 0; col < 8; col++ {
			if g[row]&(1<<uint(7-col)) == 0 {
				continue
			}
			for sy := 0; sy < scale; sy++ {
				for sx := 0; sx < scale; sx++ {
					m.alpha[(row*scale+sy)*m.width+col*scale+sx] = 255
				}
			}
		}
	}
	return m
}

const maxMaskDim = 512

func renderVectorGlyph(f *trueTypeFont, gid uint16, sizePx int) (*glyphMask, error) {
	contours, err := f.glyphContours(gid)
	if err != nil {
		return nil, err
	}
	polys := flattenContours(contours)
	if len(polys) == 0 {
		return &glyphMask{}, nil // empty glyph (e.g. space)
	}

	unit := float64(sizePx) / float64(f.unitsPerEm)
	baseline := int(math.Round(float64(f.ascent) * unit))
	screen := make([][]ttPoint, len(polys))
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for i, poly := range polys {
		sp := make(ttContour, len(poly))
		for j, pt := range poly {
			sp[j] = ttPoint{x: pt.x * unit, y: float64(baseline) - pt.y*unit, on: true}
			minX = min(minX, sp[j].x)
			maxX = max(maxX, sp[j].x)
			minY = min(minY, sp[j].y)
			maxY = max(maxY, sp[j].y)
		}
		screen[i] = sp
	}
	x0, y0 := int(math.Floor(minX)), int(math.Floor(minY))
	w, h := int(math.Ceil(maxX))-x0, int(math.Ceil(maxY))-y0
	if w <= 0 || h <= 0 || w > maxMaskDim || h > maxMaskDim {
		return &glyphMask{}, nil
	}
	m := &glyphMask{
		width:  w,
		height: h,
		x0:     x0,
		y0:     y0,
		alpha:  make([]uint8, w*h),
	}
	samples := [...]float64{0.125, 0.375, 0.625, 0.875}
	for py := 0; py < h; py++ {
		for px := 0; px < w; px++ {
			covered := 0
			for _, sy := range samples {
				sampleY := float64(y0+py) + sy
				for _, sx := range samples {
					sampleX := float64(x0+px) + sx
					if winding(screen, sampleX, sampleY) != 0 {
						covered++
					}
				}
			}
			m.alpha[py*w+px] = uint8(covered * 255 / len(samples) / len(samples))
		}
	}
	return m, nil
}

// edgeSide is positive when (x,y) lies to the left of a->b.
func edgeSide(a, b ttPoint, x, y float64) float64 {
	return (b.x-a.x)*(y-a.y) - (x-a.x)*(b.y-a.y)
}

// winding returns the non-zero winding number of all polygon edges at a
// sample point. Opposite-wound inner contours therefore become holes.
func winding(polys [][]ttPoint, x, y float64) int {
	wn := 0
	for _, poly := range polys {
		n := len(poly)
		for i := 0; i < n; i++ {
			a, b := poly[i], poly[(i+1)%n]
			if a.y == b.y {
				continue
			}
			if a.y <= y {
				if b.y > y && edgeSide(a, b, x, y) > 0 {
					wn++
				}
			} else if b.y <= y && edgeSide(a, b, x, y) < 0 {
				wn--
			}
		}
	}
	return wn
}

func midPoint(a, b ttPoint) ttPoint {
	return ttPoint{x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, on: true}
}

// flattenContour turns a TrueType contour (with on/off-curve points) into a
// closed polygon of straight line segments.
func flattenContour(pts ttContour) []ttPoint {
	n := len(pts)
	if n == 0 {
		return nil
	}
	start := -1
	for i, p := range pts {
		if p.on {
			start = i
			break
		}
	}
	if start < 0 {
		// All controls: the best we can do is join their midpoints.
		poly := make([]ttPoint, n)
		for i := 0; i < n; i++ {
			poly[i] = midPoint(pts[i], pts[(i+1)%n])
		}
		return poly
	}

	poly := []ttPoint{pts[start]}
	cur := pts[start]
	for k := 1; k <= n; {
		idx := (start + k) % n
		if pts[idx].on {
			poly = append(poly, pts[idx])
			cur = pts[idx]
			k++
			continue
		}
		var controls []ttPoint
		for k <= n && !pts[(start+k)%n].on {
			controls = append(controls, pts[(start+k)%n])
			k++
		}
		end := pts[start] // k > n cannot happen: pts[start] is on-curve
		if k <= n {
			end = pts[(start+k)%n]
			k++
		}
		for j, ctrl := range controls {
			var from, to ttPoint
			if j == 0 {
				from = cur
			} else {
				from = midPoint(controls[j-1], ctrl)
			}
			if j == len(controls)-1 {
				to = end
			} else {
				to = midPoint(ctrl, controls[j+1])
			}
			poly = append(poly, flattenQuadratic(from, ctrl, to, 4)...)
			cur = to
		}
	}
	if len(poly) > 1 && poly[len(poly)-1] == poly[0] {
		poly = poly[:len(poly)-1]
	}
	return poly
}

func flattenQuadratic(p0, p1, p2 ttPoint, steps int) []ttPoint {
	out := make([]ttPoint, 0, steps)
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		u := 1 - t
		out = append(out, ttPoint{
			x:  u*u*p0.x + 2*u*t*p1.x + t*t*p2.x,
			y:  u*u*p0.y + 2*u*t*p1.y + t*t*p2.y,
			on: true,
		})
	}
	return out
}

func flattenContours(contours []ttContour) [][]ttPoint {
	out := make([][]ttPoint, 0, len(contours))
	for _, c := range contours {
		p := flattenContour(c)
		if len(p) >= 3 {
			out = append(out, p)
		}
	}
	return out
}

// blendMask composites a coverage mask with c at (x,y). Per-pixel source
// alpha is the glyph coverage scaled by c.A; core.Blend does source-over and
// Buffer.SetPixel keeps XRGB8888 destinations opaque.
func blendMask(buf *core.Buffer, x, y int, m *glyphMask, c core.Color) {
	if m == nil || m.width == 0 || m.height == 0 {
		return
	}
	for my := 0; my < m.height; my++ {
		py := y + my
		if py < 0 || py >= buf.Height {
			continue
		}
		for mx := 0; mx < m.width; mx++ {
			a := m.alpha[my*m.width+mx]
			if a == 0 {
				continue
			}
			px := x + mx
			if px < 0 || px >= buf.Width {
				continue
			}
			src := core.Color{R: c.R, G: c.G, B: c.B, A: uint8(uint32(c.A) * uint32(a) / 255)}
			buf.SetPixel(px, py, core.Blend(buf.Pixel(px, py), src))
		}
	}
}

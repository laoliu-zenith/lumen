package render

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"lumen/core"
)

// x11Renderer presents the compositor's raster in an X11 window using only
// the standard library. This is the backend for X forwarding (ssh -X) and
// nested X sessions, where neither /dev/fb0 nor DRM master is available.
type x11Renderer struct {
	baseRenderer
	conn                            net.Conn
	bo                              binary.ByteOrder
	win                             uint32
	gc                              uint32
	depth                           uint8
	format                          uint8 // visual masks
	red, green, blue                uint32
	redShift, greenShift, blueShift uint
	closed                          bool
	mu                              sync.Mutex
	events                          chan core.Event
}

var _ core.Renderer = (*x11Renderer)(nil)

const (
	xCreateWindow  = 1
	xMapWindow     = 8
	xPutImage      = 72
	xCreateGC      = 55
	xDestroyWindow = 4
	xFreeGC        = 60

	cwBackPixel  = 1 << 1
	cwEventMask  = 1 << 11
	exposureMask = 1 << 15

	imageFormatZPixmap = 2

	eventKeyPress      = 1 << 0
	eventKeyRelease    = 1 << 1
	eventButtonPress   = 1 << 2
	eventButtonRel     = 1 << 3
	eventPointerMotion = 1 << 6
)

func (r *x11Renderer) Name() string            { return "x11" }
func (r *x11Renderer) GPU() bool               { return false }
func (r *x11Renderer) Begin([]core.Rect) error { return nil }

// Events exposes input events received from the X server. The compositor
// merges this stream with evdev input when the renderer supports it.
func (r *x11Renderer) Events() <-chan core.Event { return r.events }

// readEvents translates X11 events into core events. X keycodes are evdev
// keycodes plus 8; window-relative coordinates already match our output.
func (r *x11Renderer) readEvents() {
	var buf [32]byte
	timeNS := func(b []byte) uint64 { return uint64(binary.LittleEndian.Uint32(b[4:])) * uint64(time.Millisecond) }
	mods := func(state uint16) uint32 {
		var m uint32
		if state&1 != 0 {
			m |= core.ModShift
		}
		if state&4 != 0 {
			m |= core.ModControl
		}
		if state&8 != 0 {
			m |= core.ModAlt
		}
		if state&64 != 0 {
			m |= core.ModSuper
		}
		return m
	}
	for {
		if _, err := readFull(r.conn, buf[:]); err != nil {
			return
		}
		x := int(int16(binary.LittleEndian.Uint16(buf[20:22])))
		y := int(int16(binary.LittleEndian.Uint16(buf[22:24])))
		switch buf[0] {
		case 6: // MotionNotify
			select {
			case r.events <- core.Event{Kind: core.EventPointerMotion, TimeNS: timeNS(buf[:]), Pointer: core.PointerEvent{X: x, Y: y}}:
			default:
			}
		case 4, 5: // ButtonPress, ButtonRelease
			btn := buf[1]
			p := core.PointerEvent{X: x, Y: y}
			if btn == 4 || btn == 5 {
				steps := 1
				if btn == 5 {
					steps = -1
				}
				p.AxisSteps, p.AxisY = steps, float64(steps)
				select {
				case r.events <- core.Event{Kind: core.EventPointerScroll, TimeNS: timeNS(buf[:]), Pointer: p}:
				default:
				}
				continue
			}
			const btnLeft, btnMiddle, btnRight = 0x110, 0x111, 0x112
			switch btn {
			case 1:
				p.Button = btnLeft
			case 2:
				p.Button = btnMiddle
			case 3:
				p.Button = btnRight
			default:
				p.Button = uint32(btn) + 0x100
			}
			p.State = core.KeyReleased
			if buf[0] == 4 {
				p.State = core.KeyPressed
			}
			select {
			case r.events <- core.Event{Kind: core.EventPointerButton, TimeNS: timeNS(buf[:]), Pointer: p}:
			default:
			}
		case 2, 3: // KeyPress, KeyRelease
			code := uint32(buf[1])
			if code < 8 {
				continue
			}
			code -= 8
			k := core.KeyEvent{Code: code, Key: xKeySym(code), State: core.KeyReleased, Mods: mods(binary.LittleEndian.Uint16(buf[28:30]))}
			if buf[0] == 2 {
				k.State = core.KeyPressed
			}
			select {
			case r.events <- core.Event{Kind: core.EventKey, TimeNS: timeNS(buf[:]), Key: k}:
			default:
			}
		}
	}
}

// xKeySym maps the most common evdev keycodes to printable keys so shell
// keybindings (Super+q, Alt+F2, ...) also work with X11-sourced input.
func xKeySym(code uint32) uint32 {
	switch {
	case code >= 30 && code <= 44:
		return 'a' + (code - 30)
	case code >= 2 && code <= 10:
		return '1' + (code - 2)
	case code == 11:
		return '0'
	case code == 57:
		return ' '
	case code == 28:
		return '\n'
	case code == 1:
		return 0xff1b
	default:
		return code
	}
}

func (r *x11Renderer) End() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errors.New("x11: renderer closed")
	}
	w, h := r.fb.width, r.fb.height
	rowBytes := w * 4
	data := make([]byte, rowBytes*h)
	parallelRows(h, 64, func(y int) {
		src := r.fb.data[y*r.fb.stride:]
		dst := data[y*rowBytes:]
		for x := 0; x < w; x++ {
			c := colorAt(src[x*4:])
			v := uint32(c.R)<<r.redShift | uint32(c.G)<<r.greenShift | uint32(c.B)<<r.blueShift
			r.bo.PutUint32(dst[x*4:], v)
		}
	})

	// X11 request lengths are CARD16 (in 4-byte words), so a full frame
	// cannot be sent in one PutImage. Split it into row batches.
	const maxRows = 32
	for y0 := 0; y0 < h; y0 += maxRows {
		rows := maxRows
		if y0+rows > h {
			rows = h - y0
		}
		chunk := data[y0*rowBytes : (y0+rows)*rowBytes]
		pad := (len(chunk) + 3) &^ 3
		fixed := 24
		b := make([]byte, fixed+pad)
		b[0] = xPutImage
		b[1] = imageFormatZPixmap
		r.bo.PutUint16(b[2:], uint16((fixed+pad)/4))
		r.bo.PutUint32(b[4:], r.win)
		r.bo.PutUint32(b[8:], r.gc)
		r.bo.PutUint16(b[12:], uint16(w))
		r.bo.PutUint16(b[14:], uint16(rows))
		r.bo.PutUint16(b[16:], 0)          // src x
		r.bo.PutUint16(b[18:], uint16(y0)) // src y
		b[20] = 0                          // left pad
		b[21] = r.depth
		copy(b[fixed:], chunk)
		if _, err := r.conn.Write(b); err != nil {
			return err
		}
	}
	return nil
}

func (r *x11Renderer) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	// Best-effort cleanup; the connection may already be gone.
	_ = r.freeGC()
	_ = r.destroyWindow()
	err := r.conn.Close()
	return err
}

func (r *x11Renderer) destroyWindow() error {
	b := make([]byte, 8)
	b[0] = xDestroyWindow
	r.bo.PutUint16(b[2:], 2)
	r.bo.PutUint32(b[4:], r.win)
	_, err := r.conn.Write(b)
	return err
}

func (r *x11Renderer) freeGC() error {
	b := make([]byte, 8)
	b[0] = xFreeGC
	r.bo.PutUint16(b[2:], 2)
	r.bo.PutUint32(b[4:], r.gc)
	_, err := r.conn.Write(b)
	return err
}

// newX11 connects to $DISPLAY and creates a window. It returns an error when
// DISPLAY is unset or the X server refuses the connection, so callers can
// fall back to the next backend.
func newX11() (core.Renderer, error) {
	display := os.Getenv("DISPLAY")
	if display == "" {
		return nil, errors.New("x11: DISPLAY is not set")
	}
	auth := readXauth(display)
	auth = append(auth, xauthEntry{}) // last resort: no authentication
	var lastErr error
	// SSH forwarding often installs the cookie only for the local (unix)
	// family. Try TCP first, then the unix socket with the same cookies.
	for _, unix := range []bool{false, true} {
		for _, entry := range auth {
			conn, err := dialDisplay(display, unix)
			if err != nil {
				lastErr = err
				continue
			}
			c := &x11Client{conn: conn, bo: binary.LittleEndian}
			if err := c.handshake(entry.name, entry.data); err != nil {
				_ = conn.Close()
				lastErr = err
				continue
			}
			w, h := x11WindowSize()
			if err := c.createWindow(w, h); err != nil {
				_ = conn.Close()
				lastErr = err
				continue
			}
			xr := &x11Renderer{
				baseRenderer: baseRenderer{fb: newFramebuffer(w, h)},
				conn:         conn,
				bo:           c.bo,
				win:          c.win,
				gc:           c.gc,
				depth:        c.depth,
				red:          c.red,
				green:        c.green,
				blue:         c.blue,
				redShift:     shift(c.red),
				greenShift:   shift(c.green),
				blueShift:    shift(c.blue),
				events:       make(chan core.Event, 128),
			}
			go xr.readEvents()
			return xr, nil
		}
	}
	if lastErr == nil {
		lastErr = errors.New("x11: no authentication candidates")
	}
	fmt.Fprintf(os.Stderr, "gone-desktop: x11 auth failed: display=%s xauthority=%s candidates=%d: %v\n",
		display, os.Getenv("XAUTHORITY"), len(auth), lastErr)
	return nil, lastErr
}

func x11WindowSize() (int, int) {
	if v := os.Getenv("ZENITH_X11_SIZE"); v != "" {
		parts := strings.Split(v, "x")
		if len(parts) == 2 {
			w, e1 := strconv.Atoi(parts[0])
			h, e2 := strconv.Atoi(parts[1])
			if e1 == nil && e2 == nil && w > 0 && h > 0 {
				return w, h
			}
		}
	}
	return 1280, 720
}

func shift(mask uint32) uint {
	if mask == 0 {
		return 0
	}
	n := uint(0)
	for mask&1 == 0 {
		mask >>= 1
		n++
	}
	return n
}

// ---------------------------------------------------------------------------
// Minimal X11 protocol client
// ---------------------------------------------------------------------------

type x11Client struct {
	conn net.Conn
	bo   binary.ByteOrder

	root     uint32
	idBase   uint32
	idMask   uint32
	nextID   uint32
	boServer binary.ByteOrder
	depth    uint8
	visual   uint32
	red      uint32
	green    uint32
	blue     uint32
	win      uint32
	gc       uint32
}

func dialDisplay(display string, forceUnix bool) (net.Conn, error) {
	host, numStr, screen := parseDisplay(display)
	n, err := strconv.Atoi(numStr)
	if err != nil {
		return nil, fmt.Errorf("x11: bad display %q: %w", display, err)
	}
	_ = screen // the first screen is sufficient

	if forceUnix || host == "" || host == "unix" {
		c, err := net.Dial("unix", fmt.Sprintf("/tmp/.X11-unix/X%d", n))
		if err == nil {
			return c, nil
		}
		host = "localhost"
	}
	// SSH X forwarding uses a TCP listener on 6000+display.
	if c, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(6000+n))); err == nil {
		return c, nil
	}
	// Some setups forward over the unix socket on localhost.
	return net.Dial("unix", fmt.Sprintf("/tmp/.X11-unix/X%d", n))
}

func parseDisplay(display string) (host, number, screen string) {
	s := display
	if i := strings.IndexByte(s, '/'); i >= 0 && strings.HasPrefix(s, "tcp/") {
		s = s[4:]
	}
	colon := strings.LastIndexByte(s, ':')
	if colon < 0 {
		return "", s, "0"
	}
	host = s[:colon]
	rest := s[colon+1:]
	if dot := strings.IndexByte(rest, '.'); dot >= 0 {
		return host, rest[:dot], rest[dot+1:]
	}
	return host, rest, "0"
}

func (c *x11Client) handshake(authName string, authData []byte) error {
	name := []byte(authName)
	data := authData
	req := make([]byte, 12+pad4(len(name))+pad4(len(data)))
	req[0] = 'l'                               // little-endian client
	binary.LittleEndian.PutUint16(req[2:], 11) // protocol major
	binary.LittleEndian.PutUint16(req[4:], 0)  // protocol minor
	binary.LittleEndian.PutUint16(req[6:], uint16(len(name)))
	binary.LittleEndian.PutUint16(req[8:], uint16(len(data)))
	copy(req[12:], name)
	copy(req[12+pad4(len(name)):], data)
	if _, err := c.conn.Write(req); err != nil {
		return err
	}

	header := make([]byte, 8)
	if _, err := readFull(c.conn, header); err != nil {
		return fmt.Errorf("x11: handshake: %w", err)
	}
	if header[0] != 1 {
		return fmt.Errorf("x11: connection refused by server (status %d)", header[0])
	}
	// The reply header uses the byte order requested by the client.
	length := int(binary.LittleEndian.Uint16(header[6:])) * 4
	setup := make([]byte, length)
	if _, err := readFull(c.conn, setup); err != nil {
		return err
	}
	if len(setup) < 32 {
		return errors.New("x11: short setup reply")
	}
	c.bo = binary.LittleEndian
	if setup[22] == 1 {
		c.bo = binary.BigEndian
	}
	c.boServer = c.bo
	c.idBase = c.bo.Uint32(setup[4:])
	c.idMask = c.bo.Uint32(setup[8:])
	c.nextID = 1
	vendorLen := int(c.bo.Uint16(setup[16:]))
	formats := int(setup[21])
	screens := int(setup[20])

	off := 32 + pad4(vendorLen)
	for i := 0; i < formats; i++ {
		if off+8 > len(setup) {
			return errors.New("x11: truncated format list")
		}
		off += 8
	}
	if screens < 1 || off > len(setup) {
		return errors.New("x11: no screens")
	}
	root := c.bo.Uint32(setup[off:])
	rootVisual := c.bo.Uint32(setup[off+32:])
	c.root = root
	numDepths := int(setup[off+39])
	off += 40
	for i := 0; i < numDepths; i++ {
		if off+8 > len(setup) {
			return errors.New("x11: truncated depth list")
		}
		depth := setup[off]
		numVisuals := int(c.bo.Uint16(setup[off+2:]))
		off += 8
		for j := 0; j < numVisuals; j++ {
			if off+24 > len(setup) {
				return errors.New("x11: truncated visual list")
			}
			vid := c.bo.Uint32(setup[off:])
			class := setup[off+4]
			rd := c.bo.Uint32(setup[off+8:])
			gd := c.bo.Uint32(setup[off+12:])
			bd := c.bo.Uint32(setup[off+16:])
			if vid == rootVisual && class == 4 { // TrueColor
				c.depth, c.visual, c.red, c.green, c.blue = depth, vid, rd, gd, bd
			}
			off += 24
		}
	}
	if c.visual == 0 || (c.depth != 24 && c.depth != 32) {
		return errors.New("x11: no 24/32-bit TrueColor root visual")
	}
	return nil
}

func (c *x11Client) newID() uint32 {
	id := c.idBase | (c.nextID & c.idMask)
	c.nextID++
	return id
}

func (c *x11Client) createWindow(w, h int) error {
	c.win = c.newID()
	c.gc = c.newID()

	b := make([]byte, 40)
	b[0] = xCreateWindow
	c.bo.PutUint16(b[2:], 10)
	c.bo.PutUint32(b[4:], c.win)
	c.bo.PutUint32(b[8:], c.root)
	c.bo.PutUint16(b[12:], 0) // x
	c.bo.PutUint16(b[14:], 0) // y
	c.bo.PutUint16(b[16:], uint16(w))
	c.bo.PutUint16(b[18:], uint16(h))
	c.bo.PutUint16(b[20:], 0) // border width
	c.bo.PutUint16(b[22:], 1) // InputOutput
	c.bo.PutUint32(b[24:], c.visual)
	c.bo.PutUint32(b[28:], cwBackPixel|cwEventMask)
	c.bo.PutUint32(b[32:], 0) // black background
	c.bo.PutUint32(b[36:], exposureMask|eventKeyPress|eventKeyRelease|eventButtonPress|eventButtonRel|eventPointerMotion)
	mapb := make([]byte, 8)
	mapb[0] = xMapWindow
	c.bo.PutUint16(mapb[2:], 2)
	c.bo.PutUint32(mapb[4:], c.win)

	gcb := make([]byte, 16)
	gcb[0] = xCreateGC
	c.bo.PutUint16(gcb[2:], 4)
	c.bo.PutUint32(gcb[4:], c.gc)
	c.bo.PutUint32(gcb[8:], c.win)
	c.bo.PutUint32(gcb[12:], 0) // value mask

	if _, err := c.conn.Write(b); err != nil {
		return err
	}
	if _, err := c.conn.Write(gcb); err != nil {
		return err
	}
	_, err := c.conn.Write(mapb)
	return err
}

func pad4(n int) int { return (n + 3) &^ 3 }

func readFull(conn net.Conn, b []byte) (int, error) {
	total := 0
	for total < len(b) {
		n, err := conn.Read(b[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// xauthEntry is one candidate authentication cookie for the X server.
type xauthEntry struct {
	name string
	data []byte
}

// xauthPaths lists the cookie files worth trying, in priority order.
func xauthPaths() []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	add(os.Getenv("XAUTHORITY"))
	if home, err := os.UserHomeDir(); err == nil {
		add(filepath.Join(home, ".Xauthority"))
	}
	if user := os.Getenv("SUDO_USER"); user != "" && user != "root" {
		add(filepath.Join("/home", user, ".Xauthority"))
	}
	for _, pattern := range []string{"/tmp/ssh-*/xauth*", "/tmp/xauth*", "/run/user/*/xauth*"} {
		matches, _ := filepath.Glob(pattern)
		for _, p := range matches {
			add(p)
		}
	}
	return out
}

// readXauth returns every MIT-MAGIC-COOKIE-1 entry for the display number,
// preferred variants first. SSH forwarding writes the cookie under varying
// family/address combinations (local/unix, localhost, 127.0.0.1, hostname),
// so trying a single combination is not enough.
func readXauth(display string) []xauthEntry {
	// Under sudo the effective HOME is /root while the SSH cookie belongs to
	// the original user. Read every plausible cookie store, deduplicated.
	paths := xauthPaths()
	host, num, _ := parseDisplay(display)
	hostname, _ := os.Hostname()
	preferred := []struct {
		family uint16
		addr   string
	}{
		{256, ""}, {256, hostname}, {256, host},
		{0, "127.0.0.1"}, {0, "localhost"}, {0, host},
	}

	// Parse once into records.
	type record struct {
		family uint16
		addr   string
		number string
		name   string
		cookie []byte
	}
	var records []record
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		// Xauthority records interleave a 2-byte length with each field:
		// family, addr-len+addr, number-len+number, name-len+name, data-len+data.
		for len(data) >= 4 {
			off := 0
			fn := binary.BigEndian.Uint16(data[off:])
			off += 2
			al := int(binary.BigEndian.Uint16(data[off:]))
			off += 2
			if off+al+2 > len(data) {
				break
			}
			addr := string(data[off : off+al])
			off += al
			nl := int(binary.BigEndian.Uint16(data[off:]))
			off += 2
			if off+nl+2 > len(data) {
				break
			}
			number := string(data[off : off+nl])
			off += nl
			xl := int(binary.BigEndian.Uint16(data[off:]))
			off += 2
			if off+xl+2 > len(data) {
				break
			}
			name := string(data[off : off+xl])
			off += xl
			dl := int(binary.BigEndian.Uint16(data[off:]))
			off += 2
			if off+dl > len(data) {
				break
			}
			cookie := append([]byte(nil), data[off:off+dl]...)
			off += dl
			records = append(records, record{family: fn, addr: addr, number: number, name: name, cookie: cookie})
			data = data[off:]
		}
	}

	seen := map[string]bool{}
	var out []xauthEntry
	add := func(r record) {
		key := fmt.Sprintf("%s:%x", r.name, r.cookie)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, xauthEntry{name: r.name, data: r.cookie})
	}
	for _, p := range preferred {
		for _, r := range records {
			if r.family == p.family && r.addr == p.addr && strings.HasPrefix(r.number, num) && r.name == "MIT-MAGIC-COOKIE-1" {
				add(r)
			}
		}
	}
	// Any remaining cookie with the right display number is still worth a try.
	for _, r := range records {
		if strings.HasPrefix(r.number, num) && r.name == "MIT-MAGIC-COOKIE-1" {
			add(r)
		}
	}
	if len(out) == 0 {
		// Some SSH setups keep the cookie only in the xauth database.
		if cookieEntries := xauthListCookies(num); len(cookieEntries) > 0 {
			out = append(out, cookieEntries...)
		}
	}
	return out
}

// xauthListCookies asks the xauth tool for cookies, which handles display and
// family forms the raw file parser may not recognise.
func xauthListCookies(num string) []xauthEntry {
	out, err := exec.Command("xauth", "list").Output()
	if err != nil || len(out) == 0 {
		// Under sudo the cookie belongs to the invoking user; ask xauth as
		// that user rather than root.
		if user := os.Getenv("SUDO_USER"); user != "" && user != "root" {
			out, err = exec.Command("runuser", "-u", user, "--", "xauth", "list").Output()
		}
	}
	if err != nil {
		return nil
	}
	var entries []xauthEntry
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != "MIT-MAGIC-COOKIE-1" {
			continue
		}
		// Match the display number in names like "host:10.0" or "host/unix:10".
		if !strings.Contains(fields[0], ":"+num) {
			continue
		}
		cookie, err := hex.DecodeString(fields[2])
		if err != nil {
			continue
		}
		entries = append(entries, xauthEntry{name: "MIT-MAGIC-COOKIE-1", data: cookie})
	}
	return entries
}

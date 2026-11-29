package ui

import (
	"fmt"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/res"
	"github.com/jezek/xgb/xproto"

	"ubermosh-trainer/internal/trainer"
)

const (
	ksF10       = 0xffc7
	ksEscape    = 0xff1b
	ksBackSpace = 0xff08
	ksReturn    = 0xff0d
	ksTab       = 0xff09
	ksZero      = 0x30
	ksOne       = 0x31
	ksTwo       = 0x32
	ksThree     = 0x33
	ksFour      = 0x34
	ksPeriod    = 0x2e
	ksF5        = 0xffc2
	ksF6        = 0xffc3
	ksF7        = 0xffc4
	ksF8        = 0xffc5
	winW        = 520
	winH        = 270
)

type UI struct {
	t          *trainer.Trainer
	conn       *xgb.Conn
	root       xproto.Window
	win        xproto.Window
	gc         xproto.Gcontext
	keys       map[uint32]xproto.Keycode
	mu         sync.Mutex
	open       bool
	page       int // 0 main, 1 immortal, 2 double kills
	buf        string
	msg        string
	lastVal    float64
	done       bool // a pick was made, close the menu
	f10        bool // F10 currently grabbed
	resOK      bool // X-Resource available
	grabFailed bool
	grabbed    []uint32
}

var lockMods = []uint16{0, xproto.ModMaskLock, xproto.ModMask2, xproto.ModMaskLock | xproto.ModMask2}

func Run(t *trainer.Trainer) {
	u := &UI{t: t}
	var err error
	if u.conn, err = xgb.NewConn(); err != nil {
		t.Logf("ui: x11 connect: %v", err)
		return
	}
	defer u.conn.Close()
	scr := xproto.Setup(u.conn).DefaultScreen(u.conn)
	u.root = scr.Root
	if err := u.loadKeys(); err != nil {
		t.Logf("ui: keymap: %v", err)
		return
	}
	u.win, _ = xproto.NewWindowId(u.conn)
	xproto.CreateWindow(u.conn, scr.RootDepth, u.win, u.root, int16((int(scr.WidthInPixels)-winW)/2), 0, winW, winH, 2,
		xproto.WindowClassInputOutput, scr.RootVisual,
		xproto.CwBackPixel|xproto.CwBorderPixel|xproto.CwOverrideRedirect|xproto.CwEventMask,
		[]uint32{0x101010, 0x2060c0, 1, xproto.EventMaskExposure})
	font, _ := xproto.NewFontId(u.conn)
	opened := false
	for _, n := range []string{"9x15bold", "9x15", "10x20", "fixed"} {
		if xproto.OpenFontChecked(u.conn, font, uint16(len(n)), n).Check() == nil {
			opened = true
			break
		}
	}
	if !opened {
		t.Logf("ui: no usable core font")
		return
	}
	u.gc, _ = xproto.NewGcontextId(u.conn)
	xproto.CreateGC(u.conn, u.gc, xproto.Drawable(u.win),
		xproto.GcForeground|xproto.GcBackground|xproto.GcFont,
		[]uint32{0xf0f0f0, 0x101010, uint32(font)})
	if err := res.Init(u.conn); err != nil {
		t.Logf("ui: no X-Resource extension, F10 cannot follow focus: %v", err)
	} else {
		u.resOK = true
	}
	go u.watchFocus()
	t.Logf("ui: ready, F10 is grabbed while the game window has focus")
	for {
		ev, err := u.conn.WaitForEvent()
		if err != nil {
			t.Logf("ui: x error: %v", err)
			continue
		}
		if ev == nil {
			return
		}
		switch e := ev.(type) {
		case xproto.ExposeEvent:
			u.mu.Lock()
			u.drawLocked()
			u.mu.Unlock()
		case xproto.KeyPressEvent:
			u.onKey(e.Detail)
		}
	}
}

// activePID returns the process owning the focused window, 0 when unknown. Wine windows carry
// _NET_WM_PID; native GameMaker windows do not, so the X-Resource extension is asked as well.
func (u *UI) activePID() int {
	atom := func(n string) xproto.Atom {
		r, err := xproto.InternAtom(u.conn, true, uint16(len(n)), n).Reply()
		if err != nil {
			return 0
		}
		return r.Atom
	}
	act := atom("_NET_ACTIVE_WINDOW")
	if act == 0 {
		return 0
	}
	r, err := xproto.GetProperty(u.conn, false, u.root, act, xproto.AtomWindow, 0, 1).Reply()
	if err != nil || len(r.Value) < 4 {
		return 0
	}
	w := uint32(r.Value[0]) | uint32(r.Value[1])<<8 | uint32(r.Value[2])<<16 | uint32(r.Value[3])<<24
	if pid := atom("_NET_WM_PID"); pid != 0 {
		p, err := xproto.GetProperty(u.conn, false, xproto.Window(w), pid, xproto.AtomCardinal, 0, 1).Reply()
		if err == nil && len(p.Value) >= 4 {
			return int(uint32(p.Value[0]) | uint32(p.Value[1])<<8 | uint32(p.Value[2])<<16 | uint32(p.Value[3])<<24)
		}
	}
	if !u.resOK {
		return 0
	}
	q, err := res.QueryClientIds(u.conn, 1, []res.ClientIdSpec{{Client: w, Mask: res.ClientIdMaskLocalClientPID}}).Reply()
	if err != nil {
		return 0
	}
	for _, id := range q.Ids {
		if id.Spec.Mask == res.ClientIdMaskLocalClientPID && len(id.Value) > 0 {
			return int(id.Value[0])
		}
	}
	return 0
}

// watchFocus grabs F10 only while this trainer's game has focus. Several UBERMOSH games can run
// at once, each with its own trainer, and a key can only be grabbed by one client: without this
// the first trainer would take F10 and open its menu for the wrong game.
func (u *UI) watchFocus() {
	for range time.Tick(250 * time.Millisecond) {
		mine := u.t.GamePID()
		focused := mine != 0 && u.activePID() == mine
		u.mu.Lock()
		switch {
		case focused && !u.f10:
			if err := u.grab(ksF10); err != nil {
				if !u.grabFailed { // log once per streak, not every 250 ms
					u.t.Logf("ui: cannot grab F10, another program holds it (an older trainer from another UBERMOSH game?): %v", err)
					u.grabFailed = true
				}
			} else {
				u.f10, u.grabFailed = true, false
			}
		case !focused && u.f10:
			if u.open {
				u.hide()
			}
			u.ungrab(ksF10)
			u.f10 = false
		}
		u.mu.Unlock()
	}
}

func (u *UI) loadKeys() error {
	setup := xproto.Setup(u.conn)
	n := byte(setup.MaxKeycode-setup.MinKeycode) + 1
	m, err := xproto.GetKeyboardMapping(u.conn, setup.MinKeycode, n).Reply()
	if err != nil {
		return err
	}
	u.keys = map[uint32]xproto.Keycode{}
	per := int(m.KeysymsPerKeycode)
	for i := 0; i < int(n); i++ {
		ks := uint32(m.Keysyms[i*per])
		if _, ok := u.keys[ks]; !ok {
			u.keys[ks] = setup.MinKeycode + xproto.Keycode(i)
		}
	}
	return nil
}

func (u *UI) grab(ks uint32) error {
	kc, ok := u.keys[ks]
	if !ok {
		return fmt.Errorf("keysym %#x not on keyboard", ks)
	}
	for _, m := range lockMods {
		if err := xproto.GrabKeyChecked(u.conn, true, u.root, m, kc, xproto.GrabModeAsync, xproto.GrabModeAsync).Check(); err != nil {
			return err
		}
	}
	return nil
}

func (u *UI) ungrab(ks uint32) {
	if kc, ok := u.keys[ks]; ok {
		for _, m := range lockMods {
			xproto.UngrabKey(u.conn, kc, u.root, m)
		}
	}
}

func (u *UI) wanted() []uint32 {
	ks := []uint32{ksEscape}
	if u.page == 0 {
		return append(ks, ksOne, ksTwo, ksThree, ksFour)
	}
	ks = append(ks, ksTab, ksF8)
	for d := uint32(1); d < 10; d++ {
		ks = append(ks, ksZero+d)
	}
	return ks
}

func (u *UI) regrab() {
	for _, k := range u.grabbed {
		u.ungrab(k)
	}
	u.grabbed = nil
	if !u.open {
		return
	}
	for _, k := range u.wanted() {
		if u.grab(k) == nil {
			u.grabbed = append(u.grabbed, k)
		}
	}
}

func (u *UI) resize() {
	h := uint32(winH)
	switch u.page {
	case 0:
		h = 126
	case 2, 3, 4:
		h = 130
	}
	xproto.ConfigureWindow(u.conn, u.win, xproto.ConfigWindowHeight, []uint32{h})
}

func (u *UI) goPage(p int) {
	u.page, u.buf, u.msg = p, "", ""
	u.resize()
	u.regrab()
}

func (u *UI) onKey(code xproto.Keycode) {
	u.mu.Lock()
	defer u.mu.Unlock()
	is := func(ks uint32) bool { return code == u.keys[ks] }
	switch {
	case is(ksF10):
		if u.open {
			u.hide()
		} else {
			u.show()
		}
		return
	case !u.open:
		return
	case is(ksEscape):
		if u.page == 0 {
			u.hide()
			return
		}
		u.goPage(0)
	case u.page == 0:
		if is(ksOne) {
			u.goPage(1)
		} else if is(ksTwo) {
			u.goPage(2)
		} else if is(ksThree) {
			u.goPage(3)
		} else if is(ksFour) {
			u.goPage(4)
		}
	case u.page >= 2 && u.page <= 4:
		u.killsKey(is)
		if u.done {
			u.done = false
			u.hide()
			return
		}
	default:
		u.immortalKey(is)
		if u.done {
			u.done = false
			u.hide()
			return
		}
	}
	u.drawLocked()
}

func (u *UI) immortalKey(is func(uint32) bool) {
	switch {
	case is(ksF8):
		u.t.Reset()
		u.msg = "reset"
	case is(ksTab):
		if u.t.Locked() {
			u.t.SetLock(false, 0)
			u.msg = "immortal off"
		} else if err := u.t.SetLock(true, u.lastVal); err != nil {
			u.msg = err.Error()
		} else {
			u.msg = "immortal on"
		}
	default:
		// digit key = your lives right now
		for d := uint32(1); d < 10; d++ {
			if !is(ksZero + d) {
				continue
			}
			v := float64(d)
			var n int
			var err error
			if u.t.Candidates() == 0 {
				u.lastVal = v
				for _, ty := range []trainer.Type{trainer.F64, trainer.F32, trainer.I32} {
					if n, err = u.t.Scan(ty, &v); err == nil && n > 0 {
						break
					}
				}
			} else {
				n, err = u.t.Next("eq", v)
			}
			u.report(n, err)
			u.done = true
		}
	}
}

func (u *UI) killsKey(is func(uint32) bool) {
	switch {
	case is(ksF8), is(ksTab):
		u.t.KillsReset()
		u.msg = "double score off"
	case is(ksOne):
		n, err := u.t.KillsStart(map[int]float64{2: 2, 3: 4, 4: 8}[u.page])
		u.report(n, err)
		u.done = true
	}
}

func (u *UI) report(n int, err error) {
	if err != nil {
		u.msg = err.Error()
		return
	}
	u.msg = fmt.Sprint(n, " addresses")
}

func (u *UI) show() {
	u.open, u.page, u.msg = true, 0, ""
	u.resize()
	xproto.MapWindow(u.conn, u.win)
	xproto.ConfigureWindow(u.conn, u.win, xproto.ConfigWindowStackMode, []uint32{xproto.StackModeAbove})
	u.regrab()
	u.drawLocked()
}

func (u *UI) hide() {
	u.open = false
	xproto.UnmapWindow(u.conn, u.win)
	u.regrab()
}

func (u *UI) text(y int16, s string) {
	if len(s) > 255 {
		s = s[:255]
	}
	xproto.ImageText8(u.conn, byte(len(s)), xproto.Drawable(u.win), u.gc, 12, y, s)
}

func (u *UI) drawLocked() {
	if !u.open {
		return
	}
	xproto.ClearArea(u.conn, false, u.win, 0, 0, 0, 0)
	u.text(18, "UBERMOSH TRAINER   F10 close   Esc back")
	if u.page == 0 {
		on := map[bool]string{true: "ON ", false: "off"}[u.t.Locked()]
		u.text(44, "1  Immortal ["+on+"]")
		u.text(62, "2  Double score ["+map[bool]string{true: "ON ", false: "off"}[u.t.KillsActive(2)]+"]")
		u.text(80, "3  Quadruple score ["+map[bool]string{true: "ON ", false: "off"}[u.t.KillsActive(4)]+"]")
		u.text(98, "4  Octuple score (x8) ["+map[bool]string{true: "ON ", false: "off"}[u.t.KillsActive(8)]+"]")
	} else if u.page >= 2 && u.page <= 4 {
		u.text(40, "1  Start x"+map[int]string{2: "2", 3: "4", 4: "8"}[u.page]+" (during a round)")
		u.text(62, "needs Immortal locked (take 1 hit first)")
		u.text(90, u.t.KillsStatus())
		u.text(112, "Tab/F8 off   "+u.msg)
	} else {
		for d := 1; d <= 9; d++ {
			u.text(int16(22+d*18), fmt.Sprintf("%d  %d HP / spawn", d, d))
		}
		u.text(214, fmt.Sprintf("addresses %d  hits %d  locked %v", u.t.Candidates(), u.t.Hits(), u.t.Locked()))
		u.text(232, "Tab on/off  F8 reset   "+u.msg)
	}
}

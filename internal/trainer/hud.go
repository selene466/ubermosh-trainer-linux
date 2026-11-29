package trainer

import (
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// hudWatch finds the on-screen number that follows the score without knowing where the HUD is.
// The top-left part of the screen is cut into cells. HUD text is flat colour while the scene
// behind it is noisy, so only pixels of the HUD colour (the most common bright colour there,
// which is the timer text) are hashed per cell. Each cell records the ticks at which its
// content changed; the score is the memory value whose rises line up with one cell's changes.
const (
	hudW, hudH = 704, 400 // 1920x1080 coordinates
	cellPx     = 48
)

type hudWatch struct {
	conn       *xgb.Conn
	root       xproto.Window
	sx, sy     float64
	w, h       int // region in screen pixels
	cs         int // cell size in screen pixels
	cols, rows int
	col        [3]byte // b, g, r, zero until calibrated
	last       []uint64
	Changes    [][]int // per cell: ticks at which it changed
}

func newHud() *hudWatch {
	c, err := xgb.NewConn()
	if err != nil {
		return nil
	}
	s := xproto.Setup(c).DefaultScreen(c)
	h := &hudWatch{conn: c, root: s.Root,
		sx: float64(s.WidthInPixels) / 1920, sy: float64(s.HeightInPixels) / 1080}
	h.w, h.h = int(hudW*h.sx), int(hudH*h.sy)
	h.cs = int(cellPx * h.sx)
	h.cols, h.rows = (h.w+h.cs-1)/h.cs, (h.h+h.cs-1)/h.cs
	h.last = make([]uint64, h.cols*h.rows)
	h.Changes = make([][]int, h.cols*h.rows)
	return h
}

func (h *hudWatch) close() { h.conn.Close() }

func (h *hudWatch) grab() []byte {
	r, err := xproto.GetImage(h.conn, xproto.ImageFormatZPixmap, xproto.Drawable(h.root),
		0, 0, uint16(h.w), uint16(h.h), 0xffffffff).Reply()
	if err != nil || len(r.Data) < h.w*h.h*4 {
		return nil
	}
	return r.Data
}

func (h *hudWatch) calibrate(d []byte) bool {
	cnt := map[[3]byte]int{}
	for i := 0; i+3 < len(d); i += 4 {
		if int(d[i])+int(d[i+1])+int(d[i+2]) > 420 { // bright only: HUD text, not a dull scene colour
			cnt[[3]byte{d[i], d[i+1], d[i+2]}]++
		}
	}
	best, n := [3]byte{}, 0
	for k, v := range cnt {
		if v > n {
			best, n = k, v
		}
	}
	if n < 300 {
		return false
	}
	h.col = best
	return true
}

func near(a, b byte) bool { return int(a)-int(b) < 12 && int(b)-int(a) < 12 }

// poll samples the region and records which cells changed at this tick.
func (h *hudWatch) poll(tick int) {
	d := h.grab()
	if d == nil || (h.col == [3]byte{} && !h.calibrate(d)) {
		return
	}
	acc := make([]uint64, h.cols*h.rows)
	for y := 0; y < h.h; y++ {
		row := y * h.w * 4
		for x := 0; x < h.w; x++ {
			p := row + x*4
			if near(d[p], h.col[0]) && near(d[p+1], h.col[1]) && near(d[p+2], h.col[2]) {
				acc[(y/h.cs)*h.cols+x/h.cs] += uint64(x)*2654435761 ^ uint64(y)*40503
			}
		}
	}
	for i, v := range acc {
		v++ // never 0, so the first sample is only a baseline
		if h.last[i] != 0 && v != h.last[i] {
			h.Changes[i] = append(h.Changes[i], tick)
		}
		h.last[i] = v
	}
}

package trainer

import (
	"errors"
	"math"
	"sort"
	"time"
)

// Double score. Measured on the real game: the K.O. count is a double that rises up to several
// times a second, in the same game object as the lives value (about 3 KB away). The search is
// limited to the memory around the lives address found by Immortal. For 8 seconds every
// whole-number double there is sampled together with the HUD count (hud.go). The score is what
// rises exactly when the HUD number changes: at least 90% of its rises must fall within a few
// ticks of a HUD change (a counter that rises at its own pace, like frames, scores about 50%).
// The best two get each increase added a second time. Nothing else is ever written.
type kcand struct {
	addr uint64
	prev float64
	ups  []int // ticks at which it rose
}

type killState struct {
	cands  []kcand
	watch  bool // observing
	until  time.Time
	hud    *hudWatch
	lo     uint64 // start of the sampled window
	tick   int
	active bool    // multiplying
	mult   float64 // 2 = double, 4 = quadruple
}

const (
	obsTime  = 8 * time.Second
	scoreWin = 0x10000 // bytes either side of the lives address
	maxDoubl = 2
)

// KillsStart begins the observation. Needs the lives address, so Immortal must have locked.
func (t *Trainer) KillsStart(mult float64) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	g := t.game()
	if g == nil {
		return 0, errors.New("game not attached")
	}
	if !t.lock || len(t.cands) == 0 {
		return 0, errors.New("take one hit first so Immortal locks")
	}
	lo := t.cands[0].addr - scoreWin
	b, _ := g.read(lo, 2*scoreWin)
	var out []kcand
	for i := 0; i+8 <= len(b); i += 8 {
		x := F64.decode(b[i:])
		if x >= 0 && x <= 1e7 && x == math.Floor(x) { // 0 too: the count may still be 0
			out = append(out, kcand{addr: lo + uint64(i), prev: x})
		}
	}
	h := newHud()
	if h == nil {
		return 0, errors.New("cannot read the screen")
	}
	t.kill = killState{cands: out, watch: true, until: time.Now().Add(obsTime), hud: h, mult: mult, lo: lo}
	t.Logf("score: observing %d candidates around %#x", len(out), t.cands[0].addr)
	return len(out), nil
}

func (t *Trainer) KillsReset() {
	t.mu.Lock()
	if t.kill.hud != nil {
		t.kill.hud.close()
	}
	t.kill = killState{}
	t.mu.Unlock()
}

// KillsActive reports whether the score is being multiplied by mult right now.
func (t *Trainer) KillsActive(mult float64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.kill.active && t.kill.mult == mult
}

// KillsStatus is a one-line state for the menu.
func (t *Trainer) KillsStatus() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := &t.kill
	switch {
	case k.active:
		return "x" + itoa(int(k.mult)) + " on " + itoa(len(k.cands)) + " address(es)"
	case k.watch:
		return "watching, " + itoa(int(time.Until(k.until).Seconds())+1) + "s left"
	}
	return "idle (or nothing found, see log)"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

// scoreStep runs every 50 ms while observing. caller holds t.mu
func (t *Trainer) scoreStep() {
	k := &t.kill
	k.tick++
	k.hud.poll(k.tick)
	win, _ := t.g.read(k.lo, 2*scoreWin) // one read per tick for all candidates
	var keep []kcand
	for _, c := range k.cands {
		o := int(c.addr - k.lo)
		if o+8 > len(win) {
			continue
		}
		x := F64.decode(win[o:])
		switch {
		case x == c.prev:
		case x > c.prev && x == math.Floor(x):
			c.ups = append(c.ups, k.tick)
			c.prev = x
		default:
			continue // fell, or fractional
		}
		keep = append(keep, c)
	}
	k.cands = keep
	if time.Now().Before(k.until) {
		return
	}
	k.watch = false
	changes, hudCol := k.hud.Changes, k.hud.col
	k.hud.close()
	k.hud = nil
	type scored struct {
		c   kcand
		cov float64
	}
	var pick, best []scored
	for _, c := range keep {
		if len(c.ups) < 8 {
			continue
		}
		if sc := bestCell(c.ups, changes, k.tick); sc > 0 {
			best = append(best, scored{c, sc})
			if sc >= 0.8 {
				pick = append(pick, scored{c, sc})
			}
		}
	}
	sort.Slice(pick, func(i, j int) bool { return len(pick[i].c.ups) > len(pick[j].c.ups) })
	if len(pick) > maxDoubl {
		pick = pick[:maxDoubl]
	}
	k.cands = nil
	for _, p := range pick {
		k.cands = append(k.cands, p.c)
		t.Logf("score: multiplying %#x (rose %d times, match %.0f%%, now %v)", p.c.addr, len(p.c.ups), p.cov*100, p.c.prev)
	}
	sort.Slice(best, func(i, j int) bool { return best[i].cov > best[j].cov })
	for i, p := range best {
		if i < 4 {
			t.Logf("  best %#x rose %d times, match %.0f%%", p.c.addr, len(p.c.ups), p.cov*100)
		}
	}
	k.active = len(pick) > 0
	many, cells := 0, 0
	for _, c := range keep {
		if len(c.ups) >= 8 {
			many++
		}
	}
	for _, ch := range changes {
		if len(ch) >= 8 && len(ch)*10 <= k.tick*4 {
			cells++
		}
	}
	t.Logf("score: %d ticks, %d survivors, %d rose 8+ times, %d screen cells changed 8+ times (HUD colour %v)", k.tick, len(keep), many, cells, hudCol)

	if !k.active {
		t.Logf("score: nothing matched the HUD, nothing written")
	}
}

// killsDouble adds each increase a second time. caller holds t.mu
func (t *Trainer) killsDouble() {
	for i := range t.kill.cands {
		c := &t.kill.cands[i]
		b, err := t.g.read(c.addr, 8)
		if err != nil || len(b) < 8 {
			continue
		}
		x := F64.decode(b)
		if d := x - c.prev; d > 0 && d <= 1e6 {
			x += d * (t.kill.mult - 1)
			t.g.write(c.addr, F64.encode(x))
		}
		c.prev = x
	}
}

// bestCell scores how well a value's rises line up with the changes of the best screen cell:
// min(share of rises with a cell change within 3 ticks, share of cell changes with a rise within
// 3 ticks). Cells that change on most ticks (the timer) are skipped.
func bestCell(rises []int, cells [][]int, ticks int) float64 {
	has := func(set []int, t int) bool {
		for _, s := range set {
			if s-t <= 3 && t-s <= 3 {
				return true
			}
		}
		return false
	}
	best := 0.0
	for _, ch := range cells {
		if len(ch) < 8 || len(ch)*10 > ticks*4 {
			continue
		}
		a, b := 0, 0
		for _, r := range rises {
			if has(ch, r) {
				a++
			}
		}
		for _, c := range ch {
			if has(rises, c) {
				b++
			}
		}
		best = max(best, min(float64(a)/float64(len(rises)), float64(b)/float64(len(ch))))
	}
	return best
}

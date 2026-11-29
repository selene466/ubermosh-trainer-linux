package trainer

import (
	"math"
	"time"
)

// Auto immortal: no menu needed. A background hunt keeps every whole number 1..9 stored as a
// double, drops anything that rises or changes by more than 3, and keeps what falls by 1 to 3
// (a hit). Lives only fall when you are hit, so after the first hit one address is usually left
// (else after the second). It then locks at the highest value it saw, your starting lives.
type hcand struct {
	addr     uint64
	prev, mx float64
}

type huntState struct {
	off   bool // user took manual control (F8 or menu lock)
	c     []hcand
	hits  int
	since time.Time
}

const huntRefresh = 20 * time.Second

func snapInts(g *Game) []hcand {
	regs, _ := readMaps(g.PID)
	var out []hcand
	for _, r := range regs {
		if len(r.Perms) < 2 || r.Perms[0] != 'r' || r.Perms[1] != 'w' || (r.Path != "" && r.Path != "[heap]") {
			continue
		}
		for a := r.Start; a < r.End; a += chunk {
			n := uint64(chunk)
			if a+n > r.End {
				n = r.End - a
			}
			b, _ := g.read(a, int(n))
			for i := 0; i+8 <= len(b); i += 8 {
				x := F64.decode(b[i:])
				if x >= 1 && x <= 9 && x == math.Floor(x) {
					out = append(out, hcand{a + uint64(i), x, x})
				}
			}
		}
	}
	return out
}

// huntStep runs every 100 ms while no lock is set. caller holds t.mu
func (t *Trainer) huntStep() {
	h := &t.hunt
	age := time.Since(h.since)
	if (len(h.c) == 0 && age > 3*time.Second) || (h.hits == 0 && age > huntRefresh) {
		h.c, h.hits, h.since = snapInts(t.g), 0, time.Now()
		t.Logf("hunt: snapshot %d", len(h.c))
		return
	}
	if len(h.c) == 0 {
		return
	}
	var same, hit []hcand
	for _, c := range h.c {
		b, err := t.g.read(c.addr, 8)
		if err != nil || len(b) < 8 {
			continue
		}
		x := F64.decode(b)
		switch {
		case x == c.prev:
			same = append(same, c)
		case x == c.prev-1 && x >= 1: // lives fall by exactly 1 per hit and stay above 0
			hit = append(hit, hcand{c.addr, x, c.mx})
		}
	}
	if len(hit) == 0 {
		h.c = same
		return
	}
	h.c, h.hits = hit, h.hits+1
	t.Logf("hunt: hit %d -> %d addresses", h.hits, len(hit))
	if len(hit) == 1 || (h.hits >= 2 && len(hit) <= 4) {
		t.typ, t.cands, t.scaned, t.auto = F64, nil, true, false
		t.lockV = 0
		for _, c := range hit {
			t.cands = append(t.cands, cand{c.addr, c.prev})
			t.lockV = math.Max(t.lockV, c.mx)
			t.Logf("  %#x = %v (max %v)", c.addr, c.prev, c.mx)
		}
		t.lock = true
		t.Logf("hunt: locked at %v", t.lockV)
		h.c = nil
	}
}

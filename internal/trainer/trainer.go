package trainer

import (
	"errors"
	"fmt"
	"math"
	"os"
	"sync"
	"time"
)

type Trainer struct {
	mu     sync.Mutex
	g      *Game
	quit   chan struct{}
	log    *os.File
	typ    Type
	cands  []cand
	scaned bool
	lock   bool
	lockV  float64
	auto   bool
	kill   killState
	hunt   huntState
	tried  time.Time
	startV float64
	hits   int
}

func New() *Trainer {
	lf, _ := os.OpenFile(os.Getenv("HOME")+"/.cache/ubermosh-trainer.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if st, err := lf.Stat(); err == nil && st.Size() > 1<<20 {
		lf.Truncate(0) // several games can run at once, so append and only trim when big
	}
	return &Trainer{quit: make(chan struct{}), log: lf}
}

func (t *Trainer) Logf(f string, a ...any) {
	if t.log != nil {
		fmt.Fprintf(t.log, time.Now().Format("15:04:05 ")+fmt.Sprint(os.Getpid())+" "+f+"\n", a...)
	}
}

func (t *Trainer) Stop() {
	close(t.quit)
	t.mu.Lock()
	if t.g != nil {
		t.g.mem.Close()
		t.g = nil
	}
	t.mu.Unlock()
}

// caller holds t.mu
func (t *Trainer) game() *Game {
	if t.g != nil {
		if _, err := os.Stat(fmt.Sprintf("/proc/%d", t.g.PID)); err == nil {
			return t.g
		}
		t.g.mem.Close() // game exited, look for the next one
		t.g = nil
		t.hunt, t.lock, t.cands = huntState{}, false, nil
	}
	if time.Since(t.tried) < 500*time.Millisecond {
		return nil
	}
	t.tried = time.Now()
	g, err := attach()
	if err != nil {
		return nil
	}
	t.g = g
	t.Logf("attached pid=%d", g.PID)
	return g
}

func (t *Trainer) Run() {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	n := 0
	for {
		select {
		case <-t.quit:
			return
		case <-tick.C:
		}
		t.mu.Lock()
		n++
		if t.auto && !t.lock && n%10 == 0 && t.game() != nil {
			t.autoNarrow()
		}
		if !t.lock && !t.auto && !t.hunt.off && n%10 == 0 && t.game() != nil {
			t.huntStep()
		}
		if t.kill.watch && n%2 == 0 && t.game() != nil {
			t.scoreStep()
		}
		if t.kill.active && t.game() != nil {
			t.killsDouble()
		}
		if t.game() != nil && t.lock {
			// restore only when the value fell below the frozen one (a hit). A higher value
			// (full health after a new round, or the real maximum) raises the frozen one.
			sz := t.typ.size()
			for _, c := range t.cands {
				cur, err := t.g.read(c.addr, sz)
				if err != nil || len(cur) != sz {
					continue
				}
				v := t.typ.decode(cur)
				if v > t.lockV && v <= 9 && v == math.Floor(v) {
					t.lockV = v
				} else if v < t.lockV {
					t.g.write(c.addr, t.typ.encode(t.lockV))
				}
			}
		}
		t.mu.Unlock()
	}
}

// GamePID is the attached game process, 0 when none.
func (t *Trainer) GamePID() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if g := t.game(); g != nil {
		return g.PID
	}
	return 0
}

func (t *Trainer) Candidates() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.cands)
}

func (t *Trainer) Locked() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lock
}

func (t *Trainer) Reset() {
	t.mu.Lock()
	t.cands, t.scaned, t.lock, t.auto, t.hits = nil, false, false, false, 0
	t.hunt = huntState{}
	t.mu.Unlock()
}

// Scan starts a new search: v == nil snapshots 1..1000, otherwise exact value.
func (t *Trainer) Scan(ty Type, v *float64) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	g := t.game()
	if g == nil {
		return 0, errors.New("game not attached")
	}
	if t.lock {
		return 0, errors.New("immortal is on, press F8 to reset first")
	}
	c, err := scanFirst(g, ty, v)
	if err != nil {
		return 0, err
	}
	t.typ, t.cands, t.scaned, t.lock, t.hits = ty, c, true, false, 0
	t.auto = v != nil // exact-value scan: narrow by itself while you play
	if v != nil {
		t.startV = *v
	}
	t.Logf("scan %v -> %d", ty, len(c))
	return len(c), nil
}

// Next narrows the candidates: eq V, chg, same, inc, dec.
func (t *Trainer) Next(op string, v float64) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	g := t.game()
	if g == nil || !t.scaned {
		return 0, errors.New("scan first")
	}
	t.lock = false
	t.cands = filter(g, t.typ, t.cands, op, v)
	t.Logf("next %s %v -> %d", op, v, len(t.cands))
	return len(t.cands), nil
}

// SetLock freezes every candidate at v (the full health value) or releases them.
func (t *Trainer) SetLock(on bool, v float64) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.auto = false
	if !on {
		t.lock = false
		return nil
	}
	if len(t.cands) == 0 {
		return errors.New("find the address first")
	}
	if len(t.cands) > 32 {
		return fmt.Errorf("%d candidates, narrow below 33", len(t.cands))
	}
	t.lockV, t.lock = v, true
	return nil
}

// autoNarrow runs while a search is armed and you play. A candidate that dropped by 1 to 3
// (hits taken) survives; once any hit is seen only those stay. Before the first hit, changing
// values are dropped. caller holds t.mu
func (t *Trainer) autoNarrow() {
	sz := t.typ.size()
	var same, hit []cand
	for _, c := range t.cands {
		b, err := t.g.read(c.addr, sz)
		if err != nil || len(b) < sz {
			continue
		}
		x := t.typ.decode(b)
		switch {
		case x == c.prev:
			same = append(same, c)
		case x == c.prev-1 && x >= 1: // lives fall by exactly 1 per hit and stay above 0
			hit = append(hit, cand{c.addr, x})
		}
	}
	if len(hit) > 0 {
		t.cands, t.hits = hit, t.hits+1
		t.Logf("auto: hit %d -> %d addresses", t.hits, len(hit))
		for _, c := range hit {
			t.Logf("  %#x = %v", c.addr, c.prev)
		}
		if (t.hits >= 2 && len(hit) <= 4) || len(hit) == 1 {
			t.lock, t.lockV, t.auto = true, t.startV, false
			t.Logf("auto: locked at %v", t.startV)
		}
	} else if len(same) != len(t.cands) {
		t.cands = same
	}
}

func (t *Trainer) Hits() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.hits
}

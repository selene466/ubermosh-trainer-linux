package trainer

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// ServeDebug: line protocol on the unix socket named by TRAINER_DEBUG (off when unset).
//
//	info | scan f64|f32|i32 [V] | next eq V|chg|same|inc|dec | list [N] | rd A N | wr A HEX
//	| lock V | unlock | reset
func (t *Trainer) ServeDebug() {
	path := os.Getenv("TRAINER_DEBUG")
	if path == "" {
		return
	}
	os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Logf("debug: %v", err)
		return
	}
	os.Chmod(path, 0o600)
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			f := strings.Fields(sc.Text())
			if len(f) == 0 {
				continue
			}
			fmt.Fprintln(c, t.debugCmd(f))
		}
		c.Close()
	}
}

func (t *Trainer) debugCmd(f []string) string {
	num := func(i int) float64 {
		if i >= len(f) {
			return 0
		}
		v, _ := strconv.ParseFloat(f[i], 64)
		return v
	}
	res := func(n int, err error) string {
		if err != nil {
			return "err " + err.Error()
		}
		return fmt.Sprint(n, " candidates")
	}
	switch f[0] {
	case "info":
		t.mu.Lock()
		defer t.mu.Unlock()
		g := t.game()
		if g == nil {
			return "no game"
		}
		return fmt.Sprintf("pid %d type %v cands %d lock %v", g.PID, t.typ, len(t.cands), t.lock)
	case "scan":
		if len(f) < 2 {
			return "usage: scan f64|f32|i32 [V]"
		}
		ty, ok := ParseType(f[1])
		if !ok {
			return "bad type"
		}
		var v *float64
		if len(f) > 2 {
			x := num(2)
			v = &x
		}
		return res(t.Scan(ty, v))
	case "next":
		if len(f) < 2 {
			return "usage: next eq V|chg|same|inc|dec"
		}
		return res(t.Next(f[1], num(2)))
	case "list":
		n := 20
		if len(f) > 1 {
			n = int(num(1))
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		g := t.game()
		if g == nil {
			return "no game"
		}
		var sb strings.Builder
		for i, c := range t.cands {
			if i >= n {
				break
			}
			b, _ := g.read(c.addr, t.typ.size())
			if len(b) == t.typ.size() {
				fmt.Fprintf(&sb, "%#x %v (was %v)\n", c.addr, t.typ.decode(b), c.prev)
			}
		}
		return sb.String() + fmt.Sprint(len(t.cands), " total")
	case "rd":
		if len(f) < 3 {
			return "usage: rd ADDR N"
		}
		a, _ := strconv.ParseUint(strings.TrimPrefix(f[1], "0x"), 16, 64)
		t.mu.Lock()
		defer t.mu.Unlock()
		g := t.game()
		if g == nil {
			return "no game"
		}
		b, err := g.read(a, int(num(2)))
		if err != nil && len(b) == 0 {
			return "err " + err.Error()
		}
		return hex.EncodeToString(b)
	case "wr":
		if len(f) < 3 {
			return "usage: wr ADDR HEX"
		}
		a, _ := strconv.ParseUint(strings.TrimPrefix(f[1], "0x"), 16, 64)
		b, err := hex.DecodeString(f[2])
		if err != nil {
			return "err " + err.Error()
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		g := t.game()
		if g == nil {
			return "no game"
		}
		if err := g.write(a, b); err != nil {
			return "err " + err.Error()
		}
		return "ok"
	case "lock":
		if err := t.SetLock(true, num(1)); err != nil {
			return "err " + err.Error()
		}
		return "locked"
	case "unlock":
		t.SetLock(false, 0)
		return "unlocked"
	case "livesat": // livesat HEXADDR V: pretend Immortal locked there
		a, _ := strconv.ParseUint(strings.TrimPrefix(f[1], "0x"), 16, 64)
		t.mu.Lock()
		t.cands, t.lock, t.lockV, t.typ = []cand{{a, num(2)}}, true, num(2), F64
		t.mu.Unlock()
		return "ok"
	case "kills":
		m := num(1)
		if m < 2 {
			m = 2
		}
		return res(t.KillsStart(m))
	case "killstatus":
		return t.KillsStatus()
	case "reset":
		t.Reset()
		return "ok"
	}
	return "unknown command"
}

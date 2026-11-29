package trainer

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	chunk    = 4 << 20
	maxCands = 8_000_000
)

type Type int

const (
	F64 Type = iota
	F32
	I32
)

func (t Type) String() string { return [...]string{"f64", "f32", "i32"}[t] }
func (t Type) size() int {
	if t == F64 {
		return 8
	}
	return 4
}

func ParseType(s string) (Type, bool) {
	for t := F64; t <= I32; t++ {
		if t.String() == s {
			return t, true
		}
	}
	return 0, false
}

func (t Type) decode(b []byte) float64 {
	switch t {
	case F32:
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
	case I32:
		return float64(int32(binary.LittleEndian.Uint32(b)))
	}
	return math.Float64frombits(binary.LittleEndian.Uint64(b))
}

func (t Type) encode(v float64) []byte {
	switch t {
	case F32:
		return binary.LittleEndian.AppendUint32(nil, math.Float32bits(float32(v)))
	case I32:
		return binary.LittleEndian.AppendUint32(nil, uint32(int32(v)))
	}
	return binary.LittleEndian.AppendUint64(nil, math.Float64bits(v))
}

type cand struct {
	addr uint64
	prev float64
}

// scanFirst: v != nil keeps exact matches, v == nil snapshots every value in 1..1000.
func scanFirst(g *Game, t Type, v *float64) ([]cand, error) {
	regs, err := readMaps(g.PID)
	if err != nil {
		return nil, err
	}
	sz := t.size()
	var out []cand
	for _, r := range regs {
		// malloc arenas and heap: private anonymous rw memory
		if len(r.Perms) < 2 || r.Perms[0] != 'r' || r.Perms[1] != 'w' || (r.Path != "" && r.Path != "[heap]") {
			continue
		}
		for a := r.Start; a < r.End; a += chunk {
			n := uint64(chunk)
			if a+n > r.End {
				n = r.End - a
			}
			b, _ := g.read(a, int(n))
			for i := 0; i+sz <= len(b); i += sz {
				x := t.decode(b[i:])
				if (v != nil && x == *v) || (v == nil && x >= 1 && x <= 1000) {
					out = append(out, cand{a + uint64(i), x})
				}
			}
			if len(out) > maxCands {
				return nil, errors.New(fmt.Sprint("over ", maxCands, " matches, use a value that is less common"))
			}
		}
	}
	return out, nil
}

// filter keeps candidates whose current value passes op (eq, chg, same, inc, dec) and updates prev.
func filter(g *Game, t Type, in []cand, op string, v float64) []cand {
	var out []cand
	sz := t.size()
	for _, c := range in {
		b, err := g.read(c.addr, sz)
		if err != nil || len(b) < sz {
			continue
		}
		x := t.decode(b)
		ok := false
		switch op {
		case "eq":
			ok = x == v
		case "chg":
			ok = x != c.prev
		case "same":
			ok = x == c.prev
		case "inc":
			ok = x > c.prev
		case "dec":
			ok = x < c.prev
		}
		if ok {
			out = append(out, cand{c.addr, x})
		}
	}
	return out
}

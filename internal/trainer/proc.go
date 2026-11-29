package trainer

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Region struct {
	Start, End uint64
	Perms      string
	Path       string
}

type Game struct {
	PID int
	mem *os.File
}

// minRSS: launchers (steam wrapper, proton, bash) stay far below this, the game does not.
const minRSS = 150 << 20

func ppid(pid int) int {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	// "pid (comm) S ppid ...", comm may contain spaces and parens
	i := strings.LastIndexByte(string(b), ')')
	f := strings.Fields(string(b)[i+1:])
	if len(f) < 2 {
		return 0
	}
	n, _ := strconv.Atoi(f[1])
	return n
}

func rss(pid int) uint64 {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/statm", pid))
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) < 2 {
		return 0
	}
	n, _ := strconv.ParseUint(f[1], 10, 64)
	return n * uint64(os.Getpagesize())
}

// findPID autodetects the game: the trainer is the game's launcher (Steam launch option), so
// the game is the descendant process with the biggest memory use. Works for the native runner
// and for the Windows exe under Wine/Proton alike.
func findPID() (int, error) {
	if v := os.Getenv("TRAINER_PID"); v != "" { // debug: attach to a running game
		n, err := strconv.Atoi(v)
		return n, err
	}
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return 0, err
	}
	parent := map[int]int{}
	var pids []int
	for _, e := range ents {
		if pid, err := strconv.Atoi(e.Name()); err == nil {
			parent[pid] = ppid(pid)
			pids = append(pids, pid)
		}
	}
	me := os.Getpid()
	best, bestRSS := 0, uint64(minRSS)
	for _, pid := range pids {
		for p, n := pid, 0; p > 1 && n < 64; p, n = parent[p], n+1 {
			if p == me && pid != me {
				if r := rss(pid); r > bestRSS {
					best, bestRSS = pid, r
				}
				break
			}
		}
	}
	if best == 0 {
		return 0, errors.New("game process not found")
	}
	return best, nil
}

func readMaps(pid int) ([]Region, error) {
	f, err := os.Open(fmt.Sprintf("/proc/%d/maps", pid))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Region
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		if len(fl) < 5 {
			continue
		}
		var r Region
		a := strings.SplitN(fl[0], "-", 2)
		r.Start, _ = strconv.ParseUint(a[0], 16, 64)
		r.End, _ = strconv.ParseUint(a[1], 16, 64)
		r.Perms = fl[1]
		if len(fl) >= 6 {
			r.Path = strings.Join(fl[5:], " ")
		}
		out = append(out, r)
	}
	return out, sc.Err()
}

func attach() (*Game, error) {
	pid, err := findPID()
	if err != nil {
		return nil, err
	}
	m, err := os.OpenFile(fmt.Sprintf("/proc/%d/mem", pid), os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open mem: %w", err)
	}
	return &Game{PID: pid, mem: m}, nil
}

func (g *Game) read(addr uint64, n int) ([]byte, error) {
	b := make([]byte, n)
	k, err := g.mem.ReadAt(b, int64(addr))
	return b[:k], err
}

func (g *Game) write(addr uint64, b []byte) error {
	_, err := g.mem.WriteAt(b, int64(addr))
	return err
}

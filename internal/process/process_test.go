package process

import (
	"errors"
	"os"
	"runtime"
	"testing"
	"time"
)

// tree is a made-up process table.
type tree map[int]Process

func (t tree) Process(pid int) (Process, error) {
	p, ok := t[pid]
	if !ok {
		return Process{}, ErrGone
	}
	p.PID = pid
	return p, nil
}

func (t tree) TTYName(uint64) (string, error) { return "/dev/ttys001", nil }

func TestAgent(t *testing.T) {
	const tty = 0x10000001
	for name, tc := range map[string]struct {
		tree tree
		want int
		tty  uint64
		err  error
	}{
		"the agent ran the hook itself": {
			tree: tree{10: {PPID: 5, Name: "claude", TTY: tty}, 5: {PPID: 1, Name: "zsh", TTY: tty}},
			want: 10, tty: tty,
		},
		"through sh": {
			tree: tree{10: {PPID: 9, Name: "sh"}, 9: {PPID: 5, Name: "claude", TTY: tty}},
			want: 9, tty: tty,
		},
		"through a login shell, with no tty of its own, and sh": {
			tree: tree{10: {PPID: 9, Name: "sh"}, 9: {PPID: 8, Name: "-zsh"}, 8: {PPID: 5, Name: "codex", TTY: tty}},
			want: 8, tty: tty,
		},
		"an agent run by node": {
			tree: tree{10: {PPID: 9, Name: "bash"}, 9: {PPID: 5, Name: "node", TTY: tty}},
			want: 9, tty: tty,
		},
		"an agent with no tty, in a script that has one": {
			tree: tree{10: {PPID: 9, Name: "sh"}, 9: {PPID: 5, Name: "claude"}, 5: {PPID: 1, Name: "zsh", TTY: tty}},
			want: 9,
		},
		"the agent has ended, so the shell is an orphan": {
			tree: tree{10: {PPID: 1, Name: "sh"}, 1: {Name: "launchd"}},
			err:  ErrNoAgent,
		},
		"the hook is an orphan": {tree: tree{}, err: ErrNoAgent},
		"a process that ends while the walk reads it": {
			tree: tree{10: {PPID: 9, Name: "sh"}},
			err:  ErrGone,
		},
		"a loop": {
			tree: tree{10: {PPID: 9, Name: "sh"}, 9: {PPID: 10, Name: "sh"}},
			err:  ErrNoAgent,
		},
	} {
		t.Run(name, func(t *testing.T) {
			from := 10
			if len(tc.tree) == 0 {
				from = 1
			}
			got, err := Agent(tc.tree, from)
			if !errors.Is(err, tc.err) {
				t.Fatalf("error %v, want %v", err, tc.err)
			}
			if got.PID != tc.want || got.TTY != tc.tty {
				t.Errorf("found %+v, want process %d with tty %#x", got, tc.want, tc.tty)
			}
		})
	}
}

func TestSame(t *testing.T) {
	at := time.Unix(100, 0)
	p := Process{PID: 7, Started: at}
	if !p.Same(7, at.UTC()) {
		t.Error("a process isn't itself")
	}
	if p.Same(7, at.Add(time.Second)) || p.Same(8, at) {
		t.Error("a reused ID, or another one, counts as the same process")
	}
}

// TestSystem reads this very test's process.
func TestSystem(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("reading processes needs macOS")
	}
	p, err := System{}.Process(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if p.PID != os.Getpid() || p.PPID != os.Getppid() || p.Name == "" {
		t.Errorf("read %+v, want process %d with parent %d", p, os.Getpid(), os.Getppid())
	}
	if age := time.Since(p.Started); age < 0 || age > time.Hour {
		t.Errorf("started %v ago", age)
	}
	if p.TTY != 0 {
		if name, err := (System{}).TTYName(p.TTY); err != nil {
			t.Errorf("the tty's name: %q, %v", name, err)
		}
	}
	// macOS gives no process an ID this high.
	if _, err := (System{}).Process(1 << 30); !errors.Is(err, ErrGone) {
		t.Errorf("a process that isn't there: %v, want ErrGone", err)
	}
}

func TestTTYByDeviceUnknown(t *testing.T) {
	if name, err := TTYByDevice(0xfffffff0); err == nil {
		t.Errorf("found %q for a device that isn't there", name)
	}
}

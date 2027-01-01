package e2e

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/creack/pty"
)

// terminal runs the live view in a simulated terminal and reads its screen.
type terminal struct {
	t    *testing.T
	cmd  *exec.Cmd
	pty  *os.File
	done chan struct{}

	mu     sync.Mutex
	screen *cvt.Emulator
	raw    strings.Builder
}

func startLive(t *testing.T, box sandbox, width, height int, args ...string) *terminal {
	t.Helper()
	box.ready()
	term := &terminal{t: t, screen: cvt.NewEmulator(width, height), done: make(chan struct{})}
	term.cmd = exec.Command(binary, args...)
	term.cmd.Env = box.env
	file, err := pty.StartWithSize(term.cmd, size(width, height))
	if err != nil {
		t.Fatal(err)
	}
	term.pty = file
	// The program asks the terminal questions; the emulator answers them.
	go func() { _, _ = io.Copy(file, term.screen) }()
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		buffer := make([]byte, 32<<10)
		for {
			n, err := file.Read(buffer)
			term.mu.Lock()
			term.raw.Write(buffer[:n])
			_, _ = term.screen.Write(buffer[:n])
			term.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() {
		_ = term.cmd.Wait()
		select { // the rest of the output is still on its way
		case <-drained:
		case <-time.After(2 * time.Second):
		}
		close(term.done)
	}()
	t.Cleanup(func() {
		_ = term.cmd.Process.Kill()
		<-term.done
		_ = file.Close()
		_ = term.screen.Close()
		if out := term.output(); strings.Contains(out, "panic:") || strings.Contains(out, "DATA RACE") {
			t.Errorf("revdeck crashed:\n%s", out)
		} else if strings.Contains(out, token) {
			t.Error("the token leaked to the screen")
		}
	})
	return term
}

func size(width, height int) *pty.Winsize {
	return &pty.Winsize{Cols: uint16(width), Rows: uint16(height)}
}

func (term *terminal) output() string {
	term.mu.Lock()
	defer term.mu.Unlock()
	return term.raw.String()
}

func (term *terminal) text() string {
	term.mu.Lock()
	defer term.mu.Unlock()
	return term.screen.String()
}

func (term *terminal) resize(width, height int) {
	term.t.Helper()
	term.mu.Lock()
	term.screen.Resize(width, height)
	term.mu.Unlock()
	if err := pty.Setsize(term.pty, size(width, height)); err != nil {
		term.t.Fatal(err)
	}
}

func (term *terminal) press(keys string) {
	term.t.Helper()
	if _, err := io.WriteString(term.pty, keys); err != nil {
		term.t.Fatal(err)
	}
}

// waitFor waits until the screen shows want.
func (term *terminal) waitFor(want string) {
	term.t.Helper()
	term.waitUntil(fmt.Sprintf("%q", want), func(screen string) bool { return strings.Contains(screen, want) })
}

func (term *terminal) waitUntil(what string, done func(screen string) bool) {
	term.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if done(term.text()) {
			return
		}
		select {
		case <-term.done:
			term.t.Fatalf("revdeck exited while waiting for %s:\n%s", what, term.output())
		default:
		}
	}
	term.t.Fatalf("no %s on the screen:\n%s", what, term.text())
}

// waitExit checks that the program ends quickly and gives the terminal back.
func (term *terminal) waitExit(code int) {
	term.t.Helper()
	term.waitExitWithin(5*time.Second, code)
}

func (term *terminal) waitExitWithin(limit time.Duration, code int) {
	term.t.Helper()
	select {
	case <-term.done:
	case <-time.After(limit):
		screen := term.text()
		// Go answers SIGQUIT with the stack of every goroutine.
		_ = term.cmd.Process.Signal(syscall.SIGQUIT)
		<-term.done
		term.t.Fatalf("still running after %v:\n%s\n%s", limit, screen, last(term.output(), 20000))
	}
	if got := term.cmd.ProcessState.ExitCode(); got != code {
		term.t.Errorf("exit %d, want %d", got, code)
	}
	term.mu.Lock()
	defer term.mu.Unlock()
	if term.screen.IsAltScreen() || term.screen.CursorHidden() {
		term.t.Error("the terminal was not restored")
	}
}

func liveForge(t *testing.T, kind string, pulls ...*pull) (*forge, sandbox) {
	f := newForge(t, kind, &repo{name: "acorn/alpha", pulls: pulls})
	return f, newSandbox(t, f)
}

func liveArgs(f *forge, extra ...string) []string {
	return append([]string{f.kind, "--repo", "acorn/alpha", "--interval", "1h"}, extra...)
}

func TestLiveKeys(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		pulls := numbered(40)
		// Rows are sorted by date, so give the rows a known order: 1, 2, 3, …
		for index, p := range pulls {
			p.updated = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(-time.Duration(index) * time.Hour).Format(time.RFC3339)
		}
		f, box := liveForge(t, kind, pulls...)
		term := startLive(t, box, 120, 20, liveArgs(f)...)
		selected := func(number int) {
			t.Helper()
			term.waitFor(fmt.Sprintf("Selected: acorn/alpha #%d ", number))
			term.waitFor(fmt.Sprintf("Change %d ", number))
		}
		selected(1)
		for _, step := range []struct {
			keys string
			want int
		}{
			{"j", 2}, {"\x1b[B", 3}, {"k", 2}, {"\x1b[A", 1}, {"k", 1}, {"G", 40}, {"j", 40}, {"g", 1},
			{"\x1b[6~", 14}, {"\x1b[6~", 27}, {"\x1b[5~", 14}, {"\x1b[F", 40}, {"\x1b[H", 1}, {"jjjjj", 6},
		} {
			term.press(step.keys)
			selected(step.want)
		}
		term.press("q")
		term.waitExit(0)
	})
}

func TestLiveExits(t *testing.T) {
	for name, stop := range map[string]func(*terminal){
		"q":       func(term *terminal) { term.press("q") },
		"ctrl+c":  func(term *terminal) { term.press("\x03") },
		"SIGTERM": func(term *terminal) { _ = term.cmd.Process.Signal(syscall.SIGTERM) },
		"SIGINT":  func(term *terminal) { _ = term.cmd.Process.Signal(syscall.SIGINT) },
	} {
		for _, hanging := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s hanging=%v", name, hanging), func(t *testing.T) {
				t.Parallel()
				f, box := liveForge(t, "forgejo", numbered(2)...)
				if hanging {
					f.hook = hang
				}
				term := startLive(t, box, 100, 20, liveArgs(f)...)
				if hanging {
					term.waitFor("Loading pull requests")
				} else {
					term.waitFor("Change 1")
				}
				stop(term)
				term.waitExit(0)
			})
		}
	}
}

func TestLiveResize(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		pulls := numbered(30)
		pulls[3].title = strings.Repeat("日本語 👩‍👩‍👧 ", 30)
		f, box := liveForge(t, kind, pulls...)
		term := startLive(t, box, 160, 40, liveArgs(f)...)
		term.waitFor("AGE")
		term.press("G")
		for _, s := range [][2]int{{80, 24}, {40, 12}, {20, 9}, {200, 60}, {25, 8}, {120, 30}} {
			term.resize(s[0], s[1])
			// A complete frame has all four corners and the selected row.
			term.waitUntil(fmt.Sprintf("complete frame at %dx%d", s[0], s[1]), func(screen string) bool {
				lines := strings.Split(screen, "\n")
				if len(lines) != s[1] || !strings.Contains(screen, "▌") {
					return false
				}
				first, last := strings.TrimRight(lines[0], " "), strings.TrimRight(lines[len(lines)-1], " ")
				return strings.HasPrefix(first, "╭") && strings.HasSuffix(first, "╮") && len([]rune(first)) == s[0] &&
					strings.HasPrefix(last, "╰") && strings.HasSuffix(last, "╯") && len([]rune(last)) == s[0]
			})
		}
		// Too small to show anything useful, but it must survive.
		for _, s := range [][2]int{{1, 1}, {5, 2}, {19, 3}, {500, 1}} {
			term.resize(s[0], s[1])
			time.Sleep(50 * time.Millisecond)
		}
		term.resize(120, 30)
		term.waitFor("quit")
		term.press("q")
		term.waitExit(0)
	})
}

// A frame for the old size can still arrive after the window has changed. When
// it scrolls, it must not leave a scroll region of the old height behind.
func TestLiveResizeWhileScrolling(t *testing.T) {
	t.Parallel()
	f, box := liveForge(t, "forgejo", numbered(60)...)
	term := startLive(t, box, 100, 24, liveArgs(f)...)
	term.waitFor("Change 27")
	want, since := "", time.Now()
	term.waitUntil("finished first frame", func(screen string) bool {
		if screen != want {
			want, since = screen, time.Now()
		}
		return time.Since(since) > 500*time.Millisecond
	})
	for round := range 10 {
		term.resize(100, 14)
		term.press("g" + strings.Repeat("j", 12))
		term.waitFor("Selected: acorn/alpha #21 ")
		term.mu.Lock() // a busy terminal: the next frame arrives late
		term.press("j")
		time.Sleep(60 * time.Millisecond)
		term.screen.Resize(100, 24)
		err := pty.Setsize(term.pty, size(100, 24))
		term.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		term.waitFor("Selected: acorn/alpha #49 ")
		term.press("g")
		term.waitUntil(fmt.Sprintf("the same board as before in round %d", round), func(screen string) bool { return screen == want })
	}
	term.press("q")
	term.waitExit(0)
}

func TestLiveRefresh(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		f, box := liveForge(t, kind, numbered(3)...)
		term := startLive(t, box, 120, 20, liveArgs(f)...)
		term.waitFor("3 open")
		term.press("j")
		term.waitFor("Selected: acorn/alpha #2 ")
		if sounds := box.log(t, "sound"); len(sounds) != 0 {
			t.Errorf("sound for pull requests that were already there: %q", sounds)
		}

		f.change(func() {
			f.repos[0].pulls = append(f.repos[0].pulls, &pull{number: 9, title: "Fresh work", author: "ann"})
		})
		term.press("r")
		term.waitFor("Fresh work")
		term.waitFor("Selected: acorn/alpha #2 ") // the selection stays
		eventually(t, "the chime", func() bool { return len(box.log(t, "sound")) == 1 })

		f.change(func() { f.repos[0].pulls[1].merged = true })
		term.press("r")
		term.waitUntil("board without #2", func(s string) bool { return strings.Contains(s, "3 open") && !strings.Contains(s, "Change 2") })
		term.waitFor("Selected: acorn/alpha #1 ")

		f.change(func() { f.repos[0].pulls = nil })
		term.press("r")
		term.waitFor("No open pull requests.")
		term.press("jkGgo") // nothing is selected now
		term.press("q")
		term.waitExit(0)
		if sounds := box.log(t, "sound"); len(sounds) != 1 {
			t.Errorf("sounds %q, want one", sounds)
		}
		if kind == "github" && f.notModified == 0 {
			t.Error("unchanged answers were downloaded again")
		}
	})
}

func TestLiveRefreshesByItself(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		f, box := liveForge(t, kind, numbered(1)...)
		term := startLive(t, box, 120, 20, kind, "--repo", "acorn/alpha", "--interval", "100ms", "--no-sound")
		term.waitFor("Change 1")
		f.change(func() {
			f.repos[0].pulls = append(f.repos[0].pulls, &pull{number: 2, title: "Fresh work", author: "ann"})
		})
		term.waitFor("Fresh work")
		term.press("q")
		term.waitExit(0)
		if sounds := box.log(t, "sound"); len(sounds) != 0 {
			t.Errorf("sound in spite of --no-sound: %q", sounds)
		}
	})
}

func TestLiveOutageKeepsRows(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		f, box := liveForge(t, kind, numbered(2)...)
		term := startLive(t, box, 120, 20, liveArgs(f)...)
		term.waitFor("Change 2")
		f.change(func() {
			f.hook = func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(500); return true }
		})
		term.press("r")
		term.waitFor("⚠ 1 error")
		screen := term.text()
		if strings.Count(screen, "! stale") != 3 || !strings.Contains(screen, "Change 1") || !strings.Contains(screen, "Change 2") {
			t.Errorf("rows of the failed repository:\n%s", screen)
		}
		f.change(func() { f.hook = nil })
		term.press("r")
		term.waitUntil("recovery", func(s string) bool {
			return !strings.Contains(s, "stale") && !strings.Contains(s, "⚠") && strings.Contains(s, "Change 1")
		})
		term.press("q")
		term.waitExit(0)
		if sounds := box.log(t, "sound"); len(sounds) != 0 {
			t.Errorf("sound after the outage: %q", sounds)
		}
	})
}

func TestLiveOpensOnlyPagesOfTheForge(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		f, box := liveForge(t, kind, numbered(4)...)
		f.change(func() {
			pulls := f.repos[0].pulls
			pulls[1].url = "http://evil.test/acorn/alpha/pull/2"
			pulls[2].url = "javascript:alert(1)"
			pulls[3].url = f.server.URL + "\\@evil.test/"
			for index, p := range pulls {
				p.updated = fmt.Sprintf("2026-12-%02dT10:00:00Z", 20-index)
			}
		})
		box.env = append(box.env, "GH_TOKEN="+token, "GITHUB_TOKEN="+token, "FORGEJO_TOKEN="+token)
		term := startLive(t, box, 140, 20, liveArgs(f)...)
		term.waitFor("Selected: acorn/alpha #1 ")
		for _, key := range []string{"o", "\r"} {
			before := len(box.log(t, "browser"))
			term.press(key)
			eventually(t, "the browser", func() bool { return len(box.log(t, "browser")) == before+1 })
		}
		for number := 2; number <= 4; number++ {
			term.press("j")
			term.waitFor(fmt.Sprintf("Selected: acorn/alpha #%d ", number))
			term.press("o")
			term.waitFor("Open failed: refusing to open")
		}
		term.press("q")
		term.waitExit(0)
		want := f.server.URL + "/acorn/alpha/pull/1 " // no token after the address
		if opened := box.log(t, "browser"); !slices.Equal(opened, []string{want, want}) {
			t.Errorf("opened %q, want %q twice", opened, want)
		}
	})
}

// colored finds a foreground or background color.
var colored = regexp.MustCompile(`\x1b\[[0-9;:]*[34]8[;:][25]`)

func TestLiveColors(t *testing.T) {
	for name, test := range map[string]struct {
		env, args []string
		want      bool
	}{
		"default":    {nil, nil, true},
		"--no-color": {nil, []string{"--no-color"}, false},
		"NO_COLOR":   {[]string{"NO_COLOR=1"}, nil, false},
		"TERM=dumb":  {[]string{"TERM=dumb"}, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, box := liveForge(t, "forgejo", numbered(2)...)
			box.env = append(box.env, test.env...)
			term := startLive(t, box, 120, 20, liveArgs(f, test.args...)...)
			term.waitFor("Change 1")
			term.press("q")
			term.waitExit(0)
			if got := colored.MatchString(term.output()); got != test.want {
				t.Errorf("colors %v, want %v", got, test.want)
			}
		})
	}
}

func TestLiveMissingDesktopTools(t *testing.T) {
	t.Parallel()
	f, box := liveForge(t, "forgejo", numbered(1)...)
	box.env = append(box.env, "PATH=/nonexistent")
	term := startLive(t, box, 120, 20, liveArgs(f)...)
	term.waitFor("Selected: acorn/alpha #1 ")
	term.press("o")
	term.waitFor("Open failed:")
	f.change(func() { f.repos[0].pulls = numbered(2) })
	term.press("r")
	term.waitFor("Sound failed: no audio player found")
	term.press("q")
	term.waitExit(0)
}

func TestSnapshotFitsTheTerminal(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		for name, env := range map[string]string{"colored": "", "monochrome": "NO_COLOR=1", "dumb": "TERM=dumb"} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				_, box := liveForge(t, kind, numbered(2)...)
				box.env = append(box.env, env)
				term := startLive(t, box, 70, 20, kind, "--once", "--repo", "acorn/alpha")
				term.waitExit(0)
				top, _, _ := strings.Cut(term.text(), "\n")
				if !strings.HasPrefix(top, "╭") || !strings.HasSuffix(top, "╮") || len([]rune(top)) != 70 {
					t.Errorf("the snapshot does not fill 70 columns:\n%s", term.text())
				}
				if got := colored.MatchString(term.output()); got != (env == "") {
					t.Errorf("colors %v with %q", got, env)
				}
			})
		}
	})
}

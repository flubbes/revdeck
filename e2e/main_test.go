// Package e2e tests the finished revdeck program from the outside: it starts
// the binary and lets it talk to a simulated GitHub or Forgejo. Nothing here
// uses Revdeck's own Go code, so the suite can test any build of the program:
//
//	REVDECK_BIN=/path/to/revdeck go test ./e2e
package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const token = "synthetic-token"

var binary string

func TestMain(m *testing.M) { os.Exit(runTests(m)) }

func runTests(m *testing.M) int {
	if given := os.Getenv("REVDECK_BIN"); given != "" {
		path, err := filepath.Abs(given)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		binary = path
		return m.Run()
	}
	dir, err := os.MkdirTemp("", "revdeck-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	binary = filepath.Join(dir, "revdeck")
	args := []string{"build", "-o", binary}
	if raceEnabled {
		args = append(args, "-race")
	}
	build := exec.Command("go", append(args, "../cmd/revdeck")...)
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build revdeck:", err)
		return 1
	}
	return m.Run()
}

// sandbox is the environment of one program run: an empty home and only fake
// desktop tools, which log their arguments and any token they can see.
type sandbox struct {
	dir   string
	env   []string
	forge *forge
}

// ready hands everything the test prepared over to the forge's goroutines.
func (s sandbox) ready() {
	if s.forge != nil {
		s.forge.change(func() {})
	}
}

func newSandbox(t *testing.T, f *forge, extra ...string) sandbox {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, log := range map[string]string{"open": "browser", "xdg-open": "browser", "afplay": "sound", "paplay": "sound"} {
		script := fmt.Sprintf("#!/bin/sh\necho \"$* $FORGEJO_TOKEN$GH_TOKEN$GITHUB_TOKEN\" >> '%s'\n", filepath.Join(dir, log))
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{"HOME=" + dir, "PATH=" + bin, "TZ=UTC", "TERM=xterm-256color", "COLORTERM=truecolor", "GORACE=atexit_sleep_ms=0"}
	if f != nil {
		prefix := strings.ToUpper(f.kind)
		env = append(env, prefix+"_URL="+f.server.URL, prefix+"_TOKEN="+token)
	}
	return sandbox{dir: dir, env: append(env, extra...), forge: f}
}

// log returns the lines a fake desktop tool has written so far.
func (s sandbox) log(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

type output struct {
	code           int
	stdout, stderr string
	took           time.Duration
}

// run executes the program once without a terminal.
func run(t *testing.T, box sandbox, args ...string) output {
	t.Helper()
	box.ready()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = box.env
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("revdeck %v did not finish", args)
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	result := output{code: cmd.ProcessState.ExitCode(), stdout: stdout.String(), stderr: stderr.String(), took: time.Since(start)}
	if strings.Contains(result.stdout+result.stderr, token) {
		t.Errorf("the token leaked into the output: %+v", result)
	}
	if strings.Contains(result.stderr, "panic:") || strings.Contains(result.stderr, "DATA RACE") {
		t.Errorf("revdeck crashed: %s", result.stderr)
	}
	return result
}

type snapshot struct {
	Scope string `json:"scope"`
	Items []struct {
		Repository string   `json:"repository"`
		Number     int      `json:"number"`
		Title      string   `json:"title"`
		Author     string   `json:"author"`
		State      string   `json:"state"`
		Draft      bool     `json:"draft"`
		Mergeable  *bool    `json:"mergeable"`
		Additions  int      `json:"additions"`
		Deletions  int      `json:"deletions"`
		Files      int      `json:"changed_files"`
		Commits    int      `json:"commits"`
		Assignees  []string `json:"assignees"`
		Reviewers  []string `json:"reviewers"`
		Approvers  []string `json:"approvers"`
		Stale      bool     `json:"stale_approval"`
		Changes    bool     `json:"changes_requested"`
	} `json:"items"`
	Errors []struct {
		Repository string `json:"repository"`
		Error      string `json:"error"`
	} `json:"errors"`
}

func (s snapshot) numbers() []int {
	numbers := []int{}
	for _, item := range s.Items {
		numbers = append(numbers, item.Number)
	}
	return numbers
}

// runJSON runs the program with --json against the forge and decodes the board.
func runJSON(t *testing.T, f *forge, args ...string) (snapshot, output) {
	t.Helper()
	result := run(t, newSandbox(t, f), append([]string{f.kind, "--json"}, args...)...)
	var board snapshot
	if result.stdout != "" || result.code == 0 {
		if err := json.Unmarshal([]byte(result.stdout), &board); err != nil {
			t.Fatalf("stdout is not JSON: %v\n%+v", err, result)
		}
	}
	return board, result
}

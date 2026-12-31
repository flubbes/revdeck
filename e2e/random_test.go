package e2e

import (
	"bytes"
	"encoding/json"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
)

// randomTime is how long each random test runs. CI sets it higher.
func randomTime(t *testing.T) time.Duration {
	value := os.Getenv("REVDECK_RANDOM_TIME")
	if value == "" {
		return 2 * time.Second
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		t.Fatal(err)
	}
	return duration
}

// newRandom logs its seed; REVDECK_RANDOM_SEED repeats the inputs of a failure.
func newRandom(t *testing.T) *rand.Rand {
	seed := rand.Uint64()
	if value := os.Getenv("REVDECK_RANDOM_SEED"); value != "" {
		given, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		seed = given
	}
	t.Logf("repeat with REVDECK_RANDOM_SEED=%d", seed)
	return rand.New(rand.NewPCG(seed, 0))
}

func pick[T any](random *rand.Rand, values []T) T { return values[random.IntN(len(values))] }

var oddText = []string{
	"", " ", "\x1b[2J", "\x1b]0;owned\x07", "\x9b31m", "\r\n", "\t", "\x00", "\x7f", "\u202e", "\u200b", "\ufeff", "\u0301\u0301\u0301",
	"日本語", "👩‍👩‍👧", "🇩🇪", "ｗｉｄｅ", "a/b#1", "../..", "%2f%00", "%s%d", strings.Repeat("long ", 400), "ß", "ﷺ", "\u2028", "│╭╯",
}

func randomText(random *rand.Rand) string {
	var text strings.Builder
	for range random.IntN(5) {
		text.WriteString(pick(random, oddText))
		text.WriteString(pick(random, []string{"fix", " ", "x"}))
	}
	return text.String()
}

func randomPulls(random *rand.Rand) []*pull {
	list := numbered(random.IntN(60))
	for _, p := range list {
		p.title, p.author = randomText(random), randomText(random)
		p.draft, p.conflict = random.IntN(4) == 0, random.IntN(4) == 0
		p.additions, p.deletions, p.commits = random.IntN(100000), random.IntN(100000), random.IntN(300)
		if random.IntN(3) == 0 {
			p.assignees = []string{randomText(random), "bob"}
		}
		for range random.IntN(4) {
			p.reviews = append(p.reviews, review{user: pick(random, []string{"bob", "cat", "", randomText(random)}),
				state: pick(random, []string{"APPROVED", "CHANGES_REQUESTED", "COMMENTED", "DISMISSED", "PENDING", "NEW_STATE"}), commit: pick(random, []string{"old", "x"})})
		}
	}
	return list
}

// damage changes one part of a valid JSON answer, or its bytes.
func damage(random *rand.Rand, body []byte) []byte {
	if len(body) == 0 || random.IntN(4) == 0 {
		body = bytes.Clone(body)
		for range 1 + random.IntN(3) {
			if len(body) > 0 {
				body[random.IntN(len(body))] = byte(random.IntN(256))
			}
		}
		return body[:random.IntN(len(body)+1)]
	}
	var value any
	if json.Unmarshal(body, &value) != nil {
		return body
	}
	value = damageValue(random, value)
	damaged, err := json.Marshal(value)
	if err != nil {
		return body
	}
	return damaged
}

func damageValue(random *rand.Rand, value any) any {
	if random.IntN(5) > 0 {
		switch inner := value.(type) {
		case object:
			if len(inner) > 0 {
				key := pick(random, slices.Sorted(maps.Keys(inner)))
				if random.IntN(4) == 0 {
					delete(inner, key)
				} else {
					inner[key] = damageValue(random, inner[key])
				}
				return inner
			}
		case []any:
			if len(inner) > 0 {
				index := random.IntN(len(inner))
				inner[index] = damageValue(random, inner[index])
				return inner
			}
		}
	}
	return pick(random, []any{
		nil, true, -1, 0, 1.5, 1e300, json.Number("99999999999999999999"), "", randomText(random), []any{}, []any{nil}, object{},
		"0001-01-01T00:00:00Z", "9999-12-31T23:59:59Z", "not a date", object{"login": randomText(random)}, []any{[]any{[]any{}}},
	})
}

// damagedAnswer sends the forge's own answer with some damage.
func damagedAnswer(random *rand.Rand, f *forge, w http.ResponseWriter, r *http.Request, path string) {
	recorder := httptest.NewRecorder()
	r.Header.Del("If-None-Match")
	f.route(recorder, r, path)
	for key, values := range recorder.Header() {
		if key != "Etag" {
			w.Header()[key] = values
		}
	}
	if random.IntN(8) == 0 {
		w.WriteHeader(pick(random, []int{200, 204, 301, 304, 400, 401, 403, 404, 418, 429, 500, 599}))
	}
	_, _ = w.Write(damage(random, recorder.Body.Bytes()))
}

// Random damage must end in a readable board or an error, never in a crash.
func TestRandomAnswers(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		random := newRandom(t)
		prefix := map[string]string{"github": "/api/v3", "forgejo": "/api/v1"}[kind]
		rounds := 0
		for end := time.Now().Add(randomTime(t)); time.Now().Before(end) && !t.Failed(); rounds++ {
			pulls := randomPulls(random)
			f := newForge(t, kind, &repo{name: "acorn/alpha", pulls: pulls[:min(len(pulls), 6)]})
			target := random.IntN(8)
			f.damaged = true
			seen := 0
			var last string
			f.hook = func(w http.ResponseWriter, r *http.Request) bool {
				f.mu.Lock()
				defer f.mu.Unlock()
				seen++
				if seen <= target {
					return false
				}
				answer := httptest.NewRecorder()
				damagedAnswer(random, f, answer, r, strings.TrimPrefix(r.URL.EscapedPath(), prefix))
				last = answer.Body.String()
				for key, values := range answer.Header() {
					w.Header()[key] = values
				}
				w.WriteHeader(answer.Code)
				_, _ = w.Write(answer.Body.Bytes())
				return true
			}
			mode := pick(random, []string{"--json", "--once"})
			result := run(t, newSandbox(t, f), kind, mode, "--org", "acorn")
			if result.code != 0 && (result.code != 1 || result.stderr == "") {
				t.Errorf("exit %d without an explanation", result.code)
			}
			for _, output := range []string{result.stdout, result.stderr} {
				if strings.ContainsFunc(output, func(c rune) bool { return c != '\n' && (unicode.IsControl(c) || unicode.Is(unicode.Cf, c)) }) && (mode == "--once" || output == result.stderr) {
					t.Errorf("control characters in the output: %q", output)
				}
			}
			if mode == "--json" && result.stdout != "" && !json.Valid([]byte(result.stdout)) {
				t.Errorf("invalid JSON: %s", result.stdout)
			}
			if t.Failed() {
				t.Logf("round %d, %s, last damaged answer: %.2000q\n%+v", rounds, mode, last, result)
			}
			f.server.Close()
		}
		t.Logf("%d rounds", rounds)
	})
}

// Random keys, sizes and answers must leave a live view that still works.
func TestRandomLiveSession(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		random := newRandom(t)
		// The server uses its own source because its requests run at the same time.
		answers := rand.New(rand.NewPCG(random.Uint64(), 0))
		prefix := map[string]string{"github": "/api/v3", "forgejo": "/api/v1"}[kind]
		f, box := liveForge(t, kind, numbered(5)...)
		f.damaged = true
		term := startLive(t, box, 100, 24, kind, "--repo", "acorn/alpha", "--interval", "50ms")
		term.waitFor("Change 1")
		broken := func(w http.ResponseWriter, r *http.Request) bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			if answers.IntN(6) > 0 {
				return false
			}
			damagedAnswer(answers, f, w, r, strings.TrimPrefix(r.URL.EscapedPath(), prefix))
			return true
		}
		keys := []string{"j", "k", "g", "G", "o", "r", "\r", "\x1b", "\x1b[A", "\x1b[B", "\x1b[5~", "\x1b[6~", "\x1b[H", "\x1b[F", "\x1b[200~paste\x1b[201~",
			"\x1b[M !!", "\x1b[<0;5;5M", "\x1b[I", "\x1b[O", "\x00", "\x1a", "\x1c", "\t", "ü", "日", "\xff\xfe", "\x1b[999999999;1R", "\x1bO", "\x1b["}
		// recovers repairs the forge and waits until every key so far was handled.
		recovers := func() {
			t.Helper()
			f.change(func() { f.hook, f.repos[0].pulls = nil, numbered(7) })
			term.resize(100, 24)
			term.waitUntil("healthy board", func(screen string) bool {
				lines := strings.Split(screen, "\n")
				return strings.Contains(lines[0], "7 open") && strings.Contains(screen, "Change 7") && !strings.Contains(screen, "stale") &&
					!strings.Contains(screen, "⚠") && strings.Contains(screen, "▌") && strings.HasSuffix(strings.TrimRight(lines[len(lines)-1], " "), "╯")
			})
			term.press("\x1b[201~") // ends an open paste
			time.Sleep(200 * time.Millisecond)
			term.press("G")
			term.waitFor("Selected: acorn/alpha #1 ")
			term.press("g")
			term.waitFor("Selected: acorn/alpha #7 ")
		}
		steps := 0
		for end := time.Now().Add(randomTime(t)); time.Now().Before(end); steps++ {
			switch random.IntN(5) {
			case 0:
				term.resize(1+random.IntN(220), 1+random.IntN(70))
			case 1:
				pulls := randomPulls(random)
				f.change(func() { f.repos[0].pulls = pulls })
			case 2:
				f.change(func() { f.hook = broken })
			case 3:
				f.change(func() { f.hook = nil })
			default:
				for range random.IntN(20) {
					term.press(pick(random, keys))
				}
			}
			time.Sleep(time.Duration(random.IntN(20)) * time.Millisecond)
			select {
			case <-term.done:
				t.Fatalf("revdeck exited after %d steps:\n%s", steps, last(term.output(), 3000))
			default:
			}
			if steps%100 == 99 {
				recovers()
			}
		}
		recovers()
		term.press("q")
		term.waitExit(0)
		t.Logf("%d steps", steps)
	})
}

func last(text string, count int) string { return text[max(0, len(text)-count):] }

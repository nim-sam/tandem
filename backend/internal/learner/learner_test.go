package learner

import (
	"math"
	"path/filepath"
	"testing"
)

// Same fixtures as ml-agent/tests/test_ranker.py, so both implementations are
// held to the same behaviour.
var (
	prior = Vector{"duration": -3.0, "transfers": -1.5, "walk": 0.6, "nature": 0.5}
	fast  = Vector{"duration": 0.40, "transfers": 0.0, "walk": 0.2, "nature": 0.0} // 24 min, direct
	green = Vector{"duration": 0.55, "transfers": 0.0, "walk": 0.9, "nature": 0.7} // 33 min walk through a park
)

func TestColdStartEqualsPrior(t *testing.T) {
	l, _ := Open("")
	scores := l.Rank("u", prior, []Vector{fast, green})
	if want := dot(prior, fast); math.Abs(scores[0]-want) > 1e-9 {
		t.Fatalf("cold-start score = %v, want %v", scores[0], want)
	}
	if n := l.FeedbackCount("u"); n != 0 {
		t.Fatalf("feedback count = %d, want 0", n)
	}
}

func TestLearnsFromChoicesAndIsPerUser(t *testing.T) {
	l, _ := Open("")
	p := Vector{"duration": -3.0, "transfers": -1.5, "walk": 0, "nature": 0} // settings alone prefer the fast route
	if s := l.Rank("u", p, []Vector{fast, green}); s[0] <= s[1] {
		t.Fatalf("before learning, fast should win: %v", s)
	}
	for range 3 {
		if _, err := l.Learn("u", p, green, []Vector{fast}); err != nil {
			t.Fatal(err)
		}
	}
	if s := l.Rank("u", p, []Vector{fast, green}); s[1] <= s[0] {
		t.Fatalf("after learning, green should win: %v", s)
	}
	if l.Delta("u")["nature"] <= 0 {
		t.Fatalf("nature delta should be positive: %v", l.Delta("u"))
	}
	if s := l.Rank("someone-else", p, []Vector{fast, green}); s[0] <= s[1] {
		t.Fatalf("another user should be unaffected: %v", s)
	}
}

func TestPersistsToDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.json")
	l, _ := Open(path)
	if _, err := l.Learn("u", prior, green, []Vector{fast}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := reloaded.FeedbackCount("u"); n != 1 {
		t.Fatalf("feedback count after reload = %d, want 1", n)
	}
	if len(reloaded.Delta("u")) == 0 {
		t.Fatal("delta lost on reload")
	}
}

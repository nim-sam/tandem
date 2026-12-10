// Package learner is the in-process twin of the ML agent's preference learner
// (ml-agent/agent/ranker.py). The Android build uses it so the phone needs no
// Python service; on a laptop the backend talks to the agent over HTTP.
//
// Both implementations must stay in step: same constants, same update rule.
//
//	score(route) = (prior + delta_user) . features(route)
//
// Each time a user picks route c over alternatives r1..rn, one step of
// pairwise logistic regression is taken on every pair (c, r):
//
//	p      = sigmoid(w . (x_c - x_r))
//	delta += lr * (1 - p) * (x_c - x_r)
//
// followed by a small decay of delta toward zero, so stale habits fade and the
// user's explicit settings stay the anchor.
package learner

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"sync"
)

// Vector maps a feature name to its value.
type Vector = map[string]float64

const (
	LearningRate = 0.6
	Decay        = 0.02 // fraction of delta forgotten per feedback event
	MaxDelta     = 4.0  // cap so a few taps can't override e.g. the elevator requirement (-6)
)

type userState struct {
	Delta Vector `json:"delta"`
	Count int    `json:"count"`
}

// Learner holds per-user weight corrections, persisted to a JSON file in the
// same format as the Python agent's weights.json.
type Learner struct {
	path  string // "" keeps everything in memory
	mu    sync.Mutex
	users map[string]*userState
}

// Open loads the learner state from path, starting empty if it does not exist.
func Open(path string) (*Learner, error) {
	l := &Learner{path: path, users: map[string]*userState{}}
	if path == "" {
		return l, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &l.users); err != nil {
		return nil, err
	}
	return l, nil
}

// Delta returns the learned correction for a user (a copy).
func (l *Learner) Delta(userID string) Vector {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := Vector{}
	if s := l.users[userID]; s != nil {
		maps.Copy(out, s.Delta)
	}
	return out
}

// FeedbackCount is the number of choices learned from for a user.
func (l *Learner) FeedbackCount(userID string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s := l.users[userID]; s != nil {
		return s.Count
	}
	return 0
}

// Weights is prior + the user's learned delta.
func (l *Learner) Weights(userID string, prior Vector) Vector {
	return add(prior, l.Delta(userID))
}

// Rank scores each candidate with the user's weights. Higher is better.
func (l *Learner) Rank(userID string, prior Vector, candidates []Vector) []float64 {
	w := l.Weights(userID, prior)
	scores := make([]float64, len(candidates))
	for i, x := range candidates {
		scores[i] = dot(w, x)
	}
	return scores
}

// Learn records that the user picked chosen over every route in rejected and
// returns the updated delta.
func (l *Learner) Learn(userID string, prior, chosen Vector, rejected []Vector) (Vector, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.users[userID]
	if s == nil {
		s = &userState{Delta: Vector{}}
		l.users[userID] = s
	}
	for _, other := range rejected {
		diff := Vector{}
		for k := range union(chosen, other) {
			diff[k] = chosen[k] - other[k]
		}
		w := add(prior, s.Delta)
		step := LearningRate * (1 - sigmoid(dot(w, diff)))
		for k, d := range diff {
			if d != 0 {
				s.Delta[k] += step * d
			}
		}
	}
	for k, v := range s.Delta {
		s.Delta[k] = math.Max(-MaxDelta, math.Min(MaxDelta, v*(1-Decay)))
	}
	s.Count++
	return maps.Clone(s.Delta), l.save()
}

// Reset forgets everything learned for a user.
func (l *Learner) Reset(userID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.users, userID)
	return l.save()
}

// save writes the state; the caller holds l.mu.
func (l *Learner) save() error {
	if l.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(l.users, "", " ")
	if err != nil {
		return err
	}
	tmp := l.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, l.path)
}

func dot(w, x Vector) float64 {
	var s float64
	for k, v := range x {
		s += w[k] * v
	}
	return s
}

func add(a, b Vector) Vector {
	out := Vector{}
	for k := range union(a, b) {
		out[k] = a[k] + b[k]
	}
	return out
}

func union(a, b Vector) map[string]struct{} {
	keys := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		keys[k] = struct{}{}
	}
	for k := range b {
		keys[k] = struct{}{}
	}
	return keys
}

func sigmoid(z float64) float64 {
	if z >= 0 {
		return 1 / (1 + math.Exp(-z))
	}
	e := math.Exp(z)
	return e / (1 + e)
}

package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Window is the size the window had when it was last closed.
type Window struct {
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	X         int  `json:"x"`
	Y         int  `json:"y"`
	Placed    bool `json:"placed"` // X and Y are known (never on Wayland)
	Maximised bool `json:"maximised"`
}

// Settings is settings.json: the window, and what the user interface
// remembers (view, sort order, dismissed notes).
type Settings struct {
	mu   sync.Mutex
	file string

	Window Window                     `json:"window"`
	UI     map[string]json.RawMessage `json:"ui"`
}

// The default and the smallest window.
const (
	DefaultWidth, DefaultHeight = 1290, 760
	MinWidth, MinHeight         = 900, 560
)

// LoadSettings reads file. A missing or broken one gives the defaults:
// nothing in it is worth refusing to start.
func LoadSettings(file string) *Settings {
	s := &Settings{file: file}
	if b, err := os.ReadFile(file); err == nil && json.Unmarshal(b, s) != nil {
		s.Window, s.UI = Window{}, nil
	}
	if s.UI == nil {
		s.UI = map[string]json.RawMessage{}
	}
	w := &s.Window
	if w.Width == 0 || w.Height == 0 {
		w.Width, w.Height = DefaultWidth, DefaultHeight
	}
	w.Width, w.Height = max(w.Width, MinWidth), max(w.Height, MinHeight)
	return s
}

// Update changes the settings with fn and saves them.
func (s *Settings) Update(fn func(*Settings)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.file), 0o755); err != nil {
		return err
	}
	tmp := s.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.file)
}

// ui returns what the user interface stored, as JSON.
func (s *Settings) ui() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return json.Marshal(s.UI)
}

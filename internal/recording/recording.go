// Package recording writes and replays terminal sessions in the asciicast v2
// format, which asciinema can also play.
//
// Only what the device sends is recorded. Commands show up because devices
// echo them, while passwords typed at hidden prompts stay out of the file.
package recording

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
	"unicode/utf8"
)

type header struct {
	Version   int    `json:"version"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Timestamp int64  `json:"timestamp"`
	Title     string `json:"title,omitempty"`
}

// Recorder writes one session. It is safe for concurrent use.
type Recorder struct {
	mu      sync.Mutex
	f       *os.File
	start   time.Time
	partial []byte // an incomplete UTF-8 character at the end of the last write
}

// Create starts a new recording. It never overwrites an existing file.
func Create(path, title string, width, height int) (*Recorder, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	r := &Recorder{f: f, start: time.Now()}
	if err := r.line(header{2, width, height, r.start.Unix(), title}); err != nil {
		f.Close()
		return nil, err
	}
	return r, nil
}

// Write records device output.
func (r *Recorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data := append(r.partial, p...)
	cut := completeUTF8(data)
	r.partial = append([]byte(nil), data[cut:]...)
	if cut > 0 {
		if err := r.event("o", string(data[:cut])); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// Resize records a change of terminal size.
func (r *Recorder) Resize(width, height int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.event("r", fmt.Sprintf("%dx%d", width, height))
}

// Close finishes the recording and flushes it to disk.
func (r *Recorder) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var err error
	if len(r.partial) > 0 {
		err = r.event("o", string(r.partial))
		r.partial = nil
	}
	if e := r.f.Sync(); err == nil {
		err = e
	}
	if e := r.f.Close(); err == nil {
		err = e
	}
	return err
}

func (r *Recorder) event(kind, data string) error {
	return r.line([]any{time.Since(r.start).Seconds(), kind, data})
}

func (r *Recorder) line(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = r.f.Write(append(b, '\n'))
	return err
}

// completeUTF8 returns the length of p without a character cut off at its end.
func completeUTF8(p []byte) int {
	for i := 1; i < utf8.UTFMax && i <= len(p); i++ {
		if b := p[len(p)-i]; utf8.RuneStart(b) {
			if !utf8.FullRune(p[len(p)-i:]) {
				return len(p) - i
			}
			break
		}
	}
	return len(p)
}

// Replay plays a recording to w. Pauses are cut to maxPause; zero skips them.
func Replay(in io.Reader, w io.Writer, maxPause time.Duration) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(nil, 16<<20)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return err
		}
		return fmt.Errorf("the recording is empty")
	}
	var h header
	if err := json.Unmarshal(sc.Bytes(), &h); err != nil || h.Version != 2 {
		return fmt.Errorf("not an asciicast v2 recording")
	}
	last := 0.0
	for sc.Scan() {
		var at float64
		var kind, data string
		if err := json.Unmarshal(sc.Bytes(), &[]any{&at, &kind, &data}); err != nil {
			return fmt.Errorf("damaged recording: %w", err)
		}
		time.Sleep(min(time.Duration((at-last)*float64(time.Second)), maxPause))
		last = at
		if kind == "o" {
			if _, err := io.WriteString(w, data); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

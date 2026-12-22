package dashboard

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// A recording is played whole in the browser, so its size is limited there.
const maxPlayed = 50 << 20

// recording sends one finished session's recording. Watching is logged, because
// a recording can show sensitive device settings.
func (s *Server) recording(r *http.Request, user string) (any, error) {
	name := r.PathValue("name")
	// Only names the database knows are opened, never a path from the web.
	past, err := s.db.PastSession(r.Context(), name)
	if err != nil {
		return nil, err
	}
	if past == nil {
		return nil, notFound
	}
	f, err := os.OpenInRoot(s.cfg.RecordingsDir, past.Recording)
	if os.IsNotExist(err) {
		return nil, failure{http.StatusNotFound, "The recording file is missing."}
	}
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && info.Size() > s.maxPlayed {
		err = failure{http.StatusRequestEntityTooLarge, fmt.Sprintf("This recording is too long to play here. Use the replay command with %s.", past.Recording)}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	s.log.Info("recording watched", "recording", past.Recording, "user", past.User, "device", past.Device, "by", user)
	return f, nil
}

// sendFile answers with a recording.
func sendFile(w http.ResponseWriter, f io.ReadCloser) {
	defer f.Close()
	// Longer than other answers, which are small.
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Minute))
	w.Header().Set("Content-Type", "application/x-asciicast")
	io.Copy(w, f)
}

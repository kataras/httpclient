package httpclient

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordingLogger struct {
	mu    sync.Mutex
	lines []string
}

func (l *recordingLogger) Debugf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(args) == 1 {
		if s, ok := args[0].(string); ok {
			l.lines = append(l.lines, s)
		}
	}
}

func (l *recordingLogger) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// TestDebugDoesNotReadAnEventStream: the debug handler used to dump the whole
// response body before Do returned. An event stream has no end to wait for,
// so Do blocked until the server closed it and the caller never saw an event
// as it arrived.
func TestDebugDoesNotReadAnEventStream(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: first\n\n"))
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
		_, _ = w.Write([]byte("data: last\n\n"))
	}))
	defer srv.Close()
	defer close(release)

	logger := new(recordingLogger)
	c := New(BaseURL(srv.URL), Debug(logger))

	type result struct {
		resp *http.Response
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := c.Do(defaultCtx, http.MethodGet, "/events", nil)
		done <- result{resp, err}
	}()

	var res result
	select {
	case res = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Do did not return while the stream was open: the debug handler is reading the body")
	}
	if res.err != nil {
		t.Fatal(res.err)
	}
	defer res.resp.Body.Close()

	// The body is still the caller's to read, from its first byte.
	line, err := bufio.NewReader(res.resp.Body).ReadString('\n')
	if err != nil || line != "data: first\n" {
		t.Fatalf("first line = %q, err = %v", line, err)
	}

	out := logger.text()
	if !strings.Contains(out, "200 OK") || !strings.Contains(out, "text/event-stream") {
		t.Fatalf("expected the status line and headers in the debug output, got:\n%s", out)
	}
	if strings.Contains(out, "data: first") {
		t.Fatalf("the debug output holds the stream's body:\n%s", out)
	}
}

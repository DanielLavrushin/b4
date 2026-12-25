package ws

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/log"
	"github.com/gorilla/websocket"
)

type lineStream struct {
	name      string
	handler   http.HandlerFunc
	broadcast func(string)
	snapshot  func() []string
}

func lineStreams() []lineStream {
	connections, discovery := log.GetConnectionHub(), log.GetDiscoveryHub()
	return []lineStream{
		{"connections", HandleConnectionsWebSocket, connections.Broadcast, connections.Snapshot},
		{"discovery", HandleDiscoveryWebSocket, discovery.Broadcast, discovery.Snapshot},
	}
}

func TestALineStreamSendsTheRecentLinesThenTheLiveOnesUntilTheClientLeaves(t *testing.T) {
	for _, s := range lineStreams() {
		t.Run(s.name, func(t *testing.T) {
			returned := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(returned)
				s.handler(w, r)
			}))
			defer srv.Close()
			s.broadcast(s.name + " first")
			s.broadcast(s.name + " second")
			want := s.snapshot()

			conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			var got []string
			read := func() {
				t.Helper()
				kind, msg, err := conn.ReadMessage()
				if err != nil || kind != websocket.TextMessage {
					t.Fatalf("frame type %d after %q: %v", kind, got, err)
				}
				got = append(got, string(msg))
			}
			for range want {
				read()
			}
			for _, live := range []string{s.name + " third", s.name + " fourth"} {
				s.broadcast(live)
				want = append(want, live)
				read()
			}
			if !slices.Equal(got, want) {
				t.Errorf("streamed %q, want %q", got, want)
			}

			conn.Close()
			select {
			case <-returned:
			case <-time.After(5 * time.Second):
				t.Fatal("the handler must return when the client leaves")
			}
		})
	}
}

type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func TestALineStreamNamesItselfWhenTheUpgradeFails(t *testing.T) {
	previous := log.Level(log.CurLevel.Load())
	defer log.Init(os.Stderr, previous, true)
	for _, s := range lineStreams() {
		logged := &lockedLog{}
		log.Init(logged, log.LevelInfo, true)
		rec := httptest.NewRecorder()
		s.handler(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: a plain request got %d, want 400", s.name, rec.Code)
		}
		if want := "[ERROR] Failed to upgrade " + s.name + " WebSocket: "; strings.Count(logged.String(), want) != 1 {
			t.Errorf("%s: logged %q, want %q once", s.name, logged.String(), want)
		}
	}
}

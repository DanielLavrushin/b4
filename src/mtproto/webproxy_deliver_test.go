package mtproto

import (
	"bytes"
	"testing"
)

func TestStreamDataSurvivesTheReuseOfTheFrameBuffer(t *testing.T) {
	sess := newTestSession(t, nil)
	st := newWebStream(sess, 1, sess.remote)
	sess.streams[1] = st
	sess.recvCred[1] = webInitialWindow

	frame := make([]byte, 5)
	for _, word := range []string{"first", "again", "third"} {
		copy(frame, word)
		if err := sess.streamData(1, frame); err != nil {
			t.Fatalf("stream data: %v", err)
		}
	}
	clear(frame)

	got := make([]byte, 64)
	n, err := st.Read(got)
	if err != nil || !bytes.Equal(got[:n], []byte("firstagainthird")) {
		t.Fatalf("read = %q, %v; the stream kept the caller's buffer instead of its bytes", got[:n], err)
	}
}

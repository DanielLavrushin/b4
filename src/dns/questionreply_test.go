package dns

import (
	"bytes"
	"testing"
)

func TestOnlyABlockAnswersAMessageWithoutExactlyOneQuestion(t *testing.T) {
	for _, count := range []byte{0, 2} {
		query := BuildQuery("example.com", 0x1234, rrTypeA)
		query[5] = count
		if out := BuildEmptyAnswer(query); out != nil {
			t.Errorf("question count %d: got the empty answer %x, want none", count, out)
		}

		want := bytes.Clone(query)
		want[2], want[3], want[5] = 0x81, 0x83, 1
		if out := BuildBlockResponse(query); !bytes.Equal(out, want) {
			t.Errorf("question count %d: got the block response %x, want %x", count, out, want)
		}
	}
}

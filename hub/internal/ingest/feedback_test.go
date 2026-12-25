package ingest

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/hubwire"
	"github.com/daniellavrushin/b4hub/internal/hubdata"
	"github.com/daniellavrushin/b4hub/internal/score"
	"github.com/daniellavrushin/b4hub/internal/store"
	"github.com/daniellavrushin/b4hub/internal/testkit"
)

func TestAVoteKeepsEveryFieldTheRouterSent(t *testing.T) {
	f := newFixture(t)
	setID, fp := approvedSet(t, f, testkit.Identity(t))
	voter := testkit.Identity(t)
	raw := testkit.Sign(t, voter, hubwire.RecordVote, hubwire.VoteBody{
		SetID: setID, Version: 1, FP: " " + strings.ToUpper(fp) + " ", Kind: hubwire.VoteBroken, Domain: "www.v.example",
		ASNHint: " " + strings.Repeat("я", MaxHintRunes+5), CountryHint: "deu", Engine: " tun ", B4Version: "1.90.0",
	}, f.clock)
	resp := f.post(t, raw, peerB)
	expect(t, resp, http.StatusAccepted, "")

	votes, err := f.store.VotesForFP(context.Background(), fp)
	if err != nil {
		t.Fatal(err)
	}
	want := store.Vote{
		RecordID:        resp.Body["id"].(string),
		SetID:           setID,
		Version:         1,
		FP:              fp,
		KeyHMAC:         hubdata.KeyHMAC(f.svc.Secret, voter.KeyID()),
		Kind:            score.KindManualBroken,
		Weight:          -1,
		ASNObserved:     "64501",
		CountryObserved: "DE",
		ASNHint:         strings.Repeat("я", MaxHintRunes),
		CountryHint:     "DE",
		OriginVerified:  true,
		Domain:          "www.v.example",
		B4Version:       "1.90.0",
		Engine:          "tun",
		Bucket:          score.BucketOf(f.clock),
		ReceivedAt:      f.clock,
		KeyFirstSeen:    f.clock,
	}
	for _, v := range votes {
		if v.KeyHMAC != want.KeyHMAC {
			continue
		}
		want.ID = v.ID
		if !reflect.DeepEqual(v, want) {
			t.Errorf("got  %+v\nwant %+v", v, want)
		}
		return
	}
	t.Fatalf("the vote was not stored: %+v", votes)
}

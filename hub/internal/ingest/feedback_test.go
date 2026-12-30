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

func TestAVoteCountsForASetPublishedWithAnOptionRoutersNoLongerHave(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	shared := f.share(t, testkit.Identity(t), testkit.SampleSet("v", "v.example"), peerA)
	expect(t, shared, http.StatusAccepted, "")
	setID := shared.Body["set_id"].(string)
	v, err := f.store.GetVersion(ctx, setID, 1)
	if err != nil {
		t.Fatal(err)
	}
	router := v.FP
	v.Projection["faking"].(map[string]interface{})["sni_mutation"] = map[string]interface{}{"mode": "full"}
	listed := hubwire.Fingerprint(v.Projection)
	if listed == router {
		t.Fatal("the option does not change the fingerprint, so this test proves nothing")
	}
	if err := f.store.EditVersion(ctx, setID, 1, store.VersionEdit{Title: v.Title, Projection: v.Projection, FP: listed, TargetsKey: v.TargetsKey}, f.clock); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Approve(ctx, setID, 1, f.clock); err != nil {
		t.Fatal(err)
	}
	vote := func(fp string) Response {
		body := hubwire.VoteBody{SetID: setID, Version: 1, FP: fp, Kind: hubwire.VoteWorks}
		return f.post(t, testkit.Sign(t, testkit.Identity(t), hubwire.RecordVote, body, f.clock), peerB)
	}
	expect(t, vote(router), http.StatusAccepted, "")
	expect(t, vote(listed), http.StatusAccepted, "")
	expect(t, vote("deadbeef"), http.StatusBadRequest, CodeFingerprint)
	if votes, err := f.store.VotesForFP(ctx, listed); err != nil || len(votes) != 2 {
		t.Errorf("both votes must count for the listed version, got %+v (%v)", votes, err)
	}
}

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

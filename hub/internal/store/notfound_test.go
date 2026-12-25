package store

import (
	"context"
	"errors"
	"testing"

	"github.com/daniellavrushin/b4/hubwire"
)

func TestAMissingRowIsReportedAsNotFound(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	inTx := func(fn func(q querier) error) func() error {
		return func() error { return st.Update(ctx, func(tx *Tx) error { return fn(tx.tx) }) }
	}
	for name, change := range map[string]func() error{
		"delete set":      func() error { _, err := st.DeleteSet(ctx, "missing"); return err },
		"approve version": func() error { return st.Approve(ctx, "missing", 1, testNow) },
		"withdraw set":    inTx(func(q querier) error { return withdrawSetTx(ctx, q, "missing", "why", testNow) }),
		"reinstate set":   inTx(func(q querier) error { return reinstateSetTx(ctx, q, "missing") }),
		"group status": inTx(func(q querier) error {
			return setGroupStatusTx(ctx, q, "missing", 1, hubwire.SetStatusActive, "", testNow)
		}),
		"mirror status":  func() error { return st.SetMirrorStatus(ctx, 7, MirrorApproved, "", testNow) },
		"delete mirror":  func() error { return st.DeleteMirror(ctx, 7) },
		"unban key":      func() error { return st.UnbanKey(ctx, "missing") },
		"untrust key":    func() error { return st.UntrustKey(ctx, "missing") },
		"report state":   inTx(func(q querier) error { return setReportStateTx(ctx, q, 7, ReportDismissed, "", "", testNow) }),
		"update reason":  func() error { return st.UpdateReasonPreset(ctx, ReasonPreset{ID: 7, Scope: ScopeReject, Text: "spam"}) },
		"move reason":    func() error { return st.MoveReasonPreset(ctx, 7, 1) },
		"delete reason":  func() error { return st.DeleteReasonPreset(ctx, 7) },
		"get set":        func() error { _, _, err := st.GetSet(ctx, "missing"); return err },
		"get version":    func() error { _, err := st.GetVersion(ctx, "missing", 1); return err },
		"latest version": func() error { _, err := st.LatestVersion(ctx, "missing"); return err },
		"find duplicate": func() error { _, err := st.FindDuplicate(ctx, "fp", "targets"); return err },
		"get group":      func() error { _, _, err := st.GetGroup(ctx, "missing"); return err },
		"get mirror":     func() error { _, err := st.GetMirror(ctx, 7); return err },
		"mirror by url":  func() error { _, err := st.MirrorByURL(ctx, "https://missing.example"); return err },
		"get key":        func() error { _, err := st.GetKey(ctx, "missing"); return err },
		"get record":     func() error { _, err := st.GetRecord(ctx, "missing"); return err },
	} {
		if err := change(); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: got %v, want %v", name, err, ErrNotFound)
		}
	}
	if dirty, err := st.Dirty(ctx); err != nil || dirty {
		t.Errorf("a call that found nothing must not ask for a build, got %t %v", dirty, err)
	}
}

func TestADatabaseErrorIsNotReportedAsNotFound(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	st.Close()
	for name, call := range map[string]func() error{
		"delete mirror": func() error { return st.DeleteMirror(ctx, 7) },
		"get mirror":    func() error { _, err := st.GetMirror(ctx, 7); return err },
		"get key":       func() error { _, err := st.GetKey(ctx, "missing"); return err },
		"get version":   func() error { _, err := st.GetVersion(ctx, "missing", 1); return err },
	} {
		if err := call(); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("%s on a closed database: got %v", name, err)
		}
	}
}

func TestACorruptRevocationListIsNeverOverwritten(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	const want = `meta revoked_keys holds "[broken"`
	if err := st.SetMeta(ctx, metaRevokedKeys, "[broken"); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeKey(ctx, "key-a"); err == nil || err.Error() != want {
		t.Errorf("revoke: got %v, want %s", err, want)
	}
	if keys, err := st.RevokedKeys(ctx); keys != nil || err == nil || err.Error() != want {
		t.Errorf("list: got %v %v, want %s", keys, err, want)
	}
	if raw, err := st.Meta(ctx, metaRevokedKeys); err != nil || raw != "[broken" {
		t.Errorf("the stored list changed to %q %v", raw, err)
	}
}

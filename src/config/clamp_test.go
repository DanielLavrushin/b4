package config

import "testing"

func TestValidateKeepsTheStrategyCountsInRange(t *testing.T) {
	for _, c := range []struct {
		name  string
		field func(*SetConfig) *int
		limit int
	}{
		{"grease_count", func(s *SetConfig) *int { return &s.Faking.SNIMutation.GreaseCount }, maxMutationExtensions},
		{"fake_ext_count", func(s *SetConfig) *int { return &s.Faking.SNIMutation.FakeExtCount }, maxMutationExtensions},
		{"seq_overlap_length", func(s *SetConfig) *int { return &s.Fragmentation.SeqOverlapLength }, MaxSeqOverlapLength},
	} {
		for _, v := range []struct{ stored, want int }{
			{-1, 0},
			{-88888888, 0},
			{0, 0},
			{7, 7},
			{c.limit, c.limit},
			{c.limit + 1, c.limit},
			{88888888, c.limit},
		} {
			cfg := NewConfig()
			set := NewSetConfig()
			set.Id, set.Name, set.Enabled = "s", "counts", true
			set.Targets.SNIDomains = []string{"example.org"}
			*c.field(&set) = v.stored
			cfg.Sets = []*SetConfig{&set}
			if err := cfg.Validate(); err != nil {
				t.Fatalf("%s %d: a value out of range is brought into range, not refused: %v", c.name, v.stored, err)
			}
			if got := *c.field(cfg.Sets[0]); got != v.want {
				t.Errorf("%s %d is kept as %d after Validate, want %d", c.name, v.stored, got, v.want)
			}
		}
	}
}

func TestClampStrategyLeavesTheCopiesOfASetWithoutDuplication(t *testing.T) {
	for _, c := range []struct {
		on           bool
		stored, want int
	}{
		{false, 0, 0},
		{false, 99, 99},
		{true, 0, 1},
		{true, 3, 3},
		{true, 99, MaxDuplicateCount},
	} {
		set := NewSetConfig()
		set.TCP.Duplicate.Enabled, set.TCP.Duplicate.Count = c.on, c.stored
		if set.ClampStrategy(); set.TCP.Duplicate.Count != c.want {
			t.Errorf("duplication %v with %d copies became %d, want %d", c.on, c.stored, set.TCP.Duplicate.Count, c.want)
		}
	}
}

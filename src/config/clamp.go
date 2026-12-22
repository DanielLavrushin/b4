package config

func (set *SetConfig) ClampStrategy() {
	frag, mutation, duplicate := &set.Fragmentation, &set.Faking.SNIMutation, &set.TCP.Duplicate
	frag.Disorder.SplitPosition = min(max(frag.Disorder.SplitPosition, 0), MaxDisorderSplitPosition)
	frag.SeqOverlapLength = min(max(frag.SeqOverlapLength, 0), MaxSeqOverlapLength)
	mutation.GreaseCount = min(max(mutation.GreaseCount, 0), maxMutationExtensions)
	mutation.FakeExtCount = min(max(mutation.FakeExtCount, 0), maxMutationExtensions)
	if duplicate.Enabled {
		duplicate.Count = min(max(duplicate.Count, 1), MaxDuplicateCount)
	}
}

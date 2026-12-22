package config

func (set *SetConfig) NormalizeStrategy() {
	set.defaultEmptyModes()
	ws := &set.TCP.WSSize
	ws.Cutoff = NormalizeWSSizeCutoff(ws.Cutoff)
	if ws.StripScale {
		ws.Scale = 0
	}
	set.Fragmentation.FillSeqOverlapBytes()
	set.ClampStrategy()
	set.UDP.FilterQUIC = NormalizeQUICFilter(set.UDP.FilterQUIC)
	set.UDP.Mode = NormalizeUDPMode(set.UDP.Mode)
	set.UDP.FilterL7 = NormalizeL7Filter(set.UDP.FilterL7)
	set.normalizeFragmentOrders()
	if set.UDP.FakePayloadFile == FakePayloadAutoSTUN {
		set.UDP.FakeLen = NormalizeSTUNFakeLen(set.UDP.FakeLen)
	}
}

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

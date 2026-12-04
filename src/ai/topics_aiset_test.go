package ai

import (
	"strings"
	"testing"
)

func TestAISetTopicSaysWhenTheSetCannotApply(t *testing.T) {
	facts := TopicFacts("system.ai.upstream_set")
	for _, want := range []string{"packet engine is down", "'Skip IPTables/NFTables Setup' on", "only while the AI assistant is on", "100.64.0.0/10"} {
		if !strings.Contains(facts, want) {
			t.Errorf("system.ai.upstream_set no longer says %q", want)
		}
	}
}

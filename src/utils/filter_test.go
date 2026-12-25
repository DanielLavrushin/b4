package utils

import (
	"slices"
	"testing"
)

func TestAppendUniqueKeepsTheFirstOfEveryItem(t *testing.T) {
	if got := AppendUnique(nil); got != nil {
		t.Errorf("AppendUnique(nil) = %#v, want nil", got)
	}
	list := []string{"a", "a", "b"}
	if got := AppendUnique(list, "b"); !slices.Equal(got, list) {
		t.Errorf("a present item changed the list to %q", got)
	}
	if got, want := AppendUnique(list, "c", "a", "c", ""), []string{"a", "a", "b", "c", ""}; !slices.Equal(got, want) {
		t.Errorf("AppendUnique = %q, want %q", got, want)
	}
}

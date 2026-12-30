package tables

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func dscpIptWalkValue(specs [][]string, member map[string]bool, firstEnds bool) int {
	value := -1
	for _, spec := range specs[dscpReturnRules:] {
		matched := true
		for i := 0; i+2 < len(spec); i++ {
			if spec[i] != "--match-set" {
				continue
			}
			in := member[spec[i+1]]
			if i > 0 && spec[i-1] == "!" {
				in = !in
			}
			if !in {
				matched = false
			}
		}
		if !matched {
			continue
		}
		switch iptSpecTarget(spec) {
		case "RETURN":
			return value
		case "DSCP":
			value, _ = strconv.Atoi(spec[slices.Index(spec, "--set-dscp")+1])
			if firstEnds {
				return value
			}
		}
	}
	return value
}

func TestSetDSCPIptPrecedenceHoldsWhenTheFirstWriteEndsTheWalk(t *testing.T) {
	a := dscpPlanTestSet("a", 7, "203.0.113.0/24")
	a.Targets.DomainOnly = false
	b := dscpPlanTestSet("b", 9, "10.9.0.0/16")
	c := dscpPlanTestSet("c", 11, "10.11.0.0/16")
	plan := dscpPlanFor(dscpIptTestConfig(10, true, nil, a, b, c))
	specs := dscpIptRender(plan, false, true)
	lb := dscpIptLearnedSet(routeSanitizeSetID("b"), false)
	lc := dscpIptLearnedSet(routeSanitizeSetID("c"), false)
	cases := []struct {
		name   string
		member []string
		want   int
	}{
		{"in no set", nil, 10},
		{"static only", []string{dscpIptUnionSet(false), dscpIptValueSet(7, false)}, 7},
		{"learned over static", []string{dscpIptUnionSet(false), dscpIptValueSet(7, false), dscpIptLearnedUnionSet(false), lb}, 9},
		{"upper learned set over lower", []string{dscpIptLearnedUnionSet(false), lb, lc}, 9},
		{"expired between the union and the set", []string{dscpIptLearnedUnionSet(false)}, 10},
	}
	for _, firstEnds := range []bool{false, true} {
		for _, tc := range cases {
			member := map[string]bool{}
			for _, m := range tc.member {
				member[m] = true
			}
			if got := dscpIptWalkValue(specs, member, firstEnds); got != tc.want {
				t.Errorf("%s (first write ends the walk: %t): DSCP %d, want %d\n%s", tc.name, firstEnds, got, tc.want, strings.Join(dscpIptJoined(specs), "\n"))
			}
		}
	}
}

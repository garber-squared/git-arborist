package review

import (
	"reflect"
	"testing"
)

func TestParseCopilot(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want CopilotStatus
		ok   bool
	}{
		{"pending 0 0\n", CopilotStatus{State: CopilotPending}, true},
		{"done 2 1\nT1\tsrc/a.go\tfirst line\nT2\n", CopilotStatus{
			State: CopilotDone, Unanswered: 2, Resolved: 1,
			Threads:  []string{"T1", "T2"},
			Comments: []CopilotComment{{Path: "src/a.go", Text: "first line"}, {}},
		}, true},
		{"stale 1 0\nT9\tb.sh\tx\ty", CopilotStatus{
			State: CopilotStale, Unanswered: 1,
			Threads:  []string{"T9"},
			Comments: []CopilotComment{{Path: "b.sh", Text: "x\ty"}},
		}, true},
		{"done 2 0\nT1", CopilotStatus{}, false}, // count and ids disagree
		{"none 0 0", CopilotStatus{State: CopilotNone}, true},
		{"", CopilotStatus{}, false},
		{"done 5", CopilotStatus{}, false},
		{"done x 0", CopilotStatus{}, false},
		{"done 0 x", CopilotStatus{}, false},
		{"reviewing 2 0", CopilotStatus{}, false},
	} {
		got, err := parseCopilot(tc.in)
		if (err == nil) != tc.ok || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseCopilot(%q) = %+v, %v; want %+v, ok=%v", tc.in, got, err, tc.want, tc.ok)
		}
	}
}

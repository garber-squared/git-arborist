package brief

import (
	"reflect"
	"testing"
	"time"
)

func TestParsePR(t *testing.T) {
	out := "pr\t2928\trelease-1.12.0\tfalse\tMERGEABLE\tCLEAN\t\t#2899: orgs exist\n" +
		"size\t2213\t27\t33\t9\t3\n" +
		"head\t450bf0962\t1797003309\tlet the backfill survive\n" +
		"check\tpass\tpgtap\t\n" +
		"check\tpending\tVercel\tdeploying\n"
	got := parse(out)
	want := &Brief{
		PR: 2928, Base: "release-1.12.0", Mergeable: "MERGEABLE", MergeState: "CLEAN",
		Title: "#2899: orgs exist", Additions: 2213, Deletions: 27, Files: 33, Commits: 9, Comments: 3,
		Head: Commit{SHA: "450bf0962", At: time.Unix(1797003309, 0), Subject: "let the backfill survive"},
		Checks: []Check{
			{State: CheckPass, Name: "pgtap"},
			{State: CheckPending, Name: "Vercel", Detail: "deploying"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parse =\n%+v\nwant\n%+v", got, want)
	}
	if !got.IsPR() {
		t.Error("IsPR = false for a PR brief")
	}
}

func TestParseBranch(t *testing.T) {
	out := "base\trelease-1.12.0\tguess\n" +
		"pushed\t8fb1f1b1c\t2\t1\n" +
		"branch\t17\t1\n" +
		"diff\t5729\t112\t62\n" +
		"head\t8fb1f1b1c\t1797003465\tthe list opens\n" +
		"check\tskip\tSupabase Preview\tSupabase Preview\n" +
		"future\tfield\n"
	got := parse(out)
	want := &Brief{
		Base: "release-1.12.0", BaseGuessed: true,
		Pushed: "8fb1f1b1c", Unpushed: 2, Unpulled: 1,
		HasBase: true, Ahead: 17, Behind: 1,
		Inserted: 5729, Deleted: 112, Changed: 62,
		Head:   Commit{SHA: "8fb1f1b1c", At: time.Unix(1797003465, 0), Subject: "the list opens"},
		Checks: []Check{{State: CheckSkip, Name: "Supabase Preview", Detail: "Supabase Preview"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parse =\n%+v\nwant\n%+v", got, want)
	}
	if got.IsPR() {
		t.Error("IsPR = true for a branch brief")
	}
}

func TestParseUnpushed(t *testing.T) {
	got := parse("pushed\t-\t0\t0\nhead\tabc\t0\tx\n")
	if got.Pushed != "" || got.HasBase {
		t.Errorf("unpushed branch parsed as %+v", got)
	}
}

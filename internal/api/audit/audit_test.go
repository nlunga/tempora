package audit_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/audit"
)

func TestSearchPagesAndFilters(t *testing.T) {
	env := apitest.New(t)
	ctx := context.Background()
	log := audit.New(env.Store).WithClock(env.Clock.Now)
	for i := range 7 {
		action, actor := "domain.update", "alice"
		if i%2 == 1 {
			action, actor = "admin.login", "bob"
		}
		if err := log.Record(ctx, actor, action, fmt.Sprint(i), nil); err != nil {
			t.Fatal(err)
		}
		if i != 3 { // two events share a timestamp: the ID breaks the tie
			env.Clock.Advance(time.Second)
		}
	}
	var targets []string
	before := ""
	for {
		page, err := log.Search(ctx, audit.Query{Limit: 3, Before: before})
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		for _, e := range page {
			targets = append(targets, e.Target)
		}
		before = page[len(page)-1].ID
	}
	// Pages concatenate to exactly the unpaged order (ties broken by ID).
	all, _ := log.Search(ctx, audit.Query{Limit: 100})
	var want []string
	for _, e := range all {
		want = append(want, e.Target)
	}
	if len(targets) != 7 || fmt.Sprint(targets) != fmt.Sprint(want) {
		t.Fatalf("pages = %v, want %v", targets, want)
	}
	logins, _ := log.Search(ctx, audit.Query{Limit: 10, ActionPrefix: "admin."})
	alice, _ := log.Search(ctx, audit.Query{Limit: 10, Actor: "alice"})
	if len(logins) != 3 || len(alice) != 4 {
		t.Fatalf("filters: %d logins, %d alice", len(logins), len(alice))
	}
	// A prefix containing LIKE wildcards matches literally.
	if got, _ := log.Search(ctx, audit.Query{Limit: 10, ActionPrefix: "%"}); len(got) != 0 {
		t.Fatalf("wildcard matched %d", len(got))
	}
}

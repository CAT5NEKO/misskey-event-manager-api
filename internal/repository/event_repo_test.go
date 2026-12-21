package repository

import (
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

var (
	placeholderRe = regexp.MustCompile(`\$(\d+)`)
	limitOffsetRe = regexp.MustCompile(`LIMIT \$(\d+) OFFSET \$(\d+)`)
)

type eventListCase struct {
	filterStatus  string
	filter        string
	participating bool
}

func allEventListCases() []eventListCase {
	statuses := []string{"", "active", "cancelled"}
	filters := []string{"", "active", "upcoming", "recruiting", "confirmed", "needs_finalize", "past"}
	cases := make([]eventListCase, 0, 2*len(statuses)*len(filters))
	for _, participating := range []bool{true, false} {
		for _, status := range statuses {
			for _, filter := range filters {
				cases = append(cases, eventListCase{
					filterStatus:  status,
					filter:        filter,
					participating: participating,
				})
			}
		}
	}
	return cases
}

func (c eventListCase) name() string {
	part := "notParticipating"
	if c.participating {
		part = "participating"
	}
	return part + "/filterStatus=" + c.filterStatus + "/filter=" + c.filter
}

func testUserID() uuid.UUID {
	return uuid.MustParse("11111111-1111-1111-1111-111111111111")
}

func extractPlaceholders(t *testing.T, label, sql string) map[int]bool {
	t.Helper()
	set := map[int]bool{}
	for _, m := range placeholderRe.FindAllStringSubmatch(sql, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatalf("%s: invalid placeholder %q: %v", label, m[1], err)
		}
		set[n] = true
	}
	return set
}

func assertPlaceholdersExact(t *testing.T, label, sql string, want int) {
	t.Helper()
	set := extractPlaceholders(t, label, sql)
	for n := 1; n <= want; n++ {
		if !set[n] {
			t.Errorf("%s: missing placeholder $%d; used=%v; SQL=%s", label, n, set, sql)
		}
	}
	for n := range set {
		if n < 1 || n > want {
			t.Errorf("%s: unexpected placeholder $%d (want 1..%d); SQL=%s", label, n, want, sql)
		}
	}
}

func placeholderNumber(t *testing.T, label, sql, pattern string) int {
	t.Helper()
	m := regexp.MustCompile(pattern).FindStringSubmatch(sql)
	if m == nil {
		t.Fatalf("%s: pattern %q not found in SQL: %s", label, pattern, sql)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("%s: invalid placeholder %q: %v", label, m[1], err)
	}
	return n
}

func argsContain(args []interface{}, want interface{}) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

func TestBuildEventListQuery_PlaceholderIntegrity(t *testing.T) {
	userID := testUserID()
	for _, c := range allEventListCases() {
		c := c
		t.Run(c.name(), func(t *testing.T) {
			q := buildEventListQuery(c.filterStatus, c.filter, userID, c.participating, 25, 50)

			assertPlaceholdersExact(t, "countSQL", q.countSQL, len(q.countArgs))
			assertPlaceholdersExact(t, "querySQL", q.querySQL, len(q.queryArgs))
		})
	}
}

func TestBuildEventListQuery_ArgCountAndOrder(t *testing.T) {
	const limit, offset = 25, 50
	userID := testUserID()
	for _, c := range allEventListCases() {
		c := c
		t.Run(c.name(), func(t *testing.T) {
			q := buildEventListQuery(c.filterStatus, c.filter, userID, c.participating, limit, offset)

			if got, want := len(q.queryArgs), len(q.countArgs)+2; got != want {
				t.Fatalf("len(queryArgs)=%d, want len(countArgs)+2=%d", got, want)
			}
			if got := q.queryArgs[len(q.queryArgs)-2]; got != limit {
				t.Errorf("queryArgs[len-2]=%v, want limit %d", got, limit)
			}
			if got := q.queryArgs[len(q.queryArgs)-1]; got != offset {
				t.Errorf("queryArgs[len-1]=%v, want offset %d", got, offset)
			}
			if len(q.queryArgs) < 2 {
				t.Fatalf("queryArgs too short: %v", q.queryArgs)
			}

			if c.participating {
				if len(q.countArgs) == 0 {
					t.Fatalf("countArgs is empty for participating query")
				}
				if q.countArgs[0] != userID {
					t.Errorf("countArgs[0]=%v, want userID %v", q.countArgs[0], userID)
				}
			} else {
				idx := placeholderNumber(t, "countSQL", q.countSQL, `e\.creator_id = \$(\d+)`)
				if idx < 1 || idx > len(q.countArgs) {
					t.Fatalf("creator placeholder $%d out of range for %d args", idx, len(q.countArgs))
				}
				if q.countArgs[idx-1] != userID {
					t.Errorf("arg for creator predicate = %v, want userID %v", q.countArgs[idx-1], userID)
				}
				if !argsContain(q.countArgs, userID) {
					t.Errorf("countArgs %v does not contain userID %v", q.countArgs, userID)
				}
			}
		})
	}
}

func TestBuildEventListQuery_ParticipatingStatusPlaceholder(t *testing.T) {
	userID := testUserID()
	tested := 0
	for _, c := range allEventListCases() {
		if !c.participating || c.filter != "" || c.filterStatus == "" {
			continue
		}
		c := c
		tested++
		t.Run(c.name(), func(t *testing.T) {
			q := buildEventListQuery(c.filterStatus, c.filter, userID, c.participating, 10, 0)

			userIdx := placeholderNumber(t, "countSQL", q.countSQL, `ep\.user_id = \$(\d+)`)
			statusIdx := placeholderNumber(t, "countSQL", q.countSQL, `e\.status = \$(\d+)`)
			if userIdx == statusIdx {
				t.Fatalf("ep.user_id and e.status share placeholder $%d (must differ)", userIdx)
			}
			if q.countArgs[userIdx-1] != userID {
				t.Errorf("$%d arg=%v, want userID %v", userIdx, q.countArgs[userIdx-1], userID)
			}
			if q.countArgs[statusIdx-1] != c.filterStatus {
				t.Errorf("$%d arg=%v, want status %q", statusIdx, q.countArgs[statusIdx-1], c.filterStatus)
			}
			if !argsContain(q.countArgs, userID) {
				t.Errorf("countArgs %v missing userID %v", q.countArgs, userID)
			}
			if !argsContain(q.countArgs, c.filterStatus) {
				t.Errorf("countArgs %v missing status %q", q.countArgs, c.filterStatus)
			}
		})
	}
	if tested == 0 {
		t.Fatal("no participating+status cases were exercised")
	}
}

func TestBuildEventListQuery_FilterStatusOnlyWithoutFilter(t *testing.T) {
	userID := testUserID()
	statusPlaceholderRe := regexp.MustCompile(`e\.status = \$`)
	for _, c := range allEventListCases() {
		c := c
		t.Run(c.name(), func(t *testing.T) {
			q := buildEventListQuery(c.filterStatus, c.filter, userID, c.participating, 10, 0)

			var want []interface{}
			switch {
			case c.participating && c.filter == "" && c.filterStatus != "":
				want = []interface{}{userID, c.filterStatus}
			case c.participating:
				want = []interface{}{userID}
			case c.filter == "" && c.filterStatus != "":
				want = []interface{}{c.filterStatus, userID}
			default:
				want = []interface{}{userID}
			}
			if !reflect.DeepEqual(q.countArgs, want) {
				t.Fatalf("countArgs=%v, want %v", q.countArgs, want)
			}

			if c.filter != "" {
				if c.filterStatus != "" && argsContain(q.countArgs, c.filterStatus) {
					t.Errorf("filter %q: status %q must be ignored, but found in countArgs %v", c.filter, c.filterStatus, q.countArgs)
				}
				if statusPlaceholderRe.MatchString(q.countSQL) {
					t.Errorf("filter %q: status placeholder must not appear in countSQL: %s", c.filter, q.countSQL)
				}
			}
		})
	}
}

func TestEventListFilterSQL(t *testing.T) {
	aliasedFragments := []string{
		"CASE WHEN e.schedule_mode = 'ambiguous' AND e.finalized_at IS NULL THEN NULL",
		"WHEN e.schedule_mode = 'ambiguous' AND e.finalized_at IS NOT NULL THEN e.event_date",
		"ELSE COALESCE(e.event_date, e.deadline) END",
	}

	for _, filter := range []string{"active", "upcoming"} {
		t.Run(filter, func(t *testing.T) {
			got := eventListFilterSQL(filter, 1)
			required := append([]string{
				"e.status = 'active'",
				"IS NULL OR",
				"> NOW()",
			}, aliasedFragments...)
			for _, frag := range required {
				if !strings.Contains(got, frag) {
					t.Errorf("%s filter missing %q; got %q", filter, frag, got)
				}
			}
			if strings.Contains(got, "<= NOW()") {
				t.Errorf("%s filter must use '> NOW()', got %q", filter, got)
			}
		})
	}

	t.Run("recruiting", func(t *testing.T) {
		got := eventListFilterSQL("recruiting", 1)
		for _, frag := range []string{
			"e.status = 'active'",
			"e.schedule_mode = 'ambiguous'",
			"e.finalized_at IS NULL",
			"e.deadline IS NULL OR e.deadline > NOW()",
			"e.event_date IS NULL OR e.event_date > NOW()",
		} {
			if !strings.Contains(got, frag) {
				t.Errorf("recruiting filter missing %q; got %q", frag, got)
			}
		}
	})

	t.Run("confirmed", func(t *testing.T) {
		got := eventListFilterSQL("confirmed", 1)
		for _, frag := range []string{
			"e.status = 'active'",
			"e.finalized_at IS NOT NULL",
			"e.event_date IS NOT NULL AND e.event_date > NOW()",
			"e.deadline IS NOT NULL AND e.deadline <= NOW()",
		} {
			if !strings.Contains(got, frag) {
				t.Errorf("confirmed filter missing %q; got %q", frag, got)
			}
		}
	})

	t.Run("needs_finalize", func(t *testing.T) {
		got := eventListFilterSQL("needs_finalize", 1)
		for _, frag := range []string{
			"e.status = 'active'",
			"e.schedule_mode = 'ambiguous'",
			"e.finalized_at IS NULL",
			"e.deadline IS NOT NULL AND e.deadline <= NOW()",
			"e.creator_id = $1",
		} {
			if !strings.Contains(got, frag) {
				t.Errorf("needs_finalize filter missing %q; got %q", frag, got)
			}
		}
		if got := eventListFilterSQL("needs_finalize", 0); got != "" {
			t.Errorf("needs_finalize without creator arg = %q, want empty", got)
		}
	})

	t.Run("past", func(t *testing.T) {
		got := eventListFilterSQL("past", 1)
		required := append([]string{
			"e.status IN ('completed', 'cancelled')",
			"e.status = 'active'",
			"IS NOT NULL",
			"<= NOW()",
		}, aliasedFragments...)
		for _, frag := range required {
			if !strings.Contains(got, frag) {
				t.Errorf("past filter missing %q; got %q", frag, got)
			}
		}
	})

	for _, f := range []string{"unknown", ""} {
		if got := eventListFilterSQL(f, 1); got != "" {
			t.Errorf("eventListFilterSQL(%q) = %q, want empty", f, got)
		}
	}
}

func TestEventEffectiveExpiryConstant(t *testing.T) {
	// Used by MarkExpired / CountActiveByUser; must be unaliased and encode the same rule.
	if strings.Contains(eventEffectiveExpiry, "e.") {
		t.Errorf("unaliased expiry constant must not reference table alias e.: %q", eventEffectiveExpiry)
	}
	for _, frag := range []string{
		"CASE WHEN schedule_mode = 'ambiguous' AND finalized_at IS NULL THEN NULL",
		"WHEN schedule_mode = 'ambiguous' AND finalized_at IS NOT NULL THEN event_date",
		"ELSE COALESCE(event_date, deadline) END",
	} {
		if !strings.Contains(eventEffectiveExpiry, frag) {
			t.Errorf("unaliased expiry constant missing %q: %q", frag, eventEffectiveExpiry)
		}
	}
}

func TestEventListFilterAppliedToBothStatements(t *testing.T) {
	userID := testUserID()
	for _, filter := range []string{"active", "upcoming", "recruiting", "confirmed", "needs_finalize", "past"} {
		want := eventListFilterSQL(filter, 1)
		for _, participating := range []bool{true, false} {
			q := buildEventListQuery("", filter, userID, participating, 10, 0)
			if !strings.Contains(q.countSQL, want) {
				t.Errorf("filter %q (participating=%v): countSQL missing filter; SQL=%s", filter, participating, q.countSQL)
			}
			if !strings.Contains(q.querySQL, want) {
				t.Errorf("filter %q (participating=%v): querySQL missing filter; SQL=%s", filter, participating, q.querySQL)
			}
		}
	}
}

func TestBuildEventListQueryJoinAndLinkOnly(t *testing.T) {
	userID := testUserID()

	t.Run("participating joins participants and ignores link_only", func(t *testing.T) {
		q := buildEventListQuery("", "", userID, true, 10, 0)
		if !strings.Contains(q.querySQL, "INNER JOIN event_participants") {
			t.Errorf("participating query must join event_participants: %s", q.querySQL)
		}
		if strings.Contains(q.querySQL, "e.link_only = FALSE") {
			t.Errorf("participating query must not filter link_only: %s", q.querySQL)
		}
	})

	t.Run("non-participating hides link-only events from others", func(t *testing.T) {
		q := buildEventListQuery("", "", userID, false, 10, 0)
		if strings.Contains(q.querySQL, "INNER JOIN event_participants") {
			t.Errorf("non-participating query must not join event_participants: %s", q.querySQL)
		}
		for _, sql := range []string{q.countSQL, q.querySQL} {
			if !strings.Contains(sql, "e.link_only = FALSE") {
				t.Errorf("non-participating SQL missing link_only guard: %s", sql)
			}
			if !strings.Contains(sql, "e.creator_id = $") {
				t.Errorf("non-participating SQL missing creator exception: %s", sql)
			}
		}
	})
}

func TestBuildEventListQuery_ParticipatingStatusFilter(t *testing.T) {
	userID := testUserID()

	t.Run("participating excludes declined and unknown statuses", func(t *testing.T) {
		q := buildEventListQuery("", "", userID, true, 10, 0)
		for label, sql := range map[string]string{"countSQL": q.countSQL, "querySQL": q.querySQL} {
			if !strings.Contains(sql, "ep.status IN ('attending', 'pending')") {
				t.Errorf("%s missing participating status allow-list: %s", label, sql)
			}
		}
		if len(q.countArgs) != 1 || q.countArgs[0] != userID {
			t.Errorf("countArgs=%v, want [%v]", q.countArgs, userID)
		}
	})

	t.Run("non-participating is unaffected", func(t *testing.T) {
		q := buildEventListQuery("", "", userID, false, 10, 0)
		for label, sql := range map[string]string{"countSQL": q.countSQL, "querySQL": q.querySQL} {
			if strings.Contains(sql, "ep.status IN") {
				t.Errorf("%s must not include participating status filter: %s", label, sql)
			}
		}
	})
}

func TestBuildEventListQuery_LimitOffsetPlaceholders(t *testing.T) {
	userID := testUserID()
	for _, c := range allEventListCases() {
		c := c
		t.Run(c.name(), func(t *testing.T) {
			q := buildEventListQuery(c.filterStatus, c.filter, userID, c.participating, 30, 60)

			m := limitOffsetRe.FindStringSubmatch(q.querySQL)
			if m == nil {
				t.Fatalf("LIMIT/OFFSET not found in querySQL: %s", q.querySQL)
			}
			limitIdx, err := strconv.Atoi(m[1])
			if err != nil {
				t.Fatalf("invalid LIMIT placeholder %q: %v", m[1], err)
			}
			offsetIdx, err := strconv.Atoi(m[2])
			if err != nil {
				t.Fatalf("invalid OFFSET placeholder %q: %v", m[2], err)
			}

			wantLimit := len(q.countArgs) + 1
			wantOffset := len(q.countArgs) + 2
			if limitIdx != wantLimit {
				t.Errorf("LIMIT placeholder $%d, want $%d", limitIdx, wantLimit)
			}
			if offsetIdx != wantOffset {
				t.Errorf("OFFSET placeholder $%d, want $%d", offsetIdx, wantOffset)
			}
			if q.queryArgs[limitIdx-1] != 30 {
				t.Errorf("arg for LIMIT $%d = %v, want 30", limitIdx, q.queryArgs[limitIdx-1])
			}
			if q.queryArgs[offsetIdx-1] != 60 {
				t.Errorf("arg for OFFSET $%d = %v, want 60", offsetIdx, q.queryArgs[offsetIdx-1])
			}
		})
	}
}

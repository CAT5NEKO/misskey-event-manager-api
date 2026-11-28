package repository

import (
	"reflect"
	"regexp"
	"strconv"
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
	filters := []string{"", "active", "past"}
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

// TestBuildEventListQuery_PlaceholderIntegrity verifies requirement 1: every
// placeholder used in the count and query SQL is exactly 1..len(args) for the
// corresponding argument slice.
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

// TestBuildEventListQuery_ArgCountAndOrder verifies requirement 2: the query
// args are the count args followed by limit and offset, and the userID is
// wired into the right predicate.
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

// TestBuildEventListQuery_ParticipatingStatusPlaceholder verifies requirement 3:
// the participating status predicate must not reuse the userID placeholder (the
// historical bug where ep.user_id and e.status both used $1).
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

// TestBuildEventListQuery_FilterStatusOnlyWithoutFilter verifies requirement 4:
// filterStatus is only applied when filter is empty; for "active"/"past" the
// status argument is intentionally ignored.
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

			if c.filter == "active" || c.filter == "past" {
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

// TestEventListFilterSQL verifies requirement 5: the textual filter fragments.
func TestEventListFilterSQL(t *testing.T) {
	if got, want := eventListFilterSQL("active"), " AND e.status = 'active' AND (COALESCE(e.deadline, e.event_date) IS NULL OR COALESCE(e.deadline, e.event_date) > NOW())"; got != want {
		t.Errorf("active filter = %q, want %q", got, want)
	}
	if got, want := eventListFilterSQL("past"), " AND (e.status IN ('completed', 'cancelled') OR (e.status = 'active' AND COALESCE(e.deadline, e.event_date) IS NOT NULL AND COALESCE(e.deadline, e.event_date) <= NOW()))"; got != want {
		t.Errorf("past filter = %q, want %q", got, want)
	}
	if got := eventListFilterSQL("unknown"); got != "" {
		t.Errorf("unknown filter = %q, want empty string", got)
	}
	if got := eventListFilterSQL(""); got != "" {
		t.Errorf("empty filter = %q, want empty string", got)
	}
}

// TestBuildEventListQuery_LimitOffsetPlaceholders verifies requirement 6: the
// LIMIT/OFFSET placeholders are len(args)+1 and len(args)+2.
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
